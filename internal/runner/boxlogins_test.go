// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner

import (
	"bytes"
	"crypto/sha256"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func TestARenewedLoginReachesTheHostAndTheOtherBoxes(t *testing.T) {
	t.Parallel()
	hostDir := t.TempDir()
	host := filepath.Join(hostDir, "auth.json")
	put := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		data, err := os.ReadFile(path) //nolint:gosec // a file of the test
		if err != nil {
			return ""
		}
		return string(data)
	}
	put(host, `{"token":"one"}`)
	var all logins
	homes := []string{t.TempDir(), t.TempDir()}
	var boxes []*loginBox
	for _, home := range homes {
		box, err := all.add(home, []loginFile{{host: host, name: "auth.json"}}, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		boxes = append(boxes, box)
	}
	first, second := filepath.Join(homes[0], "auth.json"), filepath.Join(homes[1], "auth.json")

	put(first, `{"token":"two"}`)
	all.sync(boxes[0])
	if read(host) != `{"token":"two"}` || read(second) != `{"token":"two"}` {
		t.Fatalf("host %q, other box %q", read(host), read(second))
	}

	secret := filepath.Join(hostDir, "secret")
	put(secret, `{"token":"secret"}`)
	for name, plant := range map[string]func(){
		"a link":      func() { _ = os.Remove(first); _ = os.Symlink(secret, first) },
		"a large one": func() { _ = os.Remove(first); put(first, `"`+strings.Repeat("a", maxLoginFile)+`"`) },
		"broken JSON": func() { _ = os.Remove(first); put(first, `{"token":`) },
	} {
		plant()
		all.sync(boxes[0])
		if read(host) != `{"token":"two"}` || read(second) != `{"token":"two"}` {
			t.Errorf("%s was copied: host %q, other box %q", name, read(host), read(second))
		}
	}

	for _, box := range boxes {
		all.remove(box)
	}
	for _, path := range []string{first, second} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("the login stays in the home: %v", err)
		}
	}
	if read(secret) != `{"token":"secret"}` || read(host) != `{"token":"two"}` {
		t.Errorf("secret %q, host %q", read(secret), read(host))
	}
}

