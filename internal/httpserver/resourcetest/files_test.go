// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

const (
	pngHead  = "\x89PNG\r\n\x1a\n"
	maxFile  = 10 << 20
	filesURL = "/orchestrator/files"
)

// send uploads a content to a handler. An auth is a bearer token, else the
// session counts. A negative length leaves the length out.
func send(h http.Handler, auth, name string, content []byte, length int64) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1"+filesURL+"?name="+url.QueryEscape(name), bytes.NewReader(content))
	req.ContentLength = length
	req.Host = host
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/octet-stream")
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func (e *env) upload(name, content string) gen.OrchestratorFile {
	e.t.Helper()
	return decode[gen.OrchestratorFile](e.t, send(e.h, "", name, []byte(content), int64(len(content))), http.StatusCreated)
}

func (e *conversationEnv) sayWith(text string, files ...gen.OrchestratorFile) *httptest.ResponseRecorder {
	e.t.Helper()
	ids := []uuid.UUID{}
	for _, f := range files {
		ids = append(ids, f.Id)
	}
	return e.do(http.MethodPost, "/orchestrator/messages", map[string]any{"body": text, "file_ids": ids})
}

func (e *conversationEnv) sent(text string, files ...gen.OrchestratorFile) gen.OrchestratorMessage {
	e.t.Helper()
	return decode[gen.OrchestratorMessage](e.t, e.sayWith(text, files...), http.StatusCreated)
}

func filePath(id uuid.UUID) string { return filesURL + "/" + id.String() }

func TestAnUploadTakesItsTypeFromTheContent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, tc := range []struct{ name, content, media, stored string }{
		{"a.txt", pngHead + "x", "image/png", "a.txt"},
		{"a.png", "\xff\xd8\xff\xe0x", "image/jpeg", "a.png"},
		{"a", "RIFF\x00\x00\x00\x00WEBPx", "image/webp", "a"},
		{"a.log", "%PDF-1.7\n", "application/pdf", "a.log"},
		{"page.html", "<script>alert(1)</script>", "text/plain", "page.html"},
		{"a.svg", `<svg onload="alert(1)"/>`, "text/plain", "a.svg"},
		{`C:\tmp\sub/dir\er` + "\x07ror.log", "line", "text/plain", "error.log"},
		{strings.Repeat("ä", 300), "line", "text/plain", strings.Repeat("ä", 200)},
	} {
		got := e.upload(tc.name, tc.content)
		if got.MediaType != tc.media || got.Name != tc.stored || got.Size != int64(len(tc.content)) {
			t.Errorf("%q: got %s %q of %d bytes", tc.name, got.MediaType, got.Name, got.Size)
		}
	}
	for name, tc := range map[string]struct {
		content []byte
		code    gen.FieldErrorCode
	}{
		"unknown binary": {[]byte("MZ\x00\x01"), gen.UnsupportedFileType},
		"not utf-8":      {[]byte("\xff\xfe\xfd"), gen.UnsupportedFileType},
		"empty":          {nil, gen.Required},
	} {
		p := expectProblem(t, send(e.h, "", "a", tc.content, int64(len(tc.content))), http.StatusBadRequest, gen.ValidationFailed)
		if p.Errors == nil || len(*p.Errors) != 1 || (*p.Errors)[0].Code != tc.code {
			t.Errorf("%s: errors = %+v, want %s", name, p.Errors, tc.code)
		}
	}
}

func TestOnlyTheUploadTakesMoreThanOneMebibyte(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	full := bytes.Repeat([]byte("a"), maxFile)
	for _, length := range []int64{maxFile, -1} {
		if got := decode[gen.OrchestratorFile](t, send(e.h, "", "full.txt", full, length), http.StatusCreated); got.Size != maxFile {
			t.Errorf("size = %d", got.Size)
		}
	}
	more := append(slices.Clone(full), 'a')
	for _, length := range []int64{maxFile + 1, -1} {
		expectProblem(t, send(e.h, "", "more.txt", more, length), http.StatusRequestEntityTooLarge, gen.PayloadTooLarge)
	}
	big := map[string]any{"body": strings.Repeat("a", httpserver.MaxBodyBytes)}
	expectProblem(t, e.do(http.MethodPost, "/orchestrator/messages", big), http.StatusRequestEntityTooLarge, gen.PayloadTooLarge)
}

