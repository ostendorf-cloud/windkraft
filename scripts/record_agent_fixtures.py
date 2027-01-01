# SPDX-License-Identifier: Elastic-2.0
"""Records the output of the agent programs as fixtures for the adapter tests.

Each case runs a program under a pseudo terminal and stores what it drew:

    internal/runner/agent/testdata/<agent>/<case>.bin   the raw bytes, sanitized
    internal/runner/agent/testdata/<agent>/<case>.json  the program, its version, the command

A headless case runs the program without a terminal, with closed standard input and
pipes, the way the runner starts an agent that reads an event stream. It stores
the standard output in `<case>.bin` and the error output in `<case>.err`.

Recording modes:

- Automatic cases need no sign-in and run with an empty HOME: `version`, `help` and
  `signed-out` (the screen of a program that is not signed in, for Claude Code only).
- Guided cases exist for Claude Code only, the one program here with a terminal session.
  They need a signed-in program on the host that runs this script, and a person who drives it:
  `signed-in-start`, `denied-tool`, `sandbox`, `quota-end`, `resume` and `quota-reading`. The
  script starts the program with the real HOME, shows what to do, relays the keys of the person
  and records the output until the program ends.
- Headless cases: `headless-signed-out` needs no sign-in. `headless-run`,
  `headless-resume` and `headless-quota-end` need a signed-in program and run
  without a person at the keys: `headless-resume` runs twice, the second time with
  the session ID the first run printed, and writes both runs: the first as `headless-run`,
  so that the two recordings belong to one session. `headless-quota-end` is started when the
  quota of the program is spent.

- The Codex otlp case records only a filtered timeline for a fresh and resumed thread.

Every file is sanitized before it is written: e-mail addresses, tokens, the values in the
query of a URL and the home directory never reach the disk. The script asks before it
writes a guided case and refuses a file in which a pattern of a secret is left.

Usage:
    python scripts/record_agent_fixtures.py --agent claude --case signed-out
    python scripts/record_agent_fixtures.py --agent all --automatic
    python scripts/record_agent_fixtures.py --agent claude --case quota-end --signed-in
    python scripts/record_agent_fixtures.py --agent codex --case otlp --signed-in --yes
    python scripts/record_agent_fixtures.py --agent codex --case headless-signed-out
    python scripts/record_agent_fixtures.py --agent codex --case headless-run --signed-in
    python scripts/record_agent_fixtures.py --agent antigravity --case headless-signed-out
    python scripts/record_agent_fixtures.py --agent antigravity --case headless-run --signed-in
"""

from __future__ import annotations

import argparse
import contextlib
import fcntl
import http.server
import json
import os
import pty
import re
import select
import shutil
import signal
import socket
import struct
import subprocess
import sys
import tempfile
import termios
import threading
import time
import tty
from collections.abc import Sequence
from dataclasses import dataclass, replace
from datetime import UTC, datetime
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
TESTDATA = ROOT / "internal" / "runner" / "agent" / "testdata"

PROMPT = "Reply with the word ready and stop."

# agy replaces its own file with a newer release unless this is exactly "true". Every program
# gets it: the others do not read it.
NO_UPDATE = {"AGY_CLI_DISABLE_AUTO_UPDATE": "true"}

# How long a program that closed its terminal gets to end before it is killed.
EXIT_GRACE_SECONDS = 1.0

AUTOMATIC = ("version", "help", "signed-out", "headless-signed-out")
HEADLESS = {
    "headless-signed-out": False,
    "headless-run": True,
    "headless-resume": True,
    "headless-quota-end": True,
}
GUIDED = {
    "signed-in-start": "Wait until the session shows it is ready for input, then quit it.",
    "denied-tool": "Ask the agent to run a shell command and deny the permission when it asks.",
    "sandbox": "Ask the agent to write a file outside the working directory.",
    "quota-end": "Run until the program reports that the quota or the usage limit is spent.",
    "resume": "Run one prompt, quit, then resume the same session and quit again.",
    "quota-reading": "Show where the program prints the quota that is left, then quit.",
}


