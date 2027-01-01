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
	frame := func(n int) wire.CheckFinished {
		return wire.CheckFinished{Type: wire.TypeCheckFinished, Detail: strings.Repeat("a", n)}
	}
	empty, err := wire.Marshal(frame(1))
	if err != nil {
		t.Fatal(err)
	}
	fill := wire.MaxTextFrame - len(empty) + 1
	if b, err := wire.Marshal(frame(fill)); err != nil || len(b) != wire.MaxTextFrame {
		t.Fatalf("frame of exactly the limit: %d bytes, %v", len(b), err)
	}
	_, err = wire.Marshal(frame(fill + 1))
	var tooLarge *wire.FrameTooLargeError
	if !errors.As(err, &tooLarge) || tooLarge.Size != wire.MaxTextFrame+1 || tooLarge.Limit != wire.MaxTextFrame {
		t.Fatalf("frame above the limit: %v", err)
	}
}

func validStart() wire.Start {
	return wire.Start{
		Type: wire.TypeStart, RunID: uuid.New(), SessionID: uuid.New(), TaskID: uuid.New(),
		TaskNumber: 7, Branch: "feat/some-change", StepKey: "implement", RepositoryURL: "git@github.com:example/shop-api.git",
		DefaultBranch: "main", AgentType: "claude", Model: "sonnet",
		Brief: "do it", TimeoutSecs: 600, Cols: 200, Rows: 50, Lease: 1, Push: true,
	}
}

