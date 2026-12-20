// SPDX-License-Identifier: Elastic-2.0

package wire_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
)

func TestOutputRoundTrip(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	tests := []struct {
		name   string
		offset int64
		data   []byte
	}{
		{"empty", 0, nil},
		{"small", 5, []byte("hello")},
		{"large offset", 1 << 40, []byte("x")},
		{"full frame", 99, bytes.Repeat([]byte{0xff}, wire.MaxOutputPayload)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			frame, err := wire.EncodeOutput(id, tt.offset, tt.data)
			if err != nil {
				t.Fatal(err)
			}
			if len(frame) != wire.OutputHeaderSize+len(tt.data) {
				t.Fatalf("frame length %d", len(frame))
			}
			gotID, gotOffset, gotData, err := wire.DecodeOutput(frame)
			if err != nil {
				t.Fatal(err)
			}
			if gotID != id || gotOffset != tt.offset || !bytes.Equal(gotData, tt.data) {
				t.Fatalf("round trip mismatch: %v %d", gotID, gotOffset)
			}
		})
	}
}

func TestOutputHeaderLayout(t *testing.T) {
	t.Parallel()
	id := uuid.MustParse("01934f2a-0000-7000-8000-000000000001")
	frame, err := wire.EncodeOutput(id, 0x0102030405060708, []byte("a"))
	if err != nil {
		t.Fatal(err)
	}
	want := append(append([]byte{}, id[:]...), 1, 2, 3, 4, 5, 6, 7, 8, 'a')
	if !bytes.Equal(frame, want) {
		t.Fatalf("got %x, want %x", frame, want)
	}
}

func TestOutputErrors(t *testing.T) {
	t.Parallel()
	if _, err := wire.EncodeOutput(uuid.New(), 0, make([]byte, wire.MaxOutputPayload+1)); err == nil {
		t.Error("oversized payload accepted")
	}
	if _, err := wire.EncodeOutput(uuid.New(), -1, nil); err == nil {
		t.Error("negative offset accepted")
	}
	if _, _, _, err := wire.DecodeOutput(make([]byte, 23)); err == nil {
		t.Error("short frame accepted")
	}
	if _, _, _, err := wire.DecodeOutput(make([]byte, wire.OutputHeaderSize+wire.MaxOutputPayload+1)); err == nil {
		t.Error("oversized frame accepted")
	}
	huge := make([]byte, wire.OutputHeaderSize)
	for i := 16; i < 24; i++ {
		huge[i] = 0xff
	}
	if _, _, _, err := wire.DecodeOutput(huge); err == nil {
		t.Error("offset out of range accepted")
	}
}

func TestParse(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	tests := []struct {
		name    string
		json    string
		want    string
		wantErr error
	}{
		{"welcome", `{"type":"welcome","heartbeat_seconds":15,"runs":[{"run_id":"` + id.String() + `","received_offset":10}]}`, "*wire.Welcome", nil},
		{"stop", `{"type":"stop","run_id":"` + id.String() + `"}`, "*wire.Stop", nil},
		{"ack", `{"type":"finished_ack","run_id":"` + id.String() + `"}`, "*wire.FinishedAck", nil},
		{"input", `{"type":"input","run_id":"` + id.String() + `","data":"YQ=="}`, "*wire.Input", nil},
		{"input with bad base64", `{"type":"input","run_id":"` + id.String() + `","data":"***"}`, "", errAny},
		{"cancel", `{"type":"check_cancel","check_id":"` + id.String() + `"}`, "*wire.CheckCancel", nil},
		{"unknown fields tolerated", `{"type":"stop","run_id":"` + id.String() + `","extra":1}`, "*wire.Stop", nil},
		{"unknown type", `{"type":"nope"}`, "", wire.ErrUnknownType},
		{"not json", `x`, "", errAny},
		{"bad id", `{"type":"stop","run_id":"zzz"}`, "", errAny},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := wire.Parse([]byte(tt.json))
			if tt.wantErr != nil {
				if err == nil || (!errors.Is(tt.wantErr, errAny) && !errors.Is(err, tt.wantErr)) {
					t.Fatalf("error %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if typeName(got) != tt.want {
				t.Fatalf("type %s, want %s", typeName(got), tt.want)
			}
		})
	}
}

