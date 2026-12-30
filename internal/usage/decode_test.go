// SPDX-License-Identifier: Elastic-2.0

package usage_test

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logsdata "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/ostendorf-cloud/windkraft/internal/usage"
)

// The fixture is an export of Claude Code 2.1.345 in print mode, with every
// personal value replaced.
const fixture = "testdata/claude-code-logs.json"

func readFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatalf("read the fixture: %v", err)
	}
	return data
}

func ptr(n int64) *int64 { return &n }

func TestDecodeJSONKeepsOnlyTheApiRequest(t *testing.T) {
	t.Parallel()

	got, err := usage.Decode("application/json", readFixture(t))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	want := usage.Result{Events: []usage.Event{{
		RequestID:           "req_011CiBKDnAMo3TrZMpiZpygB",
		Model:               "claude-haiku-5-5",
		InputTokens:         2,
		OutputTokens:        4,
		CacheReadTokens:     3546,
		CacheCreationTokens: 4168,
		CostMicros:          ptr(871),
		DurationMS:          ptr(745),
		QuerySource:         "sdk",
		Speed:               "normal",
		OccurredAt:          time.Date(2026, 12, 19, 15, 23, 41, 594_000_000, time.UTC),
	}}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("result mismatch (-want +got):\n%s", diff)
	}
	u := got.Events[0]
	// The share of the input that came from the cache, as the reports compute it.
	if got := float64(u.CacheReadTokens) / float64(u.InputTokens+u.CacheReadTokens+u.CacheCreationTokens); got != 3546.0/7716 {
		t.Errorf("cache share = %v, want %v", got, 3546.0/7716)
	}
}

func TestDecodeNeverReturnsPersonalFields(t *testing.T) {
	t.Parallel()

	got, err := usage.Decode("application/json", readFixture(t))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	out, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	for _, leak := range []string{"person@example.invalid", "00000000-0000", "user_0000", "organization", "REDACTED", "terminal", "session"} {
		if strings.Contains(string(out), leak) {
			t.Errorf("the result holds %q: %s", leak, out)
		}
	}
}

func TestDecodeProtobufEqualsJSON(t *testing.T) {
	t.Parallel()

	var req logsdata.LogsData
	if err := protojson.Unmarshal(readFixture(t), &req); err != nil {
		t.Fatalf("parse the fixture: %v", err)
	}
	body, err := proto.Marshal(&req)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	fromJSON, err := usage.Decode("application/json", readFixture(t))
	if err != nil {
		t.Fatalf("Decode json: %v", err)
	}
	fromProto, err := usage.Decode("application/x-protobuf", body)
	if err != nil {
		t.Fatalf("Decode protobuf: %v", err)
	}
	if diff := cmp.Diff(fromJSON, fromProto); diff != "" {
		t.Errorf("protobuf differs from json (-json +protobuf):\n%s", diff)
	}
}

func TestDecodeContentType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, contentType string
		wantType          bool
	}{
		{"json with charset", "application/json; charset=utf-8", false},
		{"missing", "", true},
		{"text", "text/plain", true},
		{"garbage", "application/", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := usage.Decode(tt.contentType, []byte(`{}`))
			if got := errors.Is(err, usage.ErrContentType); got != tt.wantType {
				t.Errorf("Decode(%q) error = %v, content type error wanted: %v", tt.contentType, err, tt.wantType)
			}
		})
	}
}

func TestDecodeRejectsABrokenBodyWithoutQuotingIt(t *testing.T) {
	t.Parallel()

	_, err := usage.Decode("application/json", []byte(`{"resourceLogs": "secret-prompt-text"`))
	if err == nil {
		t.Fatal("Decode accepted a broken body")
	}
	if strings.Contains(err.Error(), "secret-prompt-text") {
		t.Errorf("the error quotes the body: %v", err)
	}
	if _, err := usage.Decode("application/x-protobuf", []byte{0xff, 0xff, 0xff}); err == nil {
		t.Error("Decode accepted broken protobuf")
	}
}

func str(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

func num(k string, v int64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: v}}}
}

func dbl(k string, v float64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: v}}}
}

func record(name string, nanos uint64, attrs ...*commonpb.KeyValue) *logsdata.LogRecord {
	return &logsdata.LogRecord{
		TimeUnixNano: nanos,
		Body:         &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: name}},
		Attributes:   attrs,
	}
}

func export(t *testing.T, recs ...*logsdata.LogRecord) []byte {
	t.Helper()
	body, err := proto.Marshal(&logsdata.LogsData{ResourceLogs: []*logsdata.ResourceLogs{{
		ScopeLogs: []*logsdata.ScopeLogs{{LogRecords: recs}},
	}}})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return body
}

