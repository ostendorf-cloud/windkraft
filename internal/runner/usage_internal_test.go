// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	logsdata "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
)

// exportJSON builds the OTLP JSON export of Claude Code with one request per
// id, next to a record of the user that must never get through.
func exportJSON(ids ...string) []byte {
	str := func(k, v string) string { return fmt.Sprintf(`{"key":%q,"value":{"stringValue":%q}}`, k, v) }
	records := []string{`{"timeUnixNano":"1797693820824000000","body":{"stringValue":"claude_code.user_prompt"},"attributes":[` +
		str("user.email", "person@example.invalid") + `,` + str("prompt", "secret prompt") + `]}`}
	for i, id := range ids {
		records = append(records, fmt.Sprintf(`{"timeUnixNano":"%d","body":{"stringValue":"claude_code.api_request"},"attributes":[%s,%s,%s,`+
			`{"key":"input_tokens","value":{"intValue":"7"}},{"key":"output_tokens","value":{"intValue":"3"}},`+
			`{"key":"cache_read_tokens","value":{"intValue":"100"}},{"key":"cache_creation_tokens","value":{"intValue":"1"}},`+
			`{"key":"cost_usd","value":{"doubleValue":0.5}}]}`,
			1797693821594000000+int64(i), str("request_id", id), str("model", "claude-fake-1"), str("user.email", "person@example.invalid")))
	}
	return []byte(`{"resourceLogs":[{"scopeLogs":[{"logRecords":[` + strings.Join(records, ",") + `]}]}]}`)
}

func exportProto(t *testing.T, ids ...string) []byte {
	t.Helper()
	var req logsdata.LogsData
	if err := protojson.Unmarshal(exportJSON(ids...), &req); err != nil {
		t.Fatal(err)
	}
	b, err := proto.Marshal(&req)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func newTestSink(t *testing.T) (*usageSink, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := startUsageSink(t.Context(), dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(t.Context(), time.Second) })
	return s, dir
}

// reply is an answer that is read and closed already.
type reply struct {
	StatusCode int
	Header     http.Header
}

func post(t *testing.T, url, contentType string, body []byte, headers ...string) (*reply, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(resp.Body)
	return &reply{StatusCode: resp.StatusCode, Header: resp.Header}, data
}

func TestUsageSinkTakesProtobufAndJSON(t *testing.T) {
	t.Parallel()
	s, dir := newTestSink(t)
	if !strings.HasPrefix(s.Endpoint(), "http://127.0.0.1:") || !strings.HasSuffix(s.Endpoint(), "/v1/logs") {
		t.Fatalf("endpoint %q", s.Endpoint())
	}

	resp, body := post(t, s.Endpoint(), "application/x-protobuf", exportProto(t, "req_a", "req_b"))
	if resp.StatusCode != http.StatusOK || len(body) != 0 || resp.Header.Get("Content-Type") != "application/x-protobuf" {
		t.Fatalf("protobuf: %d %q %q", resp.StatusCode, body, resp.Header.Get("Content-Type"))
	}
	resp, body = post(t, s.Endpoint(), "application/json", exportJSON("req_c"))
	if resp.StatusCode != http.StatusOK || string(body) != "{}" {
		t.Fatalf("json: %d %q", resp.StatusCode, body)
	}
	s.Close(t.Context(), time.Second)

	rep, _ := readUsage(dir)
	if rep == nil || rep.Requests != 3 || rep.CostedRequests != 3 || rep.InputTokens != 21 || rep.OutputTokens != 9 ||
		rep.CacheReadTokens != 300 || rep.CacheCreationTokens != 3 || rep.CostMicros != 1_500_000 || len(rep.Events) != 3 {
		t.Fatalf("report %+v", rep)
	}
	if len(rep.Models) != 1 || rep.Models[0] != "claude-fake-1" {
		t.Fatalf("models %v", rep.Models)
	}
	raw, err := os.ReadFile(filepath.Join(dir, usageName)) //nolint:gosec // a path of the test
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"person@example.invalid", "secret prompt", "user.email"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("%s holds %q", usageName, secret)
		}
	}
}