var errAny = errors.New("any error")

func typeName(v any) string {
	switch v.(type) {
	case *wire.Welcome:
		return "*wire.Welcome"
	case *wire.Stop:
		return "*wire.Stop"
	case *wire.Input:
		return "*wire.Input"
	case *wire.FinishedAck:
		return "*wire.FinishedAck"
	case *wire.CheckCancel:
		return "*wire.CheckCancel"
	default:
		return "other"
	}
}

func TestMarshalFinishedKeepsNulls(t *testing.T) {
	t.Parallel()
	b, err := wire.Marshal(wire.Finished{Type: wire.TypeFinished, RunID: uuid.New(), OutputSize: 3})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"exit_code":null`) {
		t.Fatalf("exit_code must be null: %s", b)
	}
}

func TestMarshalLimit(t *testing.T) {
	t.Parallel()
	big := strings.Repeat("a", wire.MaxTextFrame)
	if _, err := wire.Marshal(wire.CheckFinished{Type: wire.TypeCheckFinished, Detail: big}); err == nil {
		t.Fatal("frame above the limit accepted")
	}
}

func validStart() wire.Start {
	return wire.Start{
		Type: wire.TypeStart, RunID: uuid.New(), SessionID: uuid.New(), TaskID: uuid.New(),
		TaskNumber: 7, StepKey: "implement", RepositoryURL: "git@github.com:example/shop-api.git",
		DefaultBranch: "main", AgentType: "claude", Model: "sonnet", Arguments: []string{"--effort", "high"},
		Brief: "do it", TimeoutSecs: 600, Cols: 200, Rows: 50,
	}
}

func manyReadonly(n int) []wire.ReadonlyRepository {
	out := make([]wire.ReadonlyRepository, n)
	for i := range out {
		out[i] = wire.ReadonlyRepository{RepositoryURL: "https://github.com/example/repo" + strings.Repeat("x", i%5), DefaultBranch: "main"}
	}
	return out
}

func TestStartValidate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		mutate func(*wire.Start)
		ok     bool
	}{
		{"valid", func(*wire.Start) {}, true},
		{"https url", func(s *wire.Start) { s.RepositoryURL = "https://github.com/example/shop-api" }, true},
		{"slash in step key", func(s *wire.Start) { s.StepKey = "../x" }, false},
		{"upper step key", func(s *wire.Start) { s.StepKey = "Review" }, false},
		{"zero task number", func(s *wire.Start) { s.TaskNumber = 0 }, false},
		{"negative task number", func(s *wire.Start) { s.TaskNumber = -3 }, false},
		{"other host", func(s *wire.Start) { s.RepositoryURL = "https://evil.example/a/b" }, false},
		{"file url", func(s *wire.Start) { s.RepositoryURL = "file:///etc/passwd" }, false},
		{"dots repo", func(s *wire.Start) { s.RepositoryURL = "https://github.com/example/.." }, false},
		{"option branch", func(s *wire.Start) { s.DefaultBranch = "--upload-pack=x" }, false},
		{"traversal branch", func(s *wire.Start) { s.DefaultBranch = "a/../b" }, false},
		{"branch with space", func(s *wire.Start) { s.DefaultBranch = "a b" }, false},
		{"option model", func(s *wire.Start) { s.Model = "--dangerously" }, false},
		{"too many args", func(s *wire.Start) { s.Arguments = make([]string, 21) }, false},
		{"nul arg", func(s *wire.Start) { s.Arguments = []string{"a\x00b"} }, false},
		{"no timeout", func(s *wire.Start) { s.TimeoutSecs = 0 }, false},
		{"huge terminal", func(s *wire.Start) { s.Cols = 100000 }, false},
		{"unknown agent", func(s *wire.Start) { s.AgentType = "other" }, false},
		{"nil ids", func(s *wire.Start) { s.RunID = uuid.Nil }, false},
		{"readonly repositories", func(s *wire.Start) {
			s.ReadonlyRepositories = []wire.ReadonlyRepository{{RepositoryURL: "git@github.com:example/billing.git", DefaultBranch: "main"}}
		}, true},
		{"readonly repository the policy does not allow", func(s *wire.Start) {
			s.ReadonlyRepositories = []wire.ReadonlyRepository{{RepositoryURL: "https://github.com/other/secret", DefaultBranch: "main"}}
		}, true},
		{"readonly repository with a bad url", func(s *wire.Start) {
			s.ReadonlyRepositories = []wire.ReadonlyRepository{{RepositoryURL: "file:///etc", DefaultBranch: "main"}}
		}, false},
		{"readonly repository with a bad branch", func(s *wire.Start) {
			s.ReadonlyRepositories = []wire.ReadonlyRepository{{RepositoryURL: "https://github.com/example/billing", DefaultBranch: "--x"}}
		}, false},
		{"100 readonly repositories", func(s *wire.Start) {
			s.ReadonlyRepositories = manyReadonly(100)
		}, true},
		{"101 readonly repositories", func(s *wire.Start) {
			s.ReadonlyRepositories = manyReadonly(101)
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := validStart()
			tt.mutate(&s)
			err := s.Validate(wire.Policy{})
			if (err == nil) != tt.ok {
				t.Fatalf("Validate() = %v, want ok=%v", err, tt.ok)
			}
		})
	}
}

func TestParseRepository(t *testing.T) {
	t.Parallel()
	got, err := wire.ParseRepository("git@github.com:Example/Shop-API.git")
	if err != nil {
		t.Fatal(err)
	}
	if got.Slug() != "Example/Shop-API" || got.Key() != "example__shop-api" {
		t.Fatalf("got %+v", got)
	}
}

func TestValidBranch(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"main", "release/1.2", "windkraft/12", "feature_x-y"} {
		if !wire.ValidBranch(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", "-x", "a..b", "a//b", "a/", "a.lock", "a/.b", "a b", "a\nb", "a~b", "a:b"} {
		if wire.ValidBranch(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestCleanupValidate(t *testing.T) {
	t.Parallel()
	if err := (&wire.Cleanup{TaskID: uuid.New(), TaskNumber: 1}).Validate(); err != nil {
		t.Error(err)
	}
	if err := (&wire.Cleanup{TaskID: uuid.New(), TaskNumber: 0}).Validate(); err == nil {
		t.Error("zero number accepted")
	}
}

func TestMarshalDoesNotEscapeHTML(t *testing.T) {
	t.Parallel()
	text := "a <b> & c"
	b, err := wire.Marshal(wire.Finished{Type: wire.TypeFinished, RunID: uuid.New(), Result: &text})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"a <b> & c"`) || strings.HasSuffix(string(b), "\n") {
		t.Fatalf("got %s", b)
	}
}