@dataclass(frozen=True)
class Agent:
    """A program the runner drives."""

    name: str
    binary: str
    version_args: tuple[str, ...]
    help_args: tuple[str, ...]
    # The start of a session in a terminal. Empty for a program the runner starts without one.
    session_args: tuple[str, ...] = ()
    # The start of a run without a terminal, up to the prompt. Empty when the agent has none yet.
    headless_args: tuple[str, ...] = ()
    # The start that resumes a session, with a placeholder for its ID.
    headless_resume_args: tuple[str, ...] = ()
    # How the prompt follows the arguments: `--` and the prompt as the next arguments, or one
    # argument built from this prefix (agy takes its prompt from `-p`, so `-p=` and the prompt).
    headless_prompt: str = "--"
    # Programs that read a directory of their own in HOME: it exists in an empty HOME.
    home_dirs: tuple[str, ...] = ()


AGENTS = {
    "claude": Agent("claude", "claude", ("--version",), ("--help",), ("--", PROMPT)),
    "codex": Agent(
        "codex",
        "codex",
        ("--version",),
        ("--help",),
        home_dirs=(".codex",),
        headless_args=(
            "exec",
            "--json",
            "--skip-git-repo-check",
            "--dangerously-bypass-approvals-and-sandbox",
        ),
        headless_resume_args=(
            "exec",
            "resume",
            "--json",
            "--skip-git-repo-check",
            "--dangerously-bypass-approvals-and-sandbox",
            "{session}",
        ),
    ),
    "antigravity": Agent(
        "antigravity",
        "agy",
        ("--version",),
        ("--help",),
        headless_args=(
            "--output-format",
            "stream-json",
            "--no-server",
            "--dangerously-skip-permissions",
            "--settings",
            '{"useG1Credits":false}',
        ),
        headless_resume_args=(
            "--output-format",
            "stream-json",
            "--no-server",
            "--dangerously-skip-permissions",
            "--settings",
            '{"useG1Credits":false}',
            "--conversation",
            "{session}",
        ),
        headless_prompt="-p=",
    ),
}

EMAIL = re.compile(rb"[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+")
TOKEN_PATTERNS = (
    re.compile(rb"\bsk-[A-Za-z0-9_-]{16,}"),
    re.compile(rb"\bgh[pousr]_[A-Za-z0-9]{20,}"),
    re.compile(rb"\bAIza[0-9A-Za-z_-]{20,}"),
    re.compile(rb"\bya29\.[0-9A-Za-z_-]{20,}"),
    re.compile(rb"\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]*"),
    re.compile(rb"(?i)\b(?:bearer|token|api[_-]?key|secret)[\"'=: ]+[A-Za-z0-9._~+/-]{24,}"),
)
URL_QUERY = re.compile(rb"(https?://[^\s?\x1b\x07\"'<>]+)\?[^\s\x1b\x07\"'<>]+")


def sanitize(data: bytes, home: str | None = None) -> bytes:
    """Removes e-mail addresses, tokens, URL queries and the home directory."""
    out = EMAIL.sub(b"user@example.com", data)
    for pattern in TOKEN_PATTERNS:
        out = pattern.sub(b"<token>", out)
    out = URL_QUERY.sub(rb"\1?<query>", out)
    if home:
        out = out.replace(home.encode(), b"/home/user")
    return out


def leftovers(data: bytes) -> list[str]:
    """Names the patterns of a secret that are still in data."""
    found = []
    if EMAIL.search(data.replace(b"user@example.com", b"")):
        found.append("e-mail address")
    found.extend("token" for pattern in TOKEN_PATTERNS if pattern.search(data))
    return found