func TestDecodeFieldRules(t *testing.T) {
	t.Parallel()

	const at = 1_797_693_821_594_000_000
	base := func(extra ...*commonpb.KeyValue) []*commonpb.KeyValue {
		return append([]*commonpb.KeyValue{str("request_id", "req_1"), str("model", "m")}, extra...)
	}

	tests := []struct {
		name        string
		attrs       []*commonpb.KeyValue
		nanos       uint64
		wantCost    *int64
		wantSkipped int
		wantInput   int64
	}{
		{"cost in micros wins", base(num("cost_usd_micros", 12), dbl("cost_usd", 0.5)), at, ptr(12), 0, 0},
		{"cost falls back to dollars", base(dbl("cost_usd", 0.00087126)), at, ptr(871), 0, 0},
		{"no cost stays unknown", base(), at, nil, 0, 0},
		{"negative cost stays unknown", base(num("cost_usd_micros", -5)), at, nil, 0, 0},
		{"token as string", base(str("input_tokens", "7")), at, nil, 0, 7},
		{"token as whole double", base(dbl("input_tokens", 7)), at, nil, 0, 7},
		{"token not a number", base(str("input_tokens", "many")), at, nil, 1, 0},
		{"negative token", base(num("input_tokens", -1)), at, nil, 1, 0},
		{"no request id", []*commonpb.KeyValue{str("model", "m")}, at, nil, 1, 0},
		{"no model", []*commonpb.KeyValue{str("request_id", "r")}, at, nil, 1, 0},
		{"no time", base(), 0, nil, 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := usage.Decode("application/x-protobuf", export(t, record("claude_code.api_request", tt.nanos, tt.attrs...)))
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if got.Skipped != tt.wantSkipped {
				t.Fatalf("Skipped = %d, want %d", got.Skipped, tt.wantSkipped)
			}
			if tt.wantSkipped > 0 {
				return
			}
			if len(got.Events) != 1 {
				t.Fatalf("got %d events, want 1", len(got.Events))
			}
			if diff := cmp.Diff(tt.wantCost, got.Events[0].CostMicros); diff != "" {
				t.Errorf("cost mismatch (-want +got):\n%s", diff)
			}
			if got.Events[0].InputTokens != tt.wantInput {
				t.Errorf("InputTokens = %d, want %d", got.Events[0].InputTokens, tt.wantInput)
			}
		})
	}
}

func TestDecodeIgnoresOtherEventsAndEmptyExports(t *testing.T) {
	t.Parallel()

	for name, body := range map[string][]byte{
		"empty":       []byte(`{}`),
		"other event": export(t, record("claude_code.user_prompt", 1, str("prompt", "do not keep"))),
		"Codex completion": export(t, record("codex.sse_event", 1,
			str("event.kind", "response.completed"), str("conversation.id", "id-1"),
			str("input_token_count", "11716"), str("cached_token_count", "9344"),
			str("output_token_count", "44"))),
	} {
		ct := "application/json"
		if name != "empty" {
			ct = "application/x-protobuf"
		}
		got, err := usage.Decode(ct, body)
		if err != nil {
			t.Fatalf("%s: Decode: %v", name, err)
		}
		if len(got.Events) != 0 || got.Skipped != 0 {
			t.Errorf("%s: got %+v, want nothing", name, got)
		}
	}
}

func TestDecodeLimitsTheNumberOfRequests(t *testing.T) {
	t.Parallel()

	recs := make([]*logsdata.LogRecord, usage.MaxEvents+1)
	for i := range recs {
		recs[i] = record("claude_code.api_request", 1, str("request_id", "r"), str("model", "m"))
	}
	if _, err := usage.Decode("application/x-protobuf", export(t, recs...)); err == nil {
		t.Error("Decode accepted more requests than the limit")
	}
}

// Only the requests and the names of the skills come out of an export with the
// details of tools: every other attribute holds the marker.
func TestDecodeKeepsTheAllowList(t *testing.T) {
	t.Parallel()
	const marker = "LEAK-MARKER"
	str := func(k, v string) *commonpb.KeyValue {
		return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
	}
	other := []string{
		"command", "full_command", "tool_input", "tool_parameters", "tool_name", "prompt", "user.email",
		"plugin.name", "skill.source", "invocation_trigger", "error",
	}
	record := func(event string, allowed ...*commonpb.KeyValue) *logsdata.LogRecord {
		attrs := allowed
		for _, k := range other {
			attrs = append(attrs, str(k, marker))
		}
		return &logsdata.LogRecord{
			TimeUnixNano: 1, Attributes: attrs,
			Body: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: event}},
		}
	}
	body, err := proto.Marshal(&logsdata.LogsData{ResourceLogs: []*logsdata.ResourceLogs{{ScopeLogs: []*logsdata.ScopeLogs{{LogRecords: []*logsdata.LogRecord{
		record("claude_code.user_prompt", str("skill.name", marker)),
		record("claude_code.tool_result", str("skill.name", marker)),
		record("claude_code.tool_decision", str("skill.name", marker)),
		record("claude_code.api_request", str("request_id", "req_1"), str("model", "m"), str("skill.name", marker)),
		record("claude_code.skill_activated", str("skill.name", "skills:go")),
		record("claude_code.skill_activated"),
	}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := usage.Decode("application/x-protobuf", body)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"skills:go"}, got.Skills); diff != "" {
		t.Errorf("skills (-want +got):\n%s", diff)
	}
	if len(got.Events) != 1 || got.Events[0].RequestID != "req_1" {
		t.Errorf("events %+v", got.Events)
	}
	out, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), marker) {
		t.Errorf("the result holds the marker: %s", out)
	}
}

func TestDecodeKeepsTokensWithInvalidText(t *testing.T) {
	t.Parallel()
	body := export(t, record("claude_code.api_request", 1, str("request_id", "r\x00"), str("model", "m\x00"), str("speed", "s\x00"), str("query_source", "q\x00"), num("input_tokens", 27)))
	got, err := usage.Decode("application/x-protobuf", body)
	if err != nil || len(got.Events) != 1 {
		t.Fatalf("decode: %+v, %v", got, err)
	}
	e := got.Events[0]
	if e.InputTokens != 27 || e.RequestID == "" || strings.ContainsRune(e.RequestID, 0) || e.Model != "" || e.Speed != "" || e.QuerySource != "" {
		t.Fatalf("event: %+v", e)
	}
}