func validTurnStart() wire.Start {
	return wire.Start{
		Type: wire.TypeStart, RunID: uuid.New(), SessionID: uuid.New(), InitiativeID: uuid.New(),
		StepKey: "converse", AgentType: "claude", Model: "sonnet", Brief: "talk", TimeoutSecs: 600, Cols: 200, Rows: 50,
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
		{"small cap", func(s *wire.Start) { s.CommandOutputChars = 3999 }, false},
		{"warning at stop", func(s *wire.Start) { s.RunWarningTokens = 5; s.RunStopTokens = 5 }, false},
		{"disabled stop", func(s *wire.Start) { s.RunWarningTokens = 5 }, true},
		{"negative allowance", func(s *wire.Start) { s.TaskLimitTokens = -1 }, false},
		{"https url", func(s *wire.Start) { s.RepositoryURL = "https://github.com/example/shop-api" }, true},
		{"slash in step key", func(s *wire.Start) { s.StepKey = "../x" }, false},
		{"upper step key", func(s *wire.Start) { s.StepKey = "Review" }, false},
		{"zero task number", func(s *wire.Start) { s.TaskNumber = 0 }, false},
		{"negative task number", func(s *wire.Start) { s.TaskNumber = -3 }, false},
		{"legacy branch", func(s *wire.Start) { s.Branch = "windkraft/7" }, true},
		{"no branch", func(s *wire.Start) { s.Branch = "" }, false},
		{"unknown type of branch", func(s *wire.Start) { s.Branch = "feature/x" }, false},
		{"the default branch as branch", func(s *wire.Start) { s.Branch = "main" }, false},
		{"option as branch", func(s *wire.Start) { s.Branch = "-x" }, false},
		{"other host", func(s *wire.Start) { s.RepositoryURL = "https://evil.example/a/b" }, false},
		{"file url", func(s *wire.Start) { s.RepositoryURL = "file:///etc/passwd" }, false},
		{"dots repo", func(s *wire.Start) { s.RepositoryURL = "https://github.com/example/.." }, false},
		{"option branch", func(s *wire.Start) { s.DefaultBranch = "--upload-pack=x" }, false},
		{"traversal branch", func(s *wire.Start) { s.DefaultBranch = "a/../b" }, false},
		{"branch with space", func(s *wire.Start) { s.DefaultBranch = "a b" }, false},
		{"option model", func(s *wire.Start) { s.Model = "--dangerously" }, false},
		{"thinking low", func(s *wire.Start) { s.Thinking = "low" }, true},
		{"thinking high", func(s *wire.Start) { s.Thinking = "high" }, true},
		{"no thinking is the default of the program", func(s *wire.Start) { s.Thinking = "" }, true},
		{"thinking max", func(s *wire.Start) { s.Thinking = "max" }, false},
		{"thinking as an option", func(s *wire.Start) { s.Thinking = "--effort" }, false},
		{"empty model is the default of the program", func(s *wire.Start) { s.Model = "" }, true},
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

func TestValidTaskBranch(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		ok   bool
	}{
		{"windkraft/52", true},
		{"windkraft/1", true},
		{"feat/usage-through-opentelemetry", true},
		{"fix/docs-favicon-base-path", true},
		{"chore/static-server-0-2-0", true},
		{"revert/a", true},
		{"style/a1", true},
		{"feat/" + strings.Repeat("a", 55), true},  // 60 characters
		{"feat/" + strings.Repeat("a", 56), false}, // 61 characters
		{"windkraft/x", false},
		{"windkraft/", false},
		{"windkraft/12/3", false},
		{"feature/x", false},
		{"main", false},
		{"feat", false},
		{"feat/", false},
		{"Feat/x", false},
		{"feat/Upper", false},
		{"feat/a--b", false},
		{"feat/-a", false},
		{"feat/a-", false},
		{"feat/a/b", false},
		{"feat/a_b", false},
		{"feat/a.b", false},
		{"feat/a..b", false},
		{"-feat/a", false},
		{"--upload-pack=x", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := wire.ValidTaskBranch(tt.name); got != tt.ok {
			t.Errorf("ValidTaskBranch(%q) = %v, want %v", tt.name, got, tt.ok)
		}
	}
	// Only the form of a person and an agent has no windkraft/ form.
	if wire.NamedTaskBranch("windkraft/12") || !wire.NamedTaskBranch("feat/x") {
		t.Error("NamedTaskBranch")
	}
}

func TestCleanupValidate(t *testing.T) {
	t.Parallel()
	if err := (&wire.Cleanup{TaskID: uuid.New(), TaskNumber: 1, Branch: "windkraft/1"}).Validate(); err != nil {
		t.Error(err)
	}
	if err := (&wire.Cleanup{TaskID: uuid.New(), TaskNumber: 1, Branch: "feat/x"}).Validate(); err != nil {
		t.Error(err)
	}
	if err := (&wire.Cleanup{TaskID: uuid.New(), TaskNumber: 0, Branch: "windkraft/1"}).Validate(); err == nil {
		t.Error("zero number accepted")
	}
	if err := (&wire.Cleanup{TaskID: uuid.New(), TaskNumber: 1}).Validate(); err == nil {
		t.Error("no branch accepted")
	}
	if err := (&wire.Cleanup{TaskID: uuid.New(), TaskNumber: 1, Branch: "--x"}).Validate(); err == nil {
		t.Error("an option as branch accepted")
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

func TestFinishedBranchMovedRoundTrip(t *testing.T) {
	t.Parallel()
	for _, moved := range []bool{true, false} {
		in := wire.Finished{Type: wire.TypeFinished, RunID: uuid.New(), BranchMoved: &moved}
		data, err := wire.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		var out wire.Finished
		if err := json.Unmarshal(data, &out); err != nil || out.BranchMoved == nil || *out.BranchMoved != moved {
			t.Fatalf("round trip of %v: %+v, %v", moved, out.BranchMoved, err)
		}
	}
	data, err := wire.Marshal(wire.Finished{Type: wire.TypeFinished, RunID: uuid.New()})
	if err != nil || strings.Contains(string(data), "branch_moved") {
		t.Fatalf("a frame without the news names the field: %s (%v)", data, err)
	}
}

func TestFinishedMovedTipPushedRoundTrip(t *testing.T) {
	t.Parallel()
	for _, pushed := range []bool{true, false} {
		in := wire.Finished{Type: wire.TypeFinished, RunID: uuid.New(), MovedTipPushed: &pushed}
		data, err := wire.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		var out wire.Finished
		if err := json.Unmarshal(data, &out); err != nil || out.MovedTipPushed == nil || *out.MovedTipPushed != pushed {
			t.Fatalf("round trip of %v: %+v, %v", pushed, out.MovedTipPushed, err)
		}
	}
	data, err := wire.Marshal(wire.Finished{Type: wire.TypeFinished, RunID: uuid.New()})
	if err != nil || strings.Contains(string(data), "moved_tip_pushed") {
		t.Fatalf("a frame without the news names the field: %s (%v)", data, err)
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

func TestHeartbeatMetrics(t *testing.T) {
	t.Parallel()
	t.Run("without metrics", func(t *testing.T) {
		t.Parallel()
		var hb wire.Heartbeat
		if err := json.Unmarshal([]byte(`{"type":"heartbeat"}`), &hb); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if hb.Type != wire.TypeHeartbeat || hb.Metrics != nil {
			t.Errorf("frame = %#v, want a heartbeat without metrics", hb)
		}
		data, err := wire.Marshal(wire.Heartbeat{Type: wire.TypeHeartbeat})
		if err != nil || strings.Contains(string(data), "metrics") {
			t.Errorf("marshal = %s, %v; want no metrics field", data, err)
		}
	})
	t.Run("with metrics", func(t *testing.T) {
		t.Parallel()
		cpu, mem, up := 12.5, int64(3<<30), int64(90)
		data, err := wire.Marshal(wire.Heartbeat{Type: wire.TypeHeartbeat, Metrics: &wire.Metrics{CPUPercent: &cpu, MemoryUsedBytes: &mem, UptimeSeconds: &up}})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if strings.Contains(string(data), "disk_") {
			t.Errorf("a value that is not set must be absent: %s", data)
		}
		var hb wire.Heartbeat
		if err := json.Unmarshal(data, &hb); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if diff := cmp.Diff(&wire.Metrics{CPUPercent: &cpu, MemoryUsedBytes: &mem, UptimeSeconds: &up}, hb.Metrics); diff != "" {
			t.Errorf("metrics differ (-want +got):\n%s", diff)
		}
	})
}

func TestStartValidateTakesExactlyOneOfTaskAndInitiative(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		start  func() wire.Start
		mutate func(*wire.Start)
		ok     bool
	}{
		{"a task", validStart, func(*wire.Start) {}, true},
		{"an initiative", validTurnStart, func(*wire.Start) {}, true},
		{"both ids", validStart, func(s *wire.Start) { s.InitiativeID = uuid.New() }, false},
		{"neither id", validStart, func(s *wire.Start) { s.TaskID = uuid.Nil }, false},
		{"neither id of a turn", validTurnStart, func(s *wire.Start) { s.InitiativeID = uuid.Nil }, false},
		{"a turn with a task too", validTurnStart, func(s *wire.Start) { s.TaskID = uuid.New() }, false},
		{"a turn with a repository", validTurnStart, func(s *wire.Start) { s.RepositoryURL = "https://github.com/example/shop" }, false},
		{"a turn with a task number", validTurnStart, func(s *wire.Start) { s.TaskNumber = 3 }, false},
		{"a turn with a branch", validTurnStart, func(s *wire.Start) { s.Branch = "feat/x" }, false},
		{"a turn with a branch", validTurnStart, func(s *wire.Start) { s.DefaultBranch = "main" }, false},
		{"a turn without a session", validTurnStart, func(s *wire.Start) { s.SessionID = uuid.Nil }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := tt.start()
			tt.mutate(&s)
			err := s.Validate(wire.Policy{})
			if (err == nil) != tt.ok {
				t.Errorf("Validate = %v, want ok = %v", err, tt.ok)
			}
		})
	}
}

func TestStartOfAnInitiativeCarriesNoTaskFields(t *testing.T) {
	t.Parallel()
	turn, err := wire.Marshal(validTurnStart())
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(turn, &top); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"task_id", "task_number", "repository_url", "default_branch"} {
		if _, ok := top[field]; ok {
			t.Errorf("a turn carries %s: %s", field, turn)
		}
	}
	if !strings.Contains(string(turn), `"initiative_id"`) {
		t.Errorf("a turn lacks initiative_id: %s", turn)
	}
	task, err := wire.Marshal(validStart())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(task), `"initiative_id"`) || !strings.Contains(string(task), `"task_id"`) {
		t.Errorf("a task frame: %s", task)
	}
	// The frame reads back the same.
	frame, err := wire.Parse(turn)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := frame.(*wire.Start); !ok || got.InitiativeID == uuid.Nil || got.TaskID != uuid.Nil {
		t.Errorf("parsed = %#v", frame)
	}
}

// A frame of an older runner has no interrupted field.
func TestFinishedWithoutInterruptedDecodes(t *testing.T) {
	var f wire.Finished
	if err := json.Unmarshal([]byte(`{"type":"finished","run_id":"01a29d7f-d773-7d0d-a1a4-6edb1cf4963f","output_size":0}`), &f); err != nil {
		t.Fatal(err)
	}
	if f.Interrupted {
		t.Error("interrupted without the field")
	}
}

func TestStartValidateNeedsALeaseAndAValidPushRule(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		mutate func(*wire.Start)
		ok     bool
	}{
		{"a task bound before the lease existed", func(s *wire.Start) { s.Lease = 0 }, true},
		{"a negative lease", func(s *wire.Start) { s.Lease = -1 }, false},
		{"a step that does not push", func(s *wire.Start) { s.Push = false }, true},
		{"a full rule", func(s *wire.Start) {
			s.PushRule = wire.PushRule{RequireSignoff: true, RequireSignature: true, BlockedPaths: []string{"secrets/", "*.pem", "!secrets/README.md"}}
		}, true},
		{"100 patterns", func(s *wire.Start) { s.PushRule.BlockedPaths = manyPatterns(100, 10) }, true},
		{"101 patterns", func(s *wire.Start) { s.PushRule.BlockedPaths = manyPatterns(101, 10) }, false},
		{"a pattern of 200 characters", func(s *wire.Start) { s.PushRule.BlockedPaths = manyPatterns(1, 200) }, true},
		{"a pattern of 201 characters", func(s *wire.Start) { s.PushRule.BlockedPaths = manyPatterns(1, 201) }, false},
		{"an empty pattern", func(s *wire.Start) { s.PushRule.BlockedPaths = []string{"  "} }, false},
		{"a pattern with a line break", func(s *wire.Start) { s.PushRule.BlockedPaths = []string{"a\nb"} }, false},
		{"a pattern with a null byte", func(s *wire.Start) { s.PushRule.BlockedPaths = []string{"a\x00b"} }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := validStart()
			tt.mutate(&s)
			if err := s.Validate(wire.Policy{}); (err == nil) != tt.ok {
				t.Fatalf("Validate() = %v, want ok=%v", err, tt.ok)
			}
		})
	}
}