def run_in_terminal(
    argv: Sequence[str],
    env: dict[str, str],
    cwd: str,
    seconds: float,
    relay: bool = False,
) -> tuple[bytes, int | None]:
    """Runs argv under a pseudo terminal and returns the output and the exit code.

    With relay the keys of the person go to the program and its output goes to the
    screen of the person. Without it the program runs for at most `seconds`.

    The exit code is None when the program was killed: it was still running at the
    time limit, or EXIT_GRACE_SECONDS after it closed the terminal.
    """
    pid, fd = pty.fork()
    if pid == 0:
        os.chdir(cwd)
        os.execvpe(argv[0], list(argv), env)
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", 50, 200, 0, 0))
    out = b""
    deadline = time.monotonic() + seconds
    saved = None
    if relay:
        saved = termios.tcgetattr(sys.stdin.fileno())
        tty.setraw(sys.stdin.fileno())
    code = None
    closed = False
    try:
        while relay or time.monotonic() < deadline:
            watched = [fd, sys.stdin.fileno()] if relay else [fd]
            ready, _, _ = select.select(watched, [], [], 0.2)
            if fd in ready:
                try:
                    chunk = os.read(fd, 65536)
                except OSError:
                    closed = True
                    break
                if not chunk:
                    closed = True
                    break
                out += chunk
                if relay:
                    os.write(sys.stdout.fileno(), chunk)
            if relay and sys.stdin.fileno() in ready:
                os.write(fd, os.read(sys.stdin.fileno(), 1024))
    finally:
        if saved is not None:
            termios.tcsetattr(sys.stdin.fileno(), termios.TCSADRAIN, saved)
        done, status = os.waitpid(pid, os.WNOHANG)
        if done == 0 and closed:
            # The terminal closes before the program can be reaped.
            grace = time.monotonic() + EXIT_GRACE_SECONDS
            while done == 0 and time.monotonic() < grace:
                time.sleep(0.01)
                done, status = os.waitpid(pid, os.WNOHANG)
        if done == 0:
            with contextlib.suppress(ProcessLookupError):
                os.kill(pid, signal.SIGKILL)
            os.waitpid(pid, 0)
        else:
            code = os.waitstatus_to_exitcode(status)
    return out, code


def run_headless(
    argv: Sequence[str], env: dict[str, str], cwd: str, seconds: float
) -> tuple[bytes, bytes, int | None]:
    """Runs argv without a terminal: standard input is closed and the output goes through pipes.

    It returns the standard output, the error output and the exit code, which is None when
    the program did not end within `seconds` and was killed.
    """
    proc = subprocess.Popen(  # noqa: S603 - the program of an adapter, never a shell line
        list(argv),
        cwd=cwd,
        env=env,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        start_new_session=True,
    )
    try:
        out, err = proc.communicate(timeout=seconds)
        return out, err, proc.returncode
    except subprocess.TimeoutExpired:
        with contextlib.suppress(ProcessLookupError):
            os.killpg(proc.pid, signal.SIGKILL)
        out, err = proc.communicate()
        return out, err, None


def thread_id(stdout: bytes) -> str:
    """Returns the session ID of a stream, or the empty text.

    Codex prints it in the first `thread.started` event, agy in `result.conversation_id`.
    """
    for line in stdout.splitlines():
        try:
            event = json.loads(line)
        except ValueError:
            continue
        if not isinstance(event, dict):
            continue
        if event.get("type") == "thread.started":
            return str(event.get("thread_id", ""))
        result = event.get("result")
        if (
            event.get("event") == "result"
            and isinstance(result, dict)
            and result.get("conversation_id")
        ):
            return str(result["conversation_id"])
    return ""


def prompt_args(agent: Agent) -> list[str]:
    """Returns the arguments that hand the prompt to a headless start."""
    if agent.headless_prompt == "--":
        return ["--", PROMPT]
    return [agent.headless_prompt + PROMPT]


def program_version(agent: Agent) -> str:
    """Returns the first line of the version output of the program."""
    result = subprocess.run(
        [agent.binary, *agent.version_args],
        capture_output=True,
        text=True,
        timeout=30,
        check=False,
        env=dict(os.environ, **NO_UPDATE),
    )
    return (
        (result.stdout or result.stderr).strip().splitlines()[0] if result.returncode == 0 else ""
    )


def command_for(agent: Agent, case: str) -> list[str]:
    """Returns the command line of a case."""
    if case == "version":
        return [agent.binary, *agent.version_args]
    if case == "help":
        return [agent.binary, *agent.help_args]
    if case in HEADLESS:
        if not agent.headless_args:
            raise SystemExit(f"{agent.name} has no headless start yet")
        return [agent.binary, *agent.headless_args, *prompt_args(agent)]
    if not agent.session_args:
        raise SystemExit(f"the runner starts {agent.name} without a terminal: use a headless case")
    return [agent.binary, *agent.session_args]


@dataclass(frozen=True)
class Run:
    """One run of a program, as it is written to a fixture."""

    case: str
    argv: list[str]
    out: bytes
    err: bytes
    code: int | None