func TestStartValidateAcceptsAReadonlyRepositoryOutsideThePolicy(t *testing.T) {
	t.Parallel()
	s := validStart()
	s.ReadonlyRepositories = []wire.ReadonlyRepository{{RepositoryURL: "https://github.com/other/secret", DefaultBranch: "main"}}
	policy := wire.Policy{Repositories: []string{"example"}}
	if err := s.Validate(policy); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
	if repo, _ := wire.ParseRepository(s.ReadonlyRepositories[0].RepositoryURL); policy.RepositoryAllowed(repo) {
		t.Fatal("the test needs a repository the policy does not allow")
	}
	s.RepositoryURL = "https://github.com/other/secret"
	if err := s.Validate(policy); err == nil {
		t.Fatal("the own repository must still be checked against the policy")
	}
}

func TestFinishedUsageRoundTripAndOldFrames(t *testing.T) {
	t.Parallel()
	cost := int64(42)
	in := wire.Finished{Type: wire.TypeFinished, RunID: uuid.New(), Usage: &wire.Usage{
		Requests: 1, CostedRequests: 1, InputTokens: 5, CostMicros: 42, Models: []string{"m"},
		Events: []usage.Event{{RequestID: "r", Model: "m", InputTokens: 5, CostMicros: &cost, OccurredAt: time.Unix(1797693821, 0).UTC()}},
	}}
	data, err := wire.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out wire.Finished
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(in, out); diff != "" {
		t.Errorf("round trip (-in +out):\n%s", diff)
	}

	// A frame of an older runner has no usage and decodes as before.
	old := `{"type":"finished","run_id":"` + uuid.NewString() + `","exit_code":0,"output_size":3,"timed_out":false,"stopped":false,"usage_limit":false,"result":null,"error":null}`
	var oldOut wire.Finished
	if err := json.Unmarshal([]byte(old), &oldOut); err != nil || oldOut.Usage != nil {
		t.Fatalf("old frame: %+v %v", oldOut, err)
	}
	// A frame without usage does not name the field.
	data, err = wire.Marshal(oldOut)
	if err != nil || strings.Contains(string(data), `"usage":`) {
		t.Fatalf("the frame names usage: %s (%v)", data, err)
	}
}