func TestUsageSinkCountsARepeatedRequestOnce(t *testing.T) {
	t.Parallel()
	s, dir := newTestSink(t)
	post(t, s.Endpoint(), "application/json", exportJSON("req_a", "req_b", "req_a"))
	post(t, s.Endpoint(), "application/json", exportJSON("req_b", "req_c"))
	s.Close(t.Context(), time.Second)
	if rep, _ := readUsage(dir); rep == nil || rep.Requests != 3 || len(rep.Events) != 3 {
		t.Fatalf("report %+v", rep)
	}
	// A line twice in the file, as after a restart of the receiver, counts once too.
	f, err := os.OpenFile(filepath.Join(dir, usageName), os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // a path of the test
	if err != nil {
		t.Fatal(err)
	}
	line, _ := json.Marshal(usage.Event{RequestID: "req_a", Model: "claude-fake-1", OccurredAt: time.Now()})
	_, _ = f.Write(append(line, '\n'))
	_ = f.Close()
	if rep, _ := readUsage(dir); rep.Requests != 3 {
		t.Fatalf("requests %d, want 3", rep.Requests)
	}
}

func TestUsageSinkRefusesWhatIsNotTheExport(t *testing.T) {
	t.Parallel()
	s, dir := newTestSink(t)
	// Change the first character to another one: a token that starts with the new one would stay the same.
	first := "x"
	if strings.HasPrefix(s.token, first) {
		first = "y"
	}
	wrongToken := strings.Replace(s.Endpoint(), s.token, first+s.token[1:], 1)
	if resp, _ := post(t, wrongToken, "application/json", exportJSON("req_a")); resp.StatusCode != http.StatusNotFound {
		t.Errorf("wrong token: %d", resp.StatusCode)
	}
	noToken := "http://" + s.listener.Addr().String() + "/v1/logs"
	if resp, _ := post(t, noToken, "application/json", exportJSON("req_a")); resp.StatusCode != http.StatusNotFound {
		t.Errorf("no token: %d", resp.StatusCode)
	}
	big := bytes.Repeat([]byte(" "), usageBodyLimit+1)
	if resp, _ := post(t, s.Endpoint(), "application/json", big); resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("large body: %d", resp.StatusCode)
	}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, s.Endpoint(), nil)
	getResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = getResp.Body.Close()
	if getResp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", getResp.StatusCode)
	}
	s.Close(t.Context(), time.Second)
	if rep, _ := readUsage(dir); rep != nil {
		t.Errorf("refused requests left usage %+v", rep)
	}
}

// An export with the input of tools is large: it must keep its numbers.
func TestUsageSinkTakesALargeExportAndRefusesOneBeyondTheLimit(t *testing.T) {
	t.Parallel()
	s, dir := newTestSink(t)
	// Space between the values is valid JSON and makes the body as large as wanted.
	padded := func(id string, size int) []byte {
		body := exportJSON(id)
		return append(bytes.Repeat([]byte(" "), size-len(body)), body...)
	}
	if resp, _ := post(t, s.Endpoint(), "application/json", padded("req_a", 10<<20)); resp.StatusCode != http.StatusOK {
		t.Errorf("10 MiB: %d", resp.StatusCode)
	}
	if resp, _ := post(t, s.Endpoint(), "application/json", padded("req_b", usageBodyLimit+1)); resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("over the limit: %d", resp.StatusCode)
	}
	s.Close(t.Context(), time.Second)
	if rep, _ := readUsage(dir); rep == nil || rep.Requests != 1 || rep.InputTokens != 7 {
		t.Fatalf("report %+v", rep)
	}
}