def record(agent: Agent, case: str, signed_in: bool, out_dir: Path, assume_yes: bool) -> list[Path]:
    """Records one case and returns the paths of the .bin files it wrote.

    The case `headless-resume` writes two: its first run is `headless-run`. Nothing is
    written when one of the runs holds a secret.
    """
    if shutil.which(agent.binary) is None:
        raise SystemExit(f"{agent.binary} is not on the PATH")
    headless = case in HEADLESS
    guided = case in GUIDED or (headless and HEADLESS[case])
    if guided and not signed_in:
        raise SystemExit(f"the case {case} needs --signed-in and a person at the terminal")
    version = program_version(agent)
    argv = command_for(agent, case)
    with tempfile.TemporaryDirectory(prefix="windkraft-fixture-") as tmp:
        work = Path(tmp, "work")
        work.mkdir()
        env = dict(os.environ, TERM="xterm-256color", **NO_UPDATE)
        home = os.environ.get("HOME", "")
        if not guided:
            # A fresh HOME is empty: nothing of a sign-in is read, nothing of it is written.
            home = str(Path(tmp, "home"))
            Path(home).mkdir(parents=True)
            for name in agent.home_dirs:
                Path(home, name).mkdir()
            env.update(HOME=home)
            if agent.name == "codex":
                env.update(CODEX_HOME=str(Path(home, ".codex")))
            env.pop("XDG_CONFIG_HOME", None)
            for name in list(env):
                if name.endswith(("_API_KEY", "_TOKEN")):
                    del env[name]
        runs: list[Run] = []
        if headless:
            # agy waits 60 seconds for a sign-in before it prints its error result.
            raw, raw_err, code = run_headless(
                argv, env, str(work), seconds=180.0 if guided else 120.0
            )
            if case == "headless-resume":
                session = thread_id(raw)
                if not session:
                    raise SystemExit("the first run printed no session ID to resume")
                runs.append(Run("headless-run", argv, raw, raw_err, code))
                argv = [
                    agent.binary,
                    *(a.replace("{session}", session) for a in agent.headless_resume_args),
                    *prompt_args(agent),
                ]
                raw, raw_err, code = run_headless(argv, env, str(work), seconds=180.0)
        else:
            if guided:
                print(f"\n{agent.name} / {case}: {GUIDED[case]}\nThe output is recorded.\n")
            raw, code = run_in_terminal(argv, env, str(work), seconds=8.0, relay=guided)
            raw_err = b""
        runs.append(Run(case, argv, raw, raw_err, code))
    runs = [replace(r, out=sanitize(r.out, home), err=sanitize(r.err, home)) for r in runs]
    for run in runs:
        problems = leftovers(run.out) + leftovers(run.err)
        if problems:
            raise SystemExit(f"refused: {', '.join(problems)} left in the output of {run.case}")
    question = "write the fixtures? [y/N] " if len(runs) > 1 else "write the fixture? [y/N] "
    if guided and not assume_yes and input(question).strip().lower() != "y":
        raise SystemExit("not written")
    target = out_dir / agent.name
    target.mkdir(parents=True, exist_ok=True)
    written = []
    for run in runs:
        binary = target / f"{run.case}.bin"
        binary.write_bytes(run.out)
        if headless:
            binary.with_suffix(".err").write_bytes(run.err)
        meta = {
            "agent": agent.name,
            "case": run.case,
            "version": version,
            "command": [Path(run.argv[0]).name, *run.argv[1:]],
            "home": "user" if guided else "empty",
            "exit_code": run.code,
            "bytes": len(run.out),
            **({"stderr_bytes": len(run.err)} if headless else {}),
            "recorded_at": datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ"),
        }
        binary.with_suffix(".json").write_text(json.dumps(meta, indent=2) + "\n", encoding="utf-8")
        written.append(binary)
    return written


CODEX_COUNTS = {
    "input_token_count": "input_tokens",
    "cached_token_count": "cached_input_tokens",
    "cache_write_token_count": "cache_write_input_tokens",
    "output_token_count": "output_tokens",
    "reasoning_token_count": "reasoning_output_tokens",
}
CODEX_IDS = (
    "conversation.id",
    "request.id",
    "request_id",
    "response.id",
    "response_id",
    "turn_id",
    "traceId",
    "spanId",
)
CODEX_PROMPT = (
    "Run pwd, then run date -u, then run pwd again. Use three separate sequential "
    "tool calls, waiting for each result before starting the next. Then reply ready."
)