func TestStartCarriesTheReadToken(t *testing.T) {
	t.Parallel()
	start := wire.Start{Type: wire.TypeStart, RunID: uuid.New(), TaskID: uuid.New(), ReadToken: "wkt_example"}
	b, err := wire.Marshal(start)
	if err != nil {
		t.Fatal(err)
	}
	got, err := wire.Parse(b)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	parsed, ok := got.(*wire.Start)
	if !ok || parsed.ReadToken != "wkt_example" || parsed.RunID != start.RunID {
		t.Fatalf("parsed = %#v", got)
	}

	// Without a token the key is not on the wire.
	start.ReadToken = ""
	b, err = wire.Marshal(start)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "read_token") {
		t.Errorf("a start without a token holds the key: %s", b)
	}
}

func TestInputRoundTripAndLimits(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	raw, err := wire.Marshal(wire.Input{Type: wire.TypeInput, RunID: id, Data: []byte("\x1b[B\r")})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"data":"G1tCDQ=="`) {
		t.Fatalf("data must be base64: %s", raw)
	}
	got, err := wire.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	in, ok := got.(*wire.Input)
	if !ok || in.RunID != id || string(in.Data) != "\x1b[B\r" {
		t.Fatalf("got %+v", got)
	}
	if err := in.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"empty": nil, "too large": make([]byte, wire.MaxInput+1)} {
		if err := (&wire.Input{RunID: id, Data: data}).Validate(); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if err := (&wire.Input{Data: []byte("a")}).Validate(); err == nil {
		t.Error("a frame without run_id must be refused")
	}
	if err := (&wire.Input{RunID: id, Data: make([]byte, wire.MaxInput)}).Validate(); err != nil {
		t.Errorf("256 bytes are allowed: %v", err)
	}
}

func TestWaitingAndResumedEncode(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	raw, err := wire.Marshal(wire.Waiting{Type: wire.TypeWaiting, RunID: id, Reason: "r", Screen: "a <b>"})
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back["type"] != "waiting" || back["run_id"] != id.String() || back["reason"] != "r" || back["screen"] != "a <b>" {
		t.Fatalf("got %s", raw)
	}
	raw, err = wire.Marshal(wire.Resumed{Type: wire.TypeResumed, RunID: id})
	if err != nil || !strings.Contains(string(raw), `"type":"resumed"`) {
		t.Fatalf("got %s, %v", raw, err)
	}
	// The runner never receives these frames.
	if _, err := wire.Parse(raw); !errors.Is(err, wire.ErrUnknownType) {
		t.Fatalf("got %v", err)
	}
}