func TestUsageLogKeepsEachSkillOnceAndAtMostOneHundred(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	l, err := openUsageLog(dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	l.addSkills([]string{"twice", "twice", "", "bad\nname", strings.Repeat("x", wire.MaxSkillNameBytes+1)})
	names := make([]string, wire.MaxRunSkills)
	for i := range names {
		names[i] = fmt.Sprintf("s%03d", i)
	}
	l.addSkills(names)
	l.close()
	data, err := os.ReadFile(filepath.Join(dir, usageName)) //nolint:gosec // a file of the test
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), "\n"); n != wire.MaxRunSkills {
		t.Errorf("%d lines", n)
	}
	rep, got := readUsage(dir)
	if rep != nil || len(got) != wire.MaxRunSkills || got[len(got)-1] != "twice" || slices.Contains(got, "s099") {
		t.Errorf("usage %+v, skills %v", rep, got)
	}
}

func TestUsageSinkAnswersOkWhateverTheBodyHolds(t *testing.T) {
	t.Parallel()
	s, dir := newTestSink(t)
	for name, c := range map[string]struct{ contentType, body string }{
		"not json":     {"application/json", "person@example.invalid is here"},
		"not protobuf": {"application/x-protobuf", "\xff\xff\xff"},
		"other type":   {"text/plain", "hello"},
		"no type":      {"", "hello"},
	} {
		if resp, _ := post(t, s.Endpoint(), c.contentType, []byte(c.body)); resp.StatusCode != http.StatusOK {
			t.Errorf("%s: %d, want 200", name, resp.StatusCode)
		}
	}
	s.Close(t.Context(), time.Second)
	if rep, _ := readUsage(dir); rep != nil {
		t.Errorf("a broken body left usage %+v", rep)
	}
}

func TestUsageSinkReadsGzip(t *testing.T) {
	t.Parallel()
	s, dir := newTestSink(t)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(exportJSON("req_a"))
	_ = zw.Close()
	if resp, _ := post(t, s.Endpoint(), "application/json", buf.Bytes(), "Content-Encoding", "gzip"); resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	s.Close(t.Context(), time.Second)
	if rep, _ := readUsage(dir); rep == nil || rep.Requests != 1 {
		t.Fatalf("report %+v", rep)
	}
}

