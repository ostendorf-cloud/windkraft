#!/bin/sh
# SPDX-License-Identifier: Elastic-2.0
# Adds this machine to windkraft as a host. windkraft serves this script with the values below
# filled in. It holds no secret. The whole body is a function that the last line calls, so a
# download that broke off runs nothing.
set -eu

SERVER=@@SERVER@@
VERSION=@@VERSION@@
RELEASE_BASE=@@RELEASE_BASE@@
IDENTITY=@@IDENTITY@@
ISSUER=@@ISSUER@@
COSIGN_URL_AMD64=@@COSIGN_URL_AMD64@@
COSIGN_SHA_AMD64=@@COSIGN_SHA_AMD64@@
COSIGN_URL_ARM64=@@COSIGN_URL_ARM64@@
COSIGN_SHA_ARM64=@@COSIGN_SHA_ARM64@@
# Where the file system of the machine starts. Only a test sets another one.
ROOT=''
KEEP_RUNNING=https://docs.windkraft.dev/guides/run-a-runner-on-windows#keep-wsl-running

say() { printf '%s\n' "$*"; }
die() {
	printf '%s\n' "$*" >&2
	exit 1
}

missing=''
need() { missing="$missing  - $*
"; }

is_wsl() { grep -qi microsoft "$ROOT/proc/sys/kernel/osrelease" 2>/dev/null; }

# The name of the WSL distribution. sudo drops the variable, so it is read from a parent process.
distro() {
	pid=$$
	while [ "$pid" -gt 1 ] 2>/dev/null; do
		name=$(tr '\0' '\n' <"/proc/$pid/environ" 2>/dev/null | sed -n 's/^WSL_DISTRO_NAME=//p' | head -n 1)
		if [ -n "$name" ]; then
			printf '%s' "$name"
			return
		fi
		pid=$(sed -n 's/^PPid:[[:space:]]*//p' "/proc/$pid/status" 2>/dev/null || true)
	done
	printf '%s' '<name>'
}

# wsl_conf prints /etc/wsl.conf with the settings windkraft needs and every other line as it is.
wsl_conf() {
	file="$ROOT/etc/wsl.conf"
	[ -f "$file" ] || file=/dev/null
	awk '
		BEGIN {
			n = split("boot.systemd=true automount.enabled=false automount.mountFsTab=false interop.enabled=false interop.appendWindowsPath=false", list, " ")
			for (i = 1; i <= n; i++) {
				split(list[i], kv, "=")
				split(kv[1], sk, ".")
				order[i] = tolower(kv[1])
				section[order[i]] = sk[1]
				name[order[i]] = sk[2]
				value[order[i]] = kv[2]
			}
		}
		function flush(s,    i, k) {
			for (i = 1; i <= n; i++) {
				k = order[i]
				if (section[k] == s && !done[k]) {
					print name[k] "=" value[k]
					done[k] = 1
				}
			}
		}
		/^[ \t]*\[/ {
			flush(current)
			current = tolower($0)
			gsub(/[][ \t\r]/, "", current)
			seen[current] = 1
			print
			next
		}
		/^[ \t]*[A-Za-z]+[ \t]*=/ {
			key = $0
			sub(/[ \t]*=.*/, "", key)
			sub(/^[ \t]*/, "", key)
			k = current "." tolower(key)
			if (k in value) {
				got = $0
				sub(/^[^=]*=[ \t]*/, "", got)
				sub(/[ \t\r]*(#.*)?$/, "", got)
				if (!done[k]) {
					if (tolower(got) == value[k]) print
					else print name[k] "=" value[k]
					done[k] = 1
				}
				next
			}
		}
		{ print }
		END {
			flush(current)
			for (i = 1; i <= n; i++) {
				k = order[i]
				if (!done[k] && !seen[section[k]]) {
					print "[" section[k] "]"
					seen[section[k]] = 1
					flush(section[k])
				}
			}
		}
	' "$file"
}

check_machine() {
	[ "$(id -u)" = 0 ] || need "root: run the command with sudo"
	release=$(. "$ROOT/etc/os-release" 2>/dev/null && printf '%s %s' "${ID:-}" "${VERSION_ID:-}" || true)
	case $release in
	"debian 12" | "debian 13" | "ubuntu 22.04" | "ubuntu 24.04" | "ubuntu 26.04") ;;
	*) need "Debian 12 or 13, or Ubuntu 22.04, 24.04 or 26.04 (this is: ${release:-unknown})" ;;
	esac
	case $(uname -m) in
	x86_64) arch=amd64 cosign_url=$COSIGN_URL_AMD64 cosign_sha=$COSIGN_SHA_AMD64 ;;
	aarch64) arch=arm64 cosign_url=$COSIGN_URL_ARM64 cosign_sha=$COSIGN_SHA_ARM64 ;;
	*) need "the architecture x86_64 or aarch64" ;;
	esac
	# In WSL the script turns systemd on itself.
	if [ "$(cat "$ROOT/proc/1/comm" 2>/dev/null)" != systemd ] && ! is_wsl; then
		need "systemd as the init system (PID 1): a container does not work"
	fi
	free=$(df -Pk "$ROOT/var/lib" 2>/dev/null | awk 'NR == 2 { print $4 }')
	[ "${free:-0}" -ge 10485760 ] 2>/dev/null || need "10 GiB of free space on /var/lib"
	for program in curl tar sha256sum awk; do
		command -v "$program" >/dev/null 2>&1 || need "the program $program"
	done
	if command -v curl >/dev/null 2>&1; then
		curl -fsS --max-time 20 -o /dev/null "$SERVER/v1/instance" || need "a connection to $SERVER"
	fi
}