func TestAMessageTakesItsFilesOrNothing(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	var five []gen.OrchestratorFile
	for _, name := range []string{"1", "2", "3", "4", "5"} {
		five = append(five, e.upload(name, "content "+name))
	}
	sixth := e.upload("6", "six")
	expectProblem(t, e.sayWith("Six", append(slices.Clone(five), sixth)...), http.StatusBadRequest, gen.ValidationFailed)

	other := uuid.New()
	e.exec("INSERT INTO users (id, github_id, github_login, avatar_url, created_at, updated_at) VALUES ($1, 2, 'other', 'https://example.com/b.png', now(), now())", other)
	foreign := e.upload("foreign", "x")
	e.exec("UPDATE orchestrator_files SET user_id = $2 WHERE id = $1", foreign.Id, other)
	removed := e.upload("removed", "x")
	e.exec("UPDATE orchestrator_files SET content = NULL, removed_at = now(), removed_reason = 'deleted' WHERE id = $1", removed.Id)

	slices.Reverse(five)
	m := e.sent("Look", five...)
	got := []string{}
	for _, f := range m.Files {
		got = append(got, f.Name)
	}
	if !slices.Equal(got, []string{"5", "4", "3", "2", "1"}) {
		t.Errorf("files = %v, want the order of the ids", got)
	}
	if list := e.conversation(); len(list[0].Files) != 5 {
		t.Errorf("the list shows %d files", len(list[0].Files))
	}

	before := e.countRows("SELECT count(*) FROM orchestrator_messages")
	for name, file := range map[string]gen.OrchestratorFile{"of another user": foreign, "sent already": five[0], "removed": removed} {
		p := expectProblem(t, e.sayWith(name, sixth, file), http.StatusBadRequest, gen.ValidationFailed)
		if p.Errors == nil || (*p.Errors)[0].Field != "file_ids" || (*p.Errors)[0].Code != gen.InvalidFormat {
			t.Errorf("%s: errors = %+v", name, p.Errors)
		}
	}
	if n := e.countRows("SELECT count(*) FROM orchestrator_messages"); n != before {
		t.Errorf("a refused message stored something: %d messages, want %d", n, before)
	}
	// The sixth file is still free after the refusals.
	e.sent("Six", sixth)
}

