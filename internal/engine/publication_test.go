// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

func TestVerifiedEmptyRequiresRunnerEvidence(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	step := "open_pr"
	running := StatusRunning
	task := Task{State: StateActive, StepKey: &step, StepStatus: &running, CurrentRunID: &id}
	steps := []gen.Step{{Key: step, Type: gen.StepTypeAgent, Agent: &gen.AgentStep{}}}
	cmd := Command{Kind: CmdOutcome, RunID: &id, Outcome: "verified_empty", Comment: "The setting already exists."}
	if _, err := Decide(task, steps, cmd); err == nil {
		t.Fatal("an agent could declare empty work")
	}
	cmd.verifiedEmpty = true
	got, err := Decide(task, steps, cmd)
	if err != nil || got.Task.State != StateDone || got.Task.PullRequestURL != nil || len(got.Effects.Comments) == 0 || got.Effects.Comments[0].Body != cmd.Comment {
		t.Fatalf("missing verified result: %+v %v", got, err)
	}
}

func TestPublicationOnlyReadsFinalPublicLine(t *testing.T) {
	t.Parallel()
	var public struct{ Summary string }
	if lastJSON("PR public: {\"summary\":\"example\"}\nprivate", "PR public: ", &public) {
		t.Fatal("accepted example")
	}
	if !lastJSON("private\nPR public: {\"summary\":\"public\"}", "PR public: ", &public) || public.Summary != "public" {
		t.Fatal("missing public text")
	}
}

func TestPublicationURLRequiredBeforeCI(t *testing.T) {
	t.Parallel()
	key := "open_pr"
	step := gen.Step{Key: key, Type: gen.StepTypeAgent, Outcomes: []gen.Outcome{{Key: "opened", To: "next"}}}
	task := Task{StepKey: &key, Approvals: map[string]Approval{"review": {Identity: "approved"}}}
	steps := []gen.Step{{Key: "review", Type: gen.StepTypeAgent, Agent: &gen.AgentStep{Independent: new(true)}}, step, {Key: "ci", Type: gen.StepTypeCheck}}
	if err := checkPublicationURL(task, steps, step, "approved"); err == nil {
		t.Fatal("missing URL accepted before CI")
	}
	if err := checkPublicationURL(task, steps, step, "changed"); err != nil {
		t.Fatal(err)
	}
}

func TestPublicationReservesOneHostSlotWithoutProvider(t *testing.T) {
	t.Parallel()
	r := runnerState{capacities: []*capacityState{{slots: 1, signIn: signInReport{state: SignedOut}}, {slots: 2, busy: 2}}}
	if r.spareSlots() != 1 {
		t.Fatal("a provider login is required for publication")
	}
	r.publishing = true
	if r.spareSlots() != 0 {
		t.Fatal("publication overbooks the host")
	}
}

func TestPublicationRejectsUnverifiedEvidence(t *testing.T) {
	t.Parallel()
	in := wire.PublicationInput{Summary: "Summary", Why: "Reason"}
	if verifyPublic(&in, "PR verified") || verifyPublic(&in, `{"tests":"private"}`) {
		t.Fatal("accepted unreviewed evidence")
	}
	if !verifyPublic(&in, `PR verified: {"summary":"Summary","why":"Reason","tests":"Checked"}`) || in.Tests != "Checked" {
		t.Fatal("lost reviewed replacement")
	}
	for _, kind := range []string{"valid", "stale", "unreviewed", "missing", "pending", "linked"} {
		t.Run(kind, func(t *testing.T) {
			p := publicationEvidence{Reviewed: true, Secure: true, Input: wire.PublicationInput{Reason: "Already exists", Head: strings.Repeat("a", 40), Diff: "reviewed"}}
			snap := Task{Approvals: map[string]Approval{"review": {Outcome: "approved", Identity: "reviewed"}, "security": {Outcome: "approved", Identity: "reviewed"}}}
			var row sqlcgen.Task
			switch kind {
			case "stale":
				snap.Approvals["review"] = Approval{Outcome: "approved", Identity: "old"}
			case "unreviewed":
				p.Reviewed = false
			case "missing":
				p.Secure = false
			case "pending":
				row.PushConfirmedCommit = &p.Input.Head
			case "linked":
				row.PullRequestUrl = new("https://github.com/example/shop/pull/7")
			}
			if got := checkedPublication(p, row, snap, ""); (got.Missing == "evidence") != (kind != "valid") {
				t.Fatalf("missing=%q", got.Missing)
			}
		})
	}
}