describe() {
	say "This adds the machine to Windkraft at $SERVER. The script will:"
	say "  - install the runner program $VERSION, whose signature it checks, in /opt/windkraft-host"
	say "  - start the service windkraft-host, which runs as root and connects to the server"
	say "The service does a fixed set of operations that you start in Windkraft: check, set up, update,"
	say "remove the runner and send the login. It runs no other command. It updates itself to the"
	say "release of the server, and only to a signed one."
	if is_wsl; then
		say ""
		say "This is WSL. Use a distribution that serves only Windkraft: the script turns off the Windows"
		say "drives and the start of Windows programs for this whole distribution in /etc/wsl.conf, and"
		say "turns systemd on."
	else
		say "A later set-up installs a firewall that drops incoming traffic except SSH, installs"
		say "security updates and turns off password login where an SSH key remains."
	fi
}

confirm() {
	[ "$yes" = 1 ] && return 0
	printf 'Continue? [y/N] '
	answer=''
	read -r answer </dev/tty || die "There is no terminal to ask: run the command again with --yes."
	case $answer in
	y | Y | yes) ;;
	*) die "Nothing was changed." ;;
	esac
}

prepare_wsl() {
	new=$(wsl_conf)
	old=$(cat "$ROOT/etc/wsl.conf" 2>/dev/null || true)
	if [ "$new" != "$old" ]; then
		printf '%s\n' "$new" >"$ROOT/etc/wsl.conf.windkraft"
		chmod 0644 "$ROOT/etc/wsl.conf.windkraft"
		mv -f "$ROOT/etc/wsl.conf.windkraft" "$ROOT/etc/wsl.conf"
		say ""
		say "/etc/wsl.conf is changed. It counts from the next start of the distribution. Run this in"
		say "Windows, then start the distribution again and run the same command:"
		say ""
		say "  wsl --terminate $(distro)"
		say ""
		say "The token was not used."
		exit 0
	fi
	[ "$(cat "$ROOT/proc/1/comm" 2>/dev/null)" = systemd ] ||
		die "systemd does not run yet. Run 'wsl --terminate $(distro)' in Windows, then run the command again."
}

sha_is() { [ -f "$1" ] && printf '%s  %s\n' "$2" "$1" | sha256sum -c - >/dev/null 2>&1; }