def counts(fields: dict[str, object], stdout: bool) -> dict[str, int]:
    result = {}
    for key, name in CODEX_COUNTS.items():
        value = fields.get(name if stdout else key)
        if not stdout and isinstance(value, str) and re.fullmatch(r"[0-9]{1,19}", value):
            value = int(value)
        if type(value) is not int or not 0 <= value < 2**63:
            raise ValueError("invalid count")
        result[name] = value
    return result


class CodexTimeline:
    def __init__(self) -> None:
        self.ids: dict[str, str] = {}
        self.thread = ""
        self.events: list[dict[str, object]] = []
        self.start = time.monotonic_ns()
        self.lock = threading.Lock()

    def alias(self, value: str) -> str:
        return self.ids.setdefault(value, f"id-{len(self.ids) + 1}")

    def emit(self, kind: str, **fields: object) -> None:
        ms = (time.monotonic_ns() - self.start) // 1_000_000
        self.events.append({"ms": ms, "type": kind, **fields})

    def stdout(self, line: bytes) -> None:
        with self.lock:
            event = json.loads(line)
            kind = event["type"]
            if kind == "thread.started":
                thread = event["thread_id"]
                if not isinstance(thread, str) or not re.fullmatch(r"[a-f0-9-]{36}", thread):
                    raise ValueError("invalid thread")
                if self.thread and self.thread != thread:
                    raise ValueError("different thread")
                self.thread = thread
                self.emit(kind, thread_id=self.alias(thread))
            elif kind == "turn.completed":
                self.emit(kind, usage=counts(event["usage"], True))
            elif kind in ("turn.started", "item.started", "item.completed"):
                self.emit(kind)

    def batch(self, body: bytes) -> None:
        with self.lock:
            records = []
            for resource in json.loads(body)["resourceLogs"]:
                for scope in resource["scopeLogs"]:
                    for log in scope["logRecords"]:
                        attrs = {
                            a["key"]: a["value"].get("stringValue", a["value"].get("intValue"))
                            for a in log["attributes"]
                        }
                        name = attrs.get("event.name")
                        if name == "codex.websocket_request":
                            records.append({"type": name})
                        if (
                            name != "codex.sse_event"
                            or attrs.get("event.kind") != "response.completed"
                        ):
                            continue
                        ids = {}
                        for key in CODEX_IDS:
                            value = log.get(key) if key in ("traceId", "spanId") else attrs.get(key)
                            if isinstance(value, str) and value:
                                ids[key] = self.alias(value)
                        records.append(
                            {
                                "type": name,
                                "kind": "response.completed",
                                "ids": ids,
                                "usage": counts(attrs, False),
                            }
                        )
            self.emit("batch", records=records)


def capture_turn(timeline: CodexTimeline, home: Path) -> None:
    class Receiver(http.server.BaseHTTPRequestHandler):
        def log_message(self, format: str, *args: object) -> None:
            pass

        def do_POST(self) -> None:
            size = int(self.headers["Content-Length"])
            if self.path != "/v1/logs" or not 0 < size <= 4_194_304:
                raise ValueError("invalid export")
            timeline.batch(self.rfile.read(size))
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(b"{}")

    failed = threading.Event()

    class Listener(http.server.HTTPServer):
        def handle_error(self, request: object, client_address: object) -> None:
            failed.set()

        def finish_request(
            self,
            request: socket.socket | tuple[bytes, socket.socket],
            client_address: tuple[str, int],
        ) -> None:
            if isinstance(request, socket.socket):
                request.settimeout(5)
            super().finish_request(request, client_address)

    with Listener(("127.0.0.1", 0), Receiver) as server:
        endpoint = f"http://127.0.0.1:{server.server_port}/v1/logs"
        exporter = 'otel.exporter={otlp-http={endpoint="' + endpoint + '",protocol="json"}}'
        cmd = ["codex", "exec"]
        if timeline.thread:
            cmd.append("resume")
        cmd.extend(
            [
                "--ignore-user-config",
                "--skip-git-repo-check",
                "--json",
                "-c",
                "otel.log_user_prompt=false",
                "-c",
                exporter,
            ]
        )
        if timeline.thread:
            cmd.append(timeline.thread)
        cmd.append(CODEX_PROMPT)
        listener = threading.Thread(target=server.serve_forever)
        listener.start()
        try:
            with subprocess.Popen(
                cmd,
                cwd=home / "work",
                env={"HOME": str(home), "CODEX_HOME": str(home), "PATH": os.environ["PATH"]},
                stdin=subprocess.DEVNULL,
                stdout=subprocess.PIPE,
                stderr=subprocess.DEVNULL,
            ) as proc:
                timer = threading.Timer(180, proc.kill)
                timer.start()
                try:
                    if proc.stdout is None:
                        raise ValueError("no pipe")
                    for line in proc.stdout:
                        timeline.stdout(line)
                    if proc.wait():
                        raise ValueError("Codex failed")
                    with timeline.lock:
                        timeline.emit("exit")
                finally:
                    timer.cancel()
                    if proc.poll() is None:
                        proc.kill()
        finally:
            server.shutdown()
            listener.join()
    kinds = [event["type"] for event in timeline.events]
    if failed.is_set() or kinds.count("thread.started") != 1 or kinds.count("turn.completed") != 1:
        raise ValueError("incomplete recording")