func TestWhoReadsUploadsAndDeletesAFile(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	e.mode("built-in")
	unsent := e.upload("error.log", "boom")
	expectProblem(t, e.do(http.MethodGet, filePath(unsent.Id), nil), http.StatusNotFound, gen.NotFound)
	file := e.upload("bild ü.png", pngHead)
	e.sent("Look", file)

	rec := e.do(http.MethodGet, filePath(file.Id), nil)
	if rec.Code != http.StatusOK || rec.Body.String() != pngHead || rec.Header().Get("Content-Type") != "application/octet-stream" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment; filename") || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("download = %d %v %q", rec.Code, rec.Header(), rec.Body.String())
	}

	tokens := e.withTokens()
	turn := e.turn()
	if turn.ReadToken == "" {
		t.Fatal("the turn has no read token")
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"personal token": doWith(tokens, personalToken, http.MethodGet, filePath(file.Id), nil),
		"turn token":     doWith(e.tokens, turn.ReadToken, http.MethodGet, filePath(file.Id), nil),
	} {
		if rec.Code != http.StatusOK || rec.Body.String() != pngHead {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	// The read token of the run of a task.
	expectProblem(t, doWith(tokens, readToken, http.MethodGet, filePath(file.Id), nil), http.StatusForbidden, gen.Forbidden)
	expectProblem(t, doWith(tokens, readToken, http.MethodDelete, filePath(file.Id), nil), http.StatusForbidden, gen.Forbidden)
	expectProblem(t, send(tokens, readToken, "a", []byte("a"), 1), http.StatusForbidden, gen.Forbidden)
	if rec := send(tokens, personalToken, "a", []byte("a"), 1); rec.Code != http.StatusCreated {
		t.Errorf("upload with a personal token = %d", rec.Code)
	}
	expectProblem(t, send(e.tokens, turn.ReadToken, "a", []byte("a"), 1), http.StatusForbidden, gen.Forbidden)
	expectProblem(t, doWith(e.tokens, turn.ReadToken, http.MethodDelete, filePath(file.Id), nil), http.StatusForbidden, gen.Forbidden)

	// A foreign page can neither upload nor delete with the cookie.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/v1"+filePath(file.Id), nil)
	req.Host = host
	req.Header.Set("Origin", "https://evil.example.net")
	rec = httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	expectProblem(t, rec, http.StatusForbidden, gen.OriginNotAllowed)

	e.mode("external")
	wko := e.orchestratorToken()
	if rec := e.asToken(wko, http.MethodGet, filePath(file.Id), "", nil); rec.Code != http.StatusOK {
		t.Errorf("download with the token of the orchestrator = %d %s", rec.Code, rec.Body.String())
	}
	expectProblem(t, send(e.h, wko, "a", []byte("a"), 1), http.StatusForbidden, gen.Forbidden)
	expectProblem(t, e.asToken(wko, http.MethodDelete, filePath(file.Id), "why", nil), http.StatusForbidden, gen.Forbidden)
}

func TestAFileGoesWhenAPersonDeletesItOrItsTimeEnds(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	unsent, kept, old := e.upload("unsent", "a"), e.upload("kept", "b"), e.upload("old", "c")
	deleted := e.upload("deleted.log", "secret")
	m := e.sent("Look", deleted, kept, old)

	for _, id := range []uuid.UUID{deleted.Id, unsent.Id} {
		for range 2 {
			if rec := e.do(http.MethodDelete, filePath(id), nil); rec.Code != http.StatusNoContent {
				t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
			}
		}
		expectProblem(t, e.do(http.MethodGet, filePath(id), nil), http.StatusNotFound, gen.NotFound)
	}
	f := e.message(m.Id).Files[0]
	if f.Name != "deleted.log" || f.Size != 6 || f.RemovedReason == nil || *f.RemovedReason != gen.FileDeleted || f.RemovedAt == nil {
		t.Errorf("deleted file = %+v", f)
	}
	if n := e.countRows("SELECT count(*) FROM orchestrator_files WHERE id = '" + unsent.Id.String() + "'"); n != 0 {
		t.Errorf("an unsent file keeps its row")
	}

	stale, fresh := e.upload("stale", "d"), e.upload("fresh", "e")
	e.exec("UPDATE orchestrator_files SET created_at = now() - interval '25 hours' WHERE id = $1", stale.Id)
	e.exec("UPDATE orchestrator_files SET created_at = now() - interval '91 days' WHERE id = $1", old.Id)
	e.exec("UPDATE orchestrator_files SET created_at = now() - interval '89 days' WHERE id = $1", kept.Id)
	if err := e.runnerHub().ExpireFiles(t.Context()); err != nil {
		t.Fatal(err)
	}
	files := e.message(m.Id).Files
	if files[1].RemovedReason != nil || files[2].RemovedReason == nil || *files[2].RemovedReason != gen.FileExpired || files[2].Name != "old" {
		t.Errorf("after the expiry: %+v", files)
	}
	if rec := e.do(http.MethodGet, filePath(kept.Id), nil); rec.Code != http.StatusOK {
		t.Errorf("an 89 day old file = %d", rec.Code)
	}
	left := e.countRows("SELECT count(*) FROM orchestrator_files WHERE message_id IS NULL")
	if left != 1 {
		t.Errorf("%d uploads wait, want only %s", left, fresh.Name)
	}
}

func (e *conversationEnv) runnerHub() *runnerhub.Hub {
	e.t.Helper()
	store, err := runnerhub.OpenStore(e.t.TempDir())
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = store.Close() })
	shutdown := make(chan struct{})
	e.t.Cleanup(func() { close(shutdown) })
	hub, err := runnerhub.New(runnerhub.Options{Pool: e.pool, Reports: e.svc.Reports(), Store: store, Bus: e.bus, Logger: e.logger, Shutdown: shutdown})
	if err != nil {
		e.t.Fatal(err)
	}
	return hub
}

// download asks the route of the runner with a token.
func download(h http.Handler, value string, run, file uuid.UUID) *httptest.ResponseRecorder {
	return doWith(h, value, http.MethodGet, "/runner/runs/"+run.String()+"/files/"+file.String(), nil)
}