install_program() {
	opt="$ROOT/opt/windkraft-host"
	install -d -m 0755 "$opt"
	if ! sha_is "$opt/cosign" "$cosign_sha"; then
		curl -fsSL --proto '=https' --retry 3 -o "$opt/cosign.new" "$cosign_url"
		sha_is "$opt/cosign.new" "$cosign_sha" || die "cosign does not match its pinned checksum. Nothing was installed."
		chmod 0755 "$opt/cosign.new"
		mv -f "$opt/cosign.new" "$opt/cosign"
	fi
	if [ ! -x "$opt/$VERSION/windkraft-runner" ]; then
		archive="windkraft-runner_${VERSION}_linux_${arch}.tar.gz"
		tmp=$(mktemp -d "$opt/.download.XXXXXX")
		trap 'rm -rf "$tmp"' EXIT
		curl -fsSL --proto '=https' --retry 3 -o "$tmp/$archive" "${RELEASE_BASE}v$VERSION/$archive"
		curl -fsSL --proto '=https' --retry 3 -o "$tmp/$archive.sigstore.json" "${RELEASE_BASE}v$VERSION/$archive.sigstore.json"
		TUF_ROOT="$opt/sigstore" "$opt/cosign" verify-blob --bundle "$tmp/$archive.sigstore.json" \
			--certificate-identity "$IDENTITY" --certificate-oidc-issuer "$ISSUER" "$tmp/$archive" ||
			die "The signature of $archive is not the one of the release workflow. Nothing was installed."
		tar -xzf "$tmp/$archive" -C "$tmp" windkraft-runner
		got=$("$tmp/windkraft-runner" version | awk '{ print $2 }')
		[ "$got" = "$VERSION" ] || die "The archive holds the runner $got instead of $VERSION. Nothing was installed."
		install -d -m 0755 "$opt/$VERSION"
		install -m 0755 "$tmp/windkraft-runner" "$opt/$VERSION/windkraft-runner"
		rm -rf "$tmp"
		trap - EXIT
	fi
	ln -sfn "/opt/windkraft-host/$VERSION" "$opt/current"
}

# held_open says whether a process like the one of the task keeps the distribution running. It
# cannot see the task itself, because the start of Windows programs is off.
held_open() {
	for file in "$ROOT"/proc/[0-9]*/cmdline; do
		[ "$(tr '\0' ' ' <"$file")" = "sleep infinity " ] && return 0
	done 2>/dev/null
	return 1
}

after_wsl() {
	say ""
	if held_open; then
		say "WSL stops a distribution that nothing uses. A process 'sleep infinity' keeps this one running"
		say "now, so you need no second task. The script cannot see whether a task starts it again after"
		say "a restart of Windows. How to set that up:"
		say "  $KEEP_RUNNING"
		return
	fi
	say "WSL stops a distribution that nothing uses. This task keeps it running and starts it when you"
	say "sign in to Windows. Open PowerShell as administrator, with the Windows account that installed"
	say "the distribution, and run these commands. They were not tried on Windows yet."
	say ""
	say "  \$action = New-ScheduledTaskAction -Execute conhost.exe -Argument '--headless wsl.exe -d $(distro) -u root -e sleep infinity'"
	say "  \$trigger = New-ScheduledTaskTrigger -AtLogOn -User \"\$env:USERDOMAIN\\\$env:USERNAME\""
	say "  \$settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries"
	say "  \$settings.ExecutionTimeLimit = 'PT0S'"
	say "  Register-ScheduledTask -TaskName windkraft -Action \$action -Trigger \$trigger -Settings \$settings -Force"
	say "  Start-ScheduledTask -TaskName windkraft"
	say ""
	say "The task opens no window. This way needs no password, but after a restart of Windows somebody"
	say "must sign in. A start with Windows, without a sign-in, needs the password of the account and is"
	say "not tested:"
	say "  $KEEP_RUNNING"
}

main() {
	token='' stdin=0 yes=0
	while [ $# -gt 0 ]; do
		case $1 in
		--token)
			[ $# -gt 1 ] || die "--token needs a value"
			token=$2
			shift 2
			;;
		--token-stdin)
			stdin=1
			shift
			;;
		--yes)
			yes=1
			shift
			;;
		*) die "unknown argument: $1" ;;
		esac
	done
	if [ "$stdin" = 1 ]; then
		[ -z "$token" ] || die "--token and --token-stdin do not go together"
		# Without a line break at the end read fails, but the token is there.
		IFS= read -r token || [ -n "$token" ] || die "--token-stdin found no token on the standard input"
	fi
	arch='' cosign_url='' cosign_sha=''
	check_machine
	[ -n "$token" ] || [ -s "$ROOT/etc/windkraft-host/token" ] || need "the token of the command: copy the whole command from Windkraft"
	[ -z "$missing" ] || die "This machine cannot be added yet. Nothing was changed and the token was not used. Missing:
$missing"
	describe
	confirm
	if is_wsl; then
		prepare_wsl
	fi
	install_program
	# The token goes over standard input, so it is in no list of processes.
	printf '%s\n' "$token" | "$ROOT/opt/windkraft-host/current/windkraft-runner" host-service enroll --server "$SERVER"
	say "The machine is added. Windkraft shows the host as connected."
	if is_wsl; then
		after_wsl
	fi
}

main "$@"