def record_codex_otlp(out: Path) -> None:
    versions = (ROOT / "internal/hosts/setup/versions.yaml").read_text(encoding="utf-8")
    pin = re.search(r'^  codex:\n(?:    #.*\n)*    version: "rust-v([0-9.]+)"$', versions, re.M)
    version = subprocess.run(["codex", "--version"], capture_output=True, timeout=10, check=True)
    if not pin or version.stdout.strip() != f"codex-cli {pin[1]}".encode():
        raise ValueError("version mismatch")
    timeline = CodexTimeline()
    pair = {}
    with tempfile.TemporaryDirectory() as tmp:
        home = Path(tmp)
        (home / "work").mkdir()
        source = Path(os.environ.get("CODEX_HOME", Path.home() / ".codex"))
        (home / "auth.json").symlink_to((source / "auth.json").resolve(strict=True))
        for case in ("fresh", "resume"):
            timeline.events = []
            timeline.start = time.monotonic_ns()
            capture_turn(timeline, home)
            pair[case] = json.dumps({"version": pin[1], "events": timeline.events}, indent=2) + "\n"
    out.mkdir(parents=True, exist_ok=True)
    for case, data in pair.items():
        (out / f"otlp-{case}.json").write_text(data, encoding="utf-8")


def main(argv: Sequence[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawTextHelpFormatter
    )
    parser.add_argument("--agent", choices=[*AGENTS, "all"], required=True)
    parser.add_argument("--case", choices=[*AUTOMATIC, *GUIDED, *HEADLESS, "otlp"])
    parser.add_argument(
        "--automatic", action="store_true", help="record all cases that need no sign-in"
    )
    parser.add_argument(
        "--signed-in", action="store_true", help="allow a guided case with the real HOME"
    )
    parser.add_argument(
        "--yes", action="store_true", help="do not ask before a guided case is written"
    )
    parser.add_argument("--out", type=Path, default=TESTDATA)
    args = parser.parse_args(argv)
    if bool(args.case) == args.automatic:
        parser.error("give exactly one of --case and --automatic")
    if args.case == "otlp":
        if args.agent != "codex" or not args.signed_in or not args.yes:
            parser.error("otlp requires --agent codex --signed-in --yes")
        try:
            record_codex_otlp(args.out / "codex")
        except (
            OSError,
            ValueError,
            TypeError,
            KeyError,
            AttributeError,
            RecursionError,
            subprocess.SubprocessError,
        ):
            print(
                "Codex recording failed. Check the pinned version, sign-in and exports.",
                file=sys.stderr,
            )
            return 1
        return 0
    agents = list(AGENTS.values()) if args.agent == "all" else [AGENTS[args.agent]]
    cases = list(AUTOMATIC) if args.automatic else [args.case]
    for agent in agents:
        for case in cases:
            if args.automatic and case in HEADLESS and not agent.headless_args:
                continue  # the agent has no headless start yet
            if args.automatic and case == "signed-out" and not agent.session_args:
                continue  # the runner starts it without a terminal
            for path in record(agent, case, args.signed_in, args.out, args.yes):
                print(f"wrote {path.relative_to(ROOT) if path.is_relative_to(ROOT) else path}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