func TestAStartingRunnerRemovesTheCopiesACrashLeft(t *testing.T) {
	t.Parallel()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "auth.json")
	put := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put(outside)
	// A task that never runs again, and a turn that was running.
	task := filepath.Join(ws.Root(), "tasks", uuid.NewString(), "home")
	turn := filepath.Join(ws.Root(), "initiatives", uuid.NewString(), "runs", uuid.NewString(), "home")
	gone := []string{filepath.Join(task, ".codex", "auth.json"), filepath.Join(task, ".codex", "auth.json.windkraft"), filepath.Join(turn, ".codex", "auth.json")}
	for _, path := range gone {
		put(path)
	}
	kept := filepath.Join(task, "work.txt")
	put(kept)
	// The agent replaced a directory with a link that leads out of its home.
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(task, "out")); err != nil {
		t.Fatal(err)
	}
	for home, names := range map[string][]string{task: {".codex/auth.json", "out/auth.json"}, turn: {".codex/auth.json"}} {
		if err := noteCopies(home, names); err != nil {
			t.Fatal(err)
		}
	}

	r := newWithoutBox(t, Options{Workspace: ws})
	r.recoverRuns(t.Context())
	// The recovery of the turn writes into its run directory in the background.
	r.jobs.Wait()

	for _, path := range gone {
		if _, err := os.Lstat(path); err == nil {
			t.Errorf("%s is still there", path)
		}
	}
	for _, path := range []string{kept, outside} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestCodexRenewals(t *testing.T) {
	t.Parallel()
	for _, first := range []int{0, 1} {
		var all logins
		host := filepath.Join(t.TempDir(), "auth.json")
		put := func(path, value string) {
			t.Helper()
			if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		initial := `{"tokens":{"id_token":"a.e30.c","refresh_token":"test","access_token":"initial"}}`
		renewed := `{"tokens":{"id_token":"a.e30.c","refresh_token":"test","access_token":"renewed"}}`
		put(host, initial)
		name := ".codex/auth.json"
		var boxes []*loginBox
		for range 5 {
			b, err := all.add(t.TempDir(), []loginFile{{host: host, name: name, codex: true}}, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			boxes = append(boxes, b)
		}
		for i, b := range boxes {
			candidate := renewed
			if i == 0 {
				candidate = `{"auth_mode":"chatgpt"}`
			}
			put(filepath.Join(b.home, name), candidate)
		}
		check := func(expected string) {
			t.Helper()
			data, err := hostLogin(host)
			if err != nil || string(data) != expected {
				t.Error("unexpected host login")
			}
		}
		all.sync(boxes[first])
		if first == 0 {
			check(initial)
			all.sync(boxes[1])
		}
		check(renewed)
		fresh := `{"tokens":{"id_token":"a.e30.c","refresh_token":"test","access_token":"fresh"}}`
		put(host, fresh)
		start := make(chan struct{})
		end := make(chan struct{}, 5)
		for _, b := range boxes {
			go func() { <-start; all.remove(b); end <- struct{}{} }()
		}
		close(start)
		for range boxes {
			<-end
			check(fresh)
		}
	}
}

func TestCodexPromotionLeavesNoStageOrDeletedLogin(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	host := filepath.Join(dir, "auth.json")
	data := []byte(`{"OPENAI_API_KEY":"initial"}`)
	if err := os.WriteFile(host, data, 0o600); err != nil {
		t.Fatal(err)
	}
	file := loginFile{host: host, name: "auth.json", codex: true}
	baseline := sha256.Sum256(data)
	if promote(file, baseline, []byte(`{"tokens":{}}`)) {
		t.Fatal("accepted incomplete credentials")
	}
	if matches, err := filepath.Glob(filepath.Join(dir, ".auth-*")); err != nil || len(matches) != 0 {
		t.Error("left a staged login")
	}
	if err := os.Remove(host); err != nil {
		t.Fatal(err)
	}
	if promote(file, baseline, data) {
		t.Error("restored a deleted login")
	}
	file.create = true
	if !promote(file, [32]byte{}, data) {
		t.Error("could not sign in for the first time")
	}
}

func TestCodexCopiesOnlyIntoUnchangedPeers(t *testing.T) {
	t.Parallel()
	var all logins
	initial := []byte(`{"tokens":{"id_token":"a.e30.c","refresh_token":"test","access_token":"initial"}}`)
	next := []byte(`{"tokens":{"id_token":"a.e30.c","refresh_token":"test","access_token":"next"}}`)
	pending := []byte(`{"tokens":{"id_token":"a.e30.c","refresh_token":"test","access_token":"pending"}}`)
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	newHost := func() string {
		path := filepath.Join(t.TempDir(), "auth.json")
		write(path, initial)
		return path
	}
	add := func(host string) *loginBox {
		t.Helper()
		b, err := all.add(t.TempDir(), []loginFile{{host: host, name: "auth.json", codex: true}}, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	host := newHost()
	writer, peer, busy := add(host), add(host), add(host)
	other := add(newHost())
	if writer.group == other.group {
		t.Fatal("different login directories share a lock")
	}
	path := func(b *loginBox) string { return filepath.Join(b.home, "auth.json") }
	write(path(writer), next)
	write(path(busy), pending)
	write(path(other), pending)
	all.sync(writer)
	check := func(file string, want []byte) {
		t.Helper()
		got, err := hostLogin(file)
		if err != nil || !bytes.Equal(got, want) {
			t.Error("wrong login after renewal")
		}
	}
	check(path(peer), next)
	check(path(busy), pending)
	all.remove(busy)
	check(host, next)
	write(path(peer), pending)
	all.remove(peer)
	check(host, pending)
	all.remove(other)
	check(other.files[0].host, pending)
	all.remove(writer)
	check(host, pending)
}

func TestConcurrentCodexPromotion(t *testing.T) {
	t.Parallel()
	var all logins
	const initial = `{"OPENAI_API_KEY":"initial"}`
	const renewed = `{"OPENAI_API_KEY":"renewed"}`
	const name = "auth.json"
	put := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	add := func(host string) *loginBox {
		t.Helper()
		b, err := all.add(t.TempDir(), []loginFile{{host: host, name: name, codex: true}}, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	host := filepath.Join(t.TempDir(), name)
	put(host, initial)
	writer, peer := add(host), add(host)
	const fixture = `"tokens":{"id_token":"a.e30.c","refresh_token":"test","access_token":"next"}`
	for label, candidate := range map[string]string{
		"incomplete":       `{"tokens":{"access_token":"test"}}`,
		"empty mode":       `{"auth_mode":"",` + fixture + `}`,
		"duplicate mode":   `{"auth_mode":"chatgpt","auth_mode":"chatgpt",` + fixture + `}`,
		"empty key":        `{"OPENAI_API_KEY":"",` + fixture + `}`,
		"numeric email":    strings.Replace(`{`+fixture+`}`, "e30", "eyJlbWFpbCI6MX0", 1),
		"duplicate access": strings.Replace(`{`+fixture+`}`, `"next"`, `"next","access_token":"another"`, 1),
	} {
		put(filepath.Join(writer.home, name), candidate)
		all.sync(writer)
		for _, path := range []string{host, filepath.Join(peer.home, name)} {
			if data, err := hostLogin(path); err != nil || string(data) != initial {
				t.Fatalf("%s replaced a login", label)
			}
		}
	}
	other := filepath.Join(t.TempDir(), name)
	put(other, initial)
	independent := add(other)
	put(filepath.Join(independent.home, name), renewed)
	boxes := []*loginBox{writer, peer, add(host), add(host), add(host)}
	for _, b := range boxes[1:] {
		put(filepath.Join(b.home, name), renewed)
	}
	start := make(chan struct{})
	end := make(chan struct{}, len(boxes))
	writer.group.mu.Lock()
	for _, b := range boxes {
		go func() { <-start; all.remove(b); end <- struct{}{} }()
	}
	close(start)
	all.remove(independent)
	writer.group.mu.Unlock()
	if data, err := hostLogin(other); err != nil || string(data) != renewed {
		t.Error("independent login did not renew")
	}
	for left := len(boxes); left > 0; {
		// Observe the rename with one open. hostLogin also checks the
		// inode and rejects a replacement between Lstat and OpenFile.
		data, err := os.ReadFile(host) //nolint:gosec // the synthetic login in the test directory
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != initial && string(data) != renewed {
			t.Fatal("reader saw a partial login")
		}
		select {
		case <-end:
			left--
		default:
		}
	}
	if data, err := hostLogin(host); err != nil || string(data) != renewed {
		t.Error("no renewal reached the host")
	}
}

func TestDirectCodexHomes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var all logins
	open := func(create bool) (string, finishHome) {
		t.Helper()
		local, done, err := all.privateHome(t.TempDir(), []string{"CODEX_HOME=" + dir}, create, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		return lookupEnv(local)("CODEX_HOME"), done
	}
	put := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	first, finish := open(false)
	put(filepath.Join(first, "sessions", "session"), "first")
	if err := finish(true); err != nil {
		t.Fatal(err)
	}
	resume, end := open(false)
	sessions, err := os.OpenRoot(filepath.Join(resume, "sessions"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	if data, err := sessions.ReadFile("session"); err != nil || string(data) != "first" {
		t.Error("lost the first session")
	}
	if err := end(true); err != nil {
		t.Fatal(err)
	}
	host := filepath.Join(dir, "auth.json")
	const old = `{"OPENAI_API_KEY":"old"}`
	const fresh = `{"OPENAI_API_KEY":"new"}`
	put(host, old)
	for _, tc := range []struct {
		candidate         string
		success, conflict bool
	}{
		{fresh, false, false}, {`{}`, true, false}, {fresh, true, true},
	} {
		put(host, old)
		local, done := open(true)
		put(filepath.Join(local, "auth.json"), tc.candidate)
		if tc.conflict {
			put(host, old+" ")
		}
		if err := done(tc.success); (err != nil) != tc.success {
			t.Error("unexpected installation result")
		}
		if data, err := hostLogin(host); err != nil || strings.TrimSpace(string(data)) != old {
			t.Error("overwrote a working login")
		}
	}
	put(filepath.Join(dir, "config.toml"), `cli_auth_credentials_store = "keyring"`)
	signIn, done := open(true)
	if err := done(true); err != nil {
		t.Fatal(err)
	}
	status, done := open(false)
	if signIn != dir || status != signIn {
		t.Error("keyring account changed")
	}
	if err := done(true); err != nil {
		t.Fatal(err)
	}
}

func TestCodexRejectionUsesTheCommandCopy(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	env := []string{"CODEX_HOME=" + dir}
	host := filepath.Join(dir, "auth.json")
	put := func(value string) {
		t.Helper()
		if err := os.WriteFile(host, []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put(`{"OPENAI_API_KEY":"old"}`)
	old := credentialID(env)
	var all logins
	b, err := all.add(t.TempDir(), []loginFile{{host: host, name: "auth.json", codex: true}}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	put(`{"OPENAI_API_KEY":"fresh"}`)
	fresh := credentialID(env)
	var gate loginGate
	gate.reject("", commandCredential(env, &runBox{logins: b}).id, fresh)
	if old == fresh || gate.snapshot("").id != old {
		t.Fatal("rejected the host instead of the private copy")
	}
	gate.recover("", gate.snapshot(""), fresh, fresh)
	if gate.snapshot("") != nil {
		t.Error("could not recover the new login")
	}
}

func TestCodexLaunchCredential(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	env := []string{"CODEX_HOME=" + dir}
	if commandCredential(env, nil).incomplete {
		t.Fatal("a missing file prevented a non-file login")
	}
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"auth_mode":"chatgpt"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !commandCredential(env, nil).incomplete {
		t.Fatal("accepted a tokenless file")
	}
	if key := commandCredential(append(env, "CODEX_API_KEY=synthetic"), nil); key.incomplete || key.id == ([32]byte{}) {
		t.Fatal("ignored the environment key")
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(`cli_auth_credentials_store = "keyring"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if commandCredential(env, nil).incomplete {
		t.Fatal("a stale file prevented an explicit keyring login")
	}
}