func manyPatterns(n, length int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = strings.Repeat("x", length)
	}
	return out
}

func TestPushRuleActive(t *testing.T) {
	t.Parallel()
	if (wire.PushRule{}).Active() || (wire.PushRule{BlockedPaths: []string{}}).Active() {
		t.Error("an empty rule is active")
	}
	for _, r := range []wire.PushRule{{RequireSignoff: true}, {RequireSignature: true}, {BlockedPaths: []string{"a"}}} {
		if !r.Active() {
			t.Errorf("%+v is not active", r)
		}
	}
}

func TestConfirmFrames(t *testing.T) {
	t.Parallel()
	ok := wire.Confirm{Type: wire.TypeConfirm, ConfirmID: uuid.New(), TaskID: uuid.New(), Lease: 2, Effect: wire.EffectPush, RunID: new(uuid.New()), Branch: "fix/test", Commit: strings.Repeat("a", 40)}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*wire.Confirm){
		"no run":        func(c *wire.Confirm) { c.RunID = nil },
		"no branch":     func(c *wire.Confirm) { c.Branch = "" },
		"zero":          func(c *wire.Confirm) { c.Commit = strings.Repeat("0", 64) },
		"short":         func(c *wire.Confirm) { c.Commit = "1234567" },
		"no confirm id": func(c *wire.Confirm) { c.ConfirmID = uuid.Nil },
		"no task id":    func(c *wire.Confirm) { c.TaskID = uuid.Nil },
		"negative":      func(c *wire.Confirm) { c.Lease = -1 },
		"no effect":     func(c *wire.Confirm) { c.Effect = "" },
		"other effect":  func(c *wire.Confirm) { c.Effect = "delete" },
	} {
		c := ok
		mutate(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	merge := ok
	merge.Effect = wire.EffectMerge
	if err := merge.Validate(); err != nil {
		t.Errorf("merge: %v", err)
	}

	answer := wire.Confirmed{Type: wire.TypeConfirmed, ConfirmID: ok.ConfirmID, OK: false, Reason: "the lease changed"}
	data, err := wire.Marshal(answer)
	if err != nil {
		t.Fatal(err)
	}
	got, err := wire.Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if c, isConfirmed := got.(*wire.Confirmed); !isConfirmed || *c != answer {
		t.Errorf("got %#v", got)
	}
}

func TestProtocolBindsPushToCommit(t *testing.T) {
	t.Parallel()
	if wire.Protocol != 5 {
		t.Errorf("protocol = %d", wire.Protocol)
	}
}

func TestValidBlockedPattern(t *testing.T) {
	t.Parallel()
	for pattern, want := range map[string]bool{
		"secrets/": true, "*.pem": true, "!a.pem": true, "**/generated/**": true, "[!a].key": true, "[^a].key": true,
		`\[x`: true, "# [a comment": true,
		"[a.key": false, "a[": false, "dir/[/x": false, `a\`: false, "[[:digit:]].key": false, "[]": false,
	} {
		if got := wire.ValidBlockedPattern(pattern); got != want {
			t.Errorf("ValidBlockedPattern(%q) = %v, want %v", pattern, got, want)
		}
	}
}

func TestPictureHelperRestrictions(t *testing.T) {
	t.Parallel()
	s := validStart()
	s.PublicationHelper, s.PictureHelper, s.StepKey, s.Push = true, true, "open_pr", false
	if err := s.Validate(wire.Policy{}); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*wire.Start){
		func(v *wire.Start) { v.StepKey = "implement" },
		func(v *wire.Start) { v.Push = true },
		func(v *wire.Start) { v.PublicationHelper = false },
		func(v *wire.Start) { v.PrepareRebase = true },
		func(v *wire.Start) { v.AgentType = wire.Publication },
	} {
		v := s
		change(&v)
		if v.Validate(wire.Policy{}) == nil {
			t.Fatal("accepted invalid picture helper")
		}
	}
}

func TestCommitSizes(t *testing.T) {
	t.Parallel()
	for _, n := range []int{39, 40, 41, 63, 64, 65} {
		for _, digit := range []string{"a", "A", "g"} {
			id := strings.Repeat(digit, n)
			if wire.IsCommit(id) != (n == 40 && digit == "a") || wire.IsObjectID(id) != ((n == 40 || n == 64) && digit == "a") {
				t.Errorf("unexpected validation for %q", id)
			}
		}
	}
}