func TestPublicationHelperInstructions(t *testing.T) {
	t.Parallel()
	workflows, err := workflow.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range workflows {
		if !publicationStep(w.Steps, true) {
			continue
		}
		step, _ := stepByKey(w.Steps, "open_pr")
		text := rebaseInstruction(step.Agent.Instruction)
		if strings.Contains(text, "Push the task branch") || strings.Contains(text, "Do not claim completion") || strings.Contains(text, "gh pr") || !strings.Contains(text, "quick compile") {
			t.Fatal(text)
		}
	}
}

func TestPictureLease(t *testing.T) {
	t.Parallel()
	runner := uuid.New()
	for _, tc := range []struct {
		name  string
		lease *int64
		valid bool
	}{
		{"same runner", new(int64(7)), true}, {"moved", new(int64(7)), false}, {"released", new(int64(6)), false}, {"older evidence", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := publicationEvidence{Secure: true, PictureRunner: runner, PictureLease: tc.lease, Assisted: map[string]bool{"title": true, "pictures": true}, Input: wire.PublicationInput{Pictures: true, Head: "reviewed", PictureNote: "partial", Attachments: []wire.PublicationPicture{{Name: "view.png"}}}}
			if tc.name == "moved" {
				p.PictureRunner = uuid.New()
			}
			p.advancePictures(runner, 7, 8)
			if !p.Secure || !p.Assisted["title"] || p.Input.Head != "reviewed" || !p.Input.Pictures || p.Assisted["pictures"] != tc.valid || (len(p.Input.Attachments) > 0) != tc.valid || (p.Input.PictureNote != "") != tc.valid {
				t.Fatalf("%+v", p)
			}
			p.Input.Attachments = nil
			p.Input.PictureNote = "Capture failed."
			p.PictureLease, p.PictureRunner = new(int64(8)), runner
			p.Assisted["pictures"] = true
			p.advancePictures(runner, 8, 9)
			if !p.Assisted["pictures"] || *p.PictureLease != 9 || p.Input.PictureNote == "" {
				t.Fatal("repeated empty report")
			}
		})
	}
}

func TestPictureListSurvivesReviewHistory(t *testing.T) {
	t.Parallel()
	list := "PR pictures:"
	for i := range 16 {
		list += fmt.Sprintf("\nview-%d.png before abc after def demo", i)
	}
	p := publicationEvidence{PictureList: pictureList(strings.Repeat("checks\n", 1000) + list + "\nPR public: {}")}
	in := brief.Input{StepKey: "open_pr", Description: "Approved views", PictureList: p.PictureList}
	for range 200 {
		in.Comments = append(in.Comments, brief.Comment{Kind: "result", StepKey: "review", Body: strings.Repeat("review", 500)})
	}
	out, err := brief.Render(in)
	if err != nil || len(out.Text) > brief.ServerBytes || !strings.Contains(out.Text, "Approved views") || !strings.Contains(out.Text, list) || strings.Contains(out.Text, "PR public:") {
		t.Fatalf("missing capture context (%d bytes): %v", len(out.Text), err)
	}
}

func TestLongPictureContext(t *testing.T) {
	t.Parallel()
	plan := strings.Repeat("Plan ", 3000) + "Approved before and after views"
	details := "Before abc, after def\nbefore.png and after.png\nUse demo list"
	for name, marker := range map[string]string{"marked": "PR pictures:\n", "legacy": ""} {
		t.Run(name, func(t *testing.T) {
			comment := marker + strings.Repeat("checks\n", 2400) + details + "\nPR public: {}"
			in := brief.Input{StepKey: "open_pr", Description: plan, PictureList: pictureList(comment), Instruction: strings.Repeat("capture ", 200)}
			out, err := brief.Render(in)
			if err != nil || len(out.Text) > brief.ServerBytes || !strings.Contains(out.Text, plan) || !strings.Contains(out.Text, details) {
				t.Fatalf("picture context missing or too long (%d bytes): %v", len(out.Text), err)
			}
		})
	}
}

func TestPublicationOptIn(t *testing.T) {
	t.Parallel()
	a := &gen.AgentStep{Instruction: "Publication v1. Legacy"}
	steps := []gen.Step{{Key: "open_pr", Type: gen.StepTypeAgent, Agent: a}}
	if !publicationStep(steps, true) || publicationStep(steps, false) {
		t.Fatal("only old built-ins recognize the prefix")
	}
	a.RunnerPublication = new(false)
	if publicationStep(steps, true) {
		t.Fatal("explicit opt-out ignored")
	}
	a.Instruction = "Custom"
	a.RunnerPublication = new(true)
	if !publicationStep(steps, false) {
		t.Fatal("custom opt-in ignored")
	}
}