func TestARunnerDownloadsOnlyTheFilesOfItsLiveTurn(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	hub := e.runnerHub()
	h, err := httpserver.New(httpserver.Options{
		Logger: e.logger, Metrics: httpserver.NewMetrics(), Database: e.pool,
		AllowedOrigins: []string{origin}, AllowedHosts: []string{host},
		API: e.api, Events: e.bus, Sessions: noSessions{}, RunnerAuth: hub,
		Routes: []httpserver.Route{{Pattern: httpserver.PatternRunnerFile, Handler: hub.ServeRunFile()}},
	})
	if err != nil {
		t.Fatal(err)
	}
	setToken := func(id uuid.UUID, value string) {
		e.exec("UPDATE runners SET token_hash = $2 WHERE id = $1", id, token.Hash(value))
	}
	setToken(e.runner, "wkr_mine")
	setToken(e.runnerOf("r9", "other", 1, false), "wkr_other")
	e.hub.downloads[e.runner] = true
	hub.SetHosts(e.api.Hosts())

	past := e.upload("past.log", "past")
	e.sent("Earlier", past)
	earlier := e.turn()
	e.finish(earlier, map[string]any{"outcome": "done", "comment": "Seen.", "notes": notes("Nothing.")})

	file := e.upload("error.log", "boom")
	e.sent("Look", file)
	// A turn with a file starts with the strong model.
	start := e.turn()
	want := engine.RunFile{ID: file.Id, MediaType: "text/plain", Size: 4}
	if len(start.Files) != 1 || start.Files[0] != want || !strings.Contains(start.Brief, "files/"+file.Id.String()+".txt: error.log, text/plain, 4 bytes") {
		t.Fatalf("files = %+v, brief:\n%s", start.Files, start.Brief)
	}
	if n := e.countRows("SELECT count(*) FROM orchestrator_turns WHERE stage = 'sort' AND state = 'running'"); n != 0 {
		t.Error("the small model got a turn with a file")
	}
	late := e.upload("late.log", "late")
	e.sent("Later", late)

	rec := download(h, "wkr_mine", start.RunID, file.Id)
	if body, _ := io.ReadAll(rec.Body); rec.Code != http.StatusOK || string(body) != "boom" {
		t.Fatalf("download = %d %s", rec.Code, body)
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"another runner":            download(h, "wkr_other", start.RunID, file.Id),
		"an ended run":              download(h, "wkr_mine", earlier.RunID, past.Id),
		"a file of an earlier turn": download(h, "wkr_mine", start.RunID, past.Id),
		"a file of a later message": download(h, "wkr_mine", start.RunID, late.Id),
		"a run that does not exist": download(h, "wkr_mine", uuid.New(), file.Id),
	} {
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d %s, want 404", name, rec.Code, rec.Body.String())
		}
	}
	// The run of a task of the same runner is live, and still gets no file.
	_, project := e.taskFlow()
	task, work := e.running(project.Id)
	if on := e.runnerOfTask(task.Id); on == nil || *on != e.runner {
		t.Fatalf("the run of the task is on %v, not on this runner", on)
	}
	expectProblem(t, download(h, "wkr_mine", work.RunID, file.Id), http.StatusNotFound, gen.NotFound)
	// The token of a host is known, so it opens the connection, and it is still
	// refused here.
	hostToken := token.HostPrefix + "valid"
	e.exec("INSERT INTO hosts (name, connection, port, key_version, service_token_hash) VALUES ('h', 'command', NULL, NULL, $1)", token.Hash(hostToken))
	connect := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/runner/connect", nil)
	connect.Header.Set("Authorization", "Bearer "+hostToken)
	if _, err := hub.AuthenticateRunner(connect); err != nil {
		t.Fatalf("the host token is not known: %v", err)
	}
	expectProblem(t, download(h, hostToken, start.RunID, file.Id), http.StatusNotFound, gen.NotFound)
	if rec := download(h, "wkr_unknown", start.RunID, file.Id); rec.Code != http.StatusUnauthorized {
		t.Errorf("no runner token: %d, want 401", rec.Code)
	}
	e.exec("UPDATE runners SET enabled = false WHERE id = $1", e.runner)
	expectProblem(t, download(h, "wkr_mine", start.RunID, file.Id), http.StatusNotFound, gen.NotFound)
}