func TestUsageSinkLogsNothingOfTheBody(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	dir := t.TempDir()
	s, err := startUsageSink(t.Context(), dir, slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	post(t, s.Endpoint(), "application/json", []byte(`{"user.email":"person@example.invalid" broken`))
	s.Close(t.Context(), time.Second)
	if logs.Len() == 0 || strings.Contains(logs.String(), "person@example.invalid") || strings.Contains(logs.String(), s.token) {
		t.Fatalf("log %q", logs.String())
	}
}

func TestUsageBeyondTheEventLimitCountsInTheSums(t *testing.T) {
	t.Parallel()
	s, dir := newTestSink(t)
	total := usage.MaxEvents + 5
	for from := 0; from < total; from += 2500 {
		ids := make([]string, 0, 2500)
		for i := from; i < min(from+2500, total); i++ {
			ids = append(ids, fmt.Sprintf("req_%d", i))
		}
		post(t, s.Endpoint(), "application/json", exportJSON(ids...))
	}
	s.Close(t.Context(), time.Second)
	rep, _ := readUsage(dir)
	if rep == nil || rep.Requests != int64(total) || len(rep.Events) != usage.MaxEvents || rep.InputTokens != int64(7*total) {
		t.Fatalf("requests %d, events %d", rep.Requests, len(rep.Events))
	}
}

func TestReadUsageSkipsBrokenLinesAndEmptyFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if rep, _ := readUsage(dir); rep != nil {
		t.Error("a missing file gave usage")
	}
	good, _ := json.Marshal(usage.Event{RequestID: "a", Model: "m", InputTokens: 4, OccurredAt: time.Now()})
	data := "not json\n" + string(good) + "\n{\"request_id\":\"\",\"model\":\"m\"}\n" + string(good[:10])
	if err := os.WriteFile(filepath.Join(dir, usageName), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if rep, _ := readUsage(dir); rep == nil || rep.Requests != 1 || rep.InputTokens != 4 {
		t.Fatalf("report %+v", rep)
	}
}

func TestFinishDropsTheEventsOfAFrameThatIsTooLarge(t *testing.T) {
	t.Parallel()
	u := newTestRun(t, 1<<20)
	f, err := os.Create(filepath.Join(u.dir, usageName))
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(f)
	for i := range usage.MaxEvents {
		cost := int64(1)
		if err := enc.Encode(usage.Event{
			RequestID: fmt.Sprintf("req_%d_%s", i, strings.Repeat("x", 150)), Model: "claude-fake-1", InputTokens: 2,
			CostMicros: &cost, QuerySource: strings.Repeat("q", 100), OccurredAt: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	_ = f.Close()
	result := `{"outcome":"done"}`
	u.finish(wire.Finished{Result: &result})
	_, fin, _, _ := u.snapshot()
	if fin == nil || fin.Usage == nil || len(fin.Usage.Events) != 0 || fin.Usage.Requests != usage.MaxEvents || fin.Usage.InputTokens != 2*usage.MaxEvents {
		t.Fatalf("frame %+v", fin)
	}
	if fin.Result == nil || fin.Error != nil {
		t.Fatalf("the result must stay: %+v", fin)
	}
	if _, err := wire.Marshal(fin); err != nil {
		t.Fatalf("the frame does not encode: %v", err)
	}
}

func TestFinishKeepsTheEventsOfASmallFrame(t *testing.T) {
	t.Parallel()
	u := newTestRun(t, 1<<20)
	line, _ := json.Marshal(usage.Event{RequestID: "a", Model: "m", OccurredAt: time.Now()})
	if err := os.WriteFile(filepath.Join(u.dir, usageName), append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	u.finish(wire.Finished{})
	data, err := os.ReadFile(filepath.Join(u.dir, finishedName))
	if err != nil {
		t.Fatal(err)
	}
	var back wire.Finished
	if err := json.Unmarshal(data, &back); err != nil || back.Usage == nil || len(back.Usage.Events) != 1 {
		t.Fatalf("kept frame %s (%v)", data, err)
	}
}

func TestTokenCrossingCountsUniqueSumOnlyRequests(t *testing.T) {
	t.Parallel()
	l, err := openUsageLog(t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.close)
	l.events = usage.MaxEvents
	l.warning, l.stop = 6, 10
	count := 0
	l.notify = func(n int64, stop bool) {
		l.mu.Lock()
		defer l.mu.Unlock()
		count++
		if n != 10 || !stop {
			t.Errorf("warning %d stop %v", n, stop)
		}
	}
	a := usage.Event{RequestID: "first", OutputTokens: 1}
	l.add([]usage.Event{a, a})
	if count != 0 {
		t.Fatal("duplicate triggered a stop")
	}
	l.add([]usage.Event{{RequestID: "second", OutputTokens: 1}})
	l.add([]usage.Event{{RequestID: "third", OutputTokens: 1}})
	if count != 1 {
		t.Errorf("got %d signals", count)
	}
}

func TestOpenCodeOutputPreservesSettings(t *testing.T) {
	t.Parallel()
	env, err := openCodeOutput([]string{`OPENCODE_CONFIG_CONTENT={"theme":"dark","tool_output":{"max_lines":30}}`}, 4000)
	if err != nil || lookupEnv(env)("OPENCODE_CONFIG_CONTENT") != `{"theme":"dark","tool_output":{"max_bytes":4000,"max_lines":30}}` {
		t.Fatalf("%v %v", env, err)
	}
}

func TestTokenStopCountsPreviousStartInSameRun(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	open := func() *usageLog {
		l, err := openUsageLog(dir, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	first := open()
	a := usage.Event{RequestID: "a", OutputTokens: 1}
	first.add([]usage.Event{a})
	first.close()

	next := open()
	t.Cleanup(next.close)
	var stopped bool
	next.watchTokens(dir, 0, 10, func(_ int64, stop bool) { stopped = stop })
	next.add([]usage.Event{a})
	if stopped {
		t.Fatal("counted the replay of the first start")
	}
	next.add([]usage.Event{{RequestID: "b", OutputTokens: 1}})
	if report, _ := readUsage(dir); !stopped || report == nil || report.WeightedTokens() != 10 {
		t.Fatalf("stop %v, report %+v", stopped, report)
	}
}