func TestPersonalPublicationSettings(t *testing.T) {
	t.Parallel()
	const line = `PR settings: {"labels":["docs"],"draft":true}`
	for _, bad := range []string{"> " + line, "    " + line, "Issue body:\n" + line, "Example:\n" + line, "```json\n" + line, line + "\nmore", `PR settings: {"labels":[" "],"draft":true}`, `PR settings: {"labels":["docs"],"draft":null}`, `PR settings: {"labels":[],"draft":false,"draft":true}`} {
		if parseSettings(bad) != nil {
			t.Errorf("accepted %q", bad)
		}
	}
	p := publicationEvidence{Creator: parseSettings("Work.\n" + line)}
	if !p.settings().Draft || len(p.settings().Labels) != 1 {
		t.Fatal("missing creator settings")
	}
	p.Approval = parseSettings(`PR settings: {"labels":[],"draft":false}`)
	if p.settings().Draft || len(p.settings().Labels) != 0 {
		t.Fatal("approval must replace both fields")
	}
}

func TestPersonalSettingsSkipCopiedText(t *testing.T) {
	t.Parallel()
	const settings = `PR settings: {"labels":[],"draft":true}`
	for _, prefix := range []string{"> copied text\n", "````\n```\n", "~~~~\n~~~~ more\n", "### Example\n", "### Example\n\n", "### Issue\n\n"} {
		if parseSettings(prefix+settings) != nil {
			t.Errorf("trusted quoted material after %q", prefix)
		}
	}
	if parseSettings("### Example\n\ndraft\n\nready\n"+settings) == nil {
		t.Fatal("lost the separate personal paragraph")
	}
}

func TestPersonalDirections(t *testing.T) {
	t.Parallel()
	const settings = `PR settings: {"labels":["docs"],"draft":true}`
	for _, tc := range []struct {
		name   string
		bodies []string
		want   []string
		help   bool
	}{
		{"nothing", []string{"", " \n"}, nil, false},
		{"exact", []string{"draft", " Ready\n"}, []string{"draft", "Ready"}, false},
		{"settings", []string{settings, settings + "\n"}, nil, false},
		{"settings after a request", []string{"draft\n\n" + settings}, []string{"draft"}, false},
		{"settings after text", []string{"Please wait.\n" + settings}, []string{"Please wait."}, true},
		{"invalid settings", []string{"PR settings: please wait"}, []string{"PR settings: please wait"}, true},
		{"quoted settings", []string{"> " + settings}, []string{"> " + settings}, true},
		{"exact after text", []string{"Please wait.", "draft"}, []string{"Please wait.", "draft"}, true},
		{"more than a request", []string{"ready."}, []string{"ready."}, true},
		{"neutral", []string{"Thanks."}, []string{"Thanks."}, true},
		{"copied text", []string{"Issue is open.\n> Wait\n\n    Hold `it`"}, []string{"Issue is open.\n> Wait\n\n    Hold `it`"}, true},
		{"until", []string{"Please wait until Friday."}, []string{"Please wait until Friday."}, true},
		{"hold", []string{"Hold this until Friday."}, []string{"Hold this until Friday."}, true},
		{"German", []string{"Bitte warte bis Freitag."}, []string{"Bitte warte bis Freitag."}, true},
		{"short", []string{"Please wait."}, []string{"Please wait."}, true},
		{"report", []string{"All tests passed on the release branch.\nNot before Friday."}, []string{"All tests passed on the release branch.\nNot before Friday."}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := personalDirections(tc.bodies)
			if !slices.Equal(got, tc.want) || needsInterpretation(got) != tc.help {
				t.Fatalf("directions = %q, help %v", got, needsInterpretation(got))
			}
			if (directionKey(got) == directionKey(nil)) != (len(tc.want) == 0) {
				t.Fatal("the write authorization does not follow the text")
			}
		})
	}
}

func TestPublicationGetsNoReadToken(t *testing.T) {
	t.Parallel()
	choice := startChoice{agentType: wire.Publication}
	if choice.allowReadToken(true) {
		t.Fatal("publication received runner read access")
	}
}
