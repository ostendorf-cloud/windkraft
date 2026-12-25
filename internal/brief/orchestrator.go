// SPDX-License-Identifier: Elastic-2.0

package brief

import (
	"bytes"
	"cmp"
	_ "embed" // The templates are embedded.
	"fmt"
	"slices"
	"strings"
	"text/template"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

//go:embed orchestrator_decide.tmpl
var decideSource string

//go:embed orchestrator_sort.tmpl
var sortStageSource string

//go:embed orchestrator_external.tmpl
var externalSource string

// sharedSource holds what the built-in turn and a session outside are told alike.
//
//go:embed orchestrator_shared.tmpl
var sharedSource string

var (
	decideTmpl    = withShared("decide", decideSource)
	externalTmpl  = withShared("external", externalSource)
	sortStageTmpl = template.Must(template.New("sort").Parse(sortStageSource))
)

func withShared(name, source string) *template.Template {
	return template.Must(template.Must(template.New(name).Parse(source)).Parse(sharedSource))
}

// The limits of the parts of the input of the strong model, in bytes. The fixed
// text of a turn comes with the release and has a limit of its own.
const (
	MaxTurnRulesBytes     = 16000
	MaxTurnRecordsBytes   = 6000
	MaxTurnStateLineBytes = 10000
	MaxTurnItemsBytes     = 6000
	MaxTurnNotesBytes     = 6000
	MaxTurnRecentBytes    = 8000
	MaxTurnInputBytes     = 8000
	MaxTurnProjectsBytes  = 4000
	MaxTurnModelsBytes    = 2000
	MaxTurnBacklogBytes   = 1900
	MaxTurnRunnersBytes   = 2500
	MaxDecideBytes        = 71000
	MaxFixedBytes         = 13000
)

// The limits of the parts of the input of the small model, in bytes.
const (
	MaxSortNewBytes       = 4000
	MaxSortRecentBytes    = 2000
	MaxSortStageProjBytes = 2500
	MaxSortStageBytes     = 26000
)

// A new text longer than this shows its start and end only.
const (
	maxWholeChars = 4000
	maxWholeBytes = 6000
	excerptStart  = 3000
	excerptEnd    = 2000
	// maxItemLine cuts one line of the open items.
	maxItemLine = 300
	// maxStateTitle cuts the title of a task in the state.
	maxStateTitle = 120
	// maxBacklogTitle cuts the title of a task of the backlog, in characters.
	maxBacklogTitle = 80
	// maxRunnerName cuts the name of a runner, in characters.
	maxRunnerName = 60
)

// OwnerRule is one rule of a person, as the brief shows it.
type OwnerRule struct {
	Text      string
	ProjectID *uuid.UUID
}

// RuleLine is the line of a rule. It names the project by its ID, so renaming a
// project does not change the size of the rules.
func RuleLine(r OwnerRule) string {
	scope := "all projects"
	if r.ProjectID != nil {
		scope = "project " + r.ProjectID.String()
	}
	return "- (" + scope + ") " + oneLine(r.Text)
}

// RulesBytes is the size of the rules as they stand in the brief.
func RulesBytes(rs []OwnerRule) int {
	n := 0
	for _, r := range rs {
		n += len(data(RuleLine(r))) + 1
	}
	return n
}

// StateTask is one open task.
type StateTask struct {
	Number int64
	Title  string
	Status string
	// Level is how urgent the item of a task that waits for a person is, and
	// empty for every other task.
	Level string
}

// BacklogTask is a task in the backlog that the orchestrator may start.
type BacklogTask struct {
	Number int64
	ID     uuid.UUID
	Title  string
}

// Backlog is what the orchestrator may start from the backlog.
type Backlog struct {
	// Tasks and StartOthers are the modes of the two keys that decide about a
	// start. Without them the part is left out.
	Tasks, StartOthers string
	// List is in the order of the scheduler, the first one to start first.
	List []BacklogTask
}

// Runners is what the brief says about the runners.
type Runners struct {
	// Server is the version of the server.
	Server string
	// Projects and Modes are the modes of the keys projects and runners.
	// Without them the part is left out.
	Projects, Modes string
	List            []RunnerState
}

// RunnerState is one runner.
type RunnerState struct {
	ID      uuid.UUID
	Name    string
	Version string
	// Behind says that the server is of a higher release.
	Behind  bool
	Enabled bool
	// Managed says that a managed host belongs to it, OperationRuns that an
	// operation of that host runs.
	Managed, OperationRuns bool
	Runs, Checks           int
	Capacity               []RunnerSlots
}

// RunnerSlots is the slots of one program and account of a runner.
type RunnerSlots struct {
	AgentType, Account string
	Slots              int
}

// OpenItem is one open thing of the conversation, on one line.
type OpenItem struct {
	// ID is set for what a result can close or drop.
	ID   string
	Text string
}

// PastMessage is a message that was said before.
type PastMessage struct {
	ID     uuid.UUID
	Author string
	At     time.Time
	Body   string
}

// NewInput is one thing that is new for this turn: a message of a person, or
// something that happened.
type NewInput struct {
	Event uuid.UUID
	// MessageID is set for a message.
	MessageID *uuid.UUID
	Author    string
	// Corrects is the message this one corrects.
	Corrects *uuid.UUID
	// Text is the message, or the line that says what happened.
	Text string
	// Rest is where all of a long line that is no message can be read.
	Rest string
	// Round is set for a round of opinions that ended.
	Round *EndedRound
}

// ProjectRef is a project of the installation.
type ProjectRef struct {
	ID            string
	Name          string
	RepositoryURL string
}

// TurnDecision is the short form of a decision that applies.
type TurnDecision struct {
	ID    string
	Scope string
	Short string
	Link  string
}

// OrchestratorInput is what a turn of the orchestrator is built from.
type OrchestratorInput struct {
	Rules []OwnerRule
	// Records are the decision records that apply. Without them the heading is
	// left out.
	Records []TurnDecision

	Tasks []StateTask
	// TaskTotal counts all open tasks, also those not given.
	TaskTotal int

	Backlog Backlog

	// Runners goes to the strong model and a session outside only.
	Runners Runners

	// Done is what a session outside did in a turn it did not finish.
	Done      []OpenItem
	Questions []OpenItem
	Times     []OpenItem
	Holds     []OpenItem
	Refused   []OpenItem
	Proposals []OpenItem

	// Notes are the notes of the turn before, rendered.
	Notes    string
	Recent   []PastMessage // newest first
	Input    []NewInput    // oldest first
	Projects []ProjectRef

	// Models is what a round of opinions can ask. Only the strong model gets it.
	Models OpinionModels

	// Failure says what was wrong with the run before of this turn.
	Failure string
	Now     time.Time
}

type orchestratorView struct {
	Rules, Records, State, Items, Notes, Recent, Input, Projects, Models, Failure, Now, Backlog, Runners string
	// TurnID and Interrupted are of a session outside.
	TurnID, Interrupted string
	ReadAccess          bool
}

// cutLines joins lines while they fit, and says how many did not and how to
// read them.
func cutLines(lines []string, limit int, rest string) string {
	var b strings.Builder
	for i, l := range lines {
		left := len(lines) - i
		mark := fmt.Sprintf("[cut: %d more, %s]", left, rest)
		need := len(l) + 1
		if i < len(lines)-1 {
			need += len(mark)
		}
		if b.Len()+need > limit {
			b.WriteString(mark)
			break
		}
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

// cutText cuts a text to limit bytes and says how to read the rest.
func cutText(s string, limit int, rest string) string {
	if len(s) <= limit {
		return s
	}
	mark := " [cut: " + rest + "]"
	return head(s, limit-len(mark)) + mark
}

// head returns at most n bytes of the start of a text, on a rune boundary.
func head(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:max(n, 0)]
}

// tail returns at most n bytes of the end of a text, on a rune boundary.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	at := len(s) - n
	for at < len(s) && !utf8.RuneStart(s[at]) {
		at++
	}
	return s[at:]
}

// excerpt returns a text as it is, or the start and end of a long one with its
// length and where all of it is.
func excerpt(text, rest string) string {
	body := data(text)
	if utf8.RuneCountInString(text) <= maxWholeChars && len(body) <= maxWholeBytes {
		return body
	}
	return head(body, excerptStart) +
		fmt.Sprintf("\n[cut: the text has %d characters, read all of it with %s]\n", utf8.RuneCountInString(text), rest) +
		tail(body, excerptEnd)
}

// inputText renders one new thing.
func inputText(in NewInput) string {
	if in.Round != nil {
		return roundText(*in.Round)
	}
	if in.MessageID == nil {
		return "- " + excerpt(oneLine(in.Text), in.Rest)
	}
	head1 := fmt.Sprintf("Message %s of %s", in.MessageID, data(oneLine(in.Author)))
	if in.Corrects != nil {
		head1 += fmt.Sprintf(", which corrects message %s", in.Corrects)
	}
	return head1 + ":\n" + excerpt(in.Text, "GET /v1/orchestrator/messages/"+in.MessageID.String()) + "\n"
}

// fitInput returns the new input that fits into limit, oldest first, and the
// events of it. What does not fit goes into the next turn: nothing is cut
// silently.
func fitInput(input []NewInput, limit int) (string, []uuid.UUID) {
	var b strings.Builder
	var taken []uuid.UUID
	for _, in := range input {
		s := inputText(in)
		if b.Len()+len(s)+1 > limit {
			break
		}
		b.WriteString(s)
		b.WriteByte('\n')
		taken = append(taken, in.Event)
	}
	return strings.TrimRight(b.String(), "\n"), taken
}

// recentText writes the last messages word for word, the newest at the end,
// as many as fit.
func recentText(msgs []PastMessage, limit int) string {
	const rest = "GET /v1/orchestrator/messages lists the earlier ones"
	mark := "[cut: earlier messages, " + rest + "]\n"
	var parts []string
	used := len(mark)
	cut := false
	for _, m := range msgs {
		s := fmt.Sprintf("%s, message %s, %s:\n%s\n", data(oneLine(m.Author)), m.ID, m.At.UTC().Format("2006-01-02 15:04"), data(m.Body))
		if used+len(s) > limit {
			cut = true
			// The newest one is always shown, at least its start.
			if len(parts) == 0 {
				parts = append(parts, cutText(s, limit-len(mark)-1, "GET /v1/orchestrator/messages/"+m.ID.String())+"\n")
			}
			break
		}
		used += len(s)
		parts = append(parts, s)
	}
	var b strings.Builder
	if cut {
		b.WriteString(mark)
	}
	for i := len(parts) - 1; i >= 0; i-- {
		b.WriteString(parts[i])
	}
	return strings.TrimRight(b.String(), "\n")
}

func projectLines(ps []ProjectRef, limit int) string {
	lines := make([]string, 0, len(ps))
	for _, p := range ps {
		lines = append(lines, data(fmt.Sprintf("- %s %s %s", p.ID, oneLine(p.Name), oneLine(p.RepositoryURL))))
	}
	return orNone(cutLines(lines, limit, "GET /v1/projects lists all"), "- none")
}

func ruleLines(rs []OwnerRule) string {
	lines := make([]string, 0, len(rs))
	for _, r := range rs {
		lines = append(lines, data(RuleLine(r)))
	}
	return strings.Join(lines, "\n")
}

func recordLines(ds []TurnDecision) string {
	lines := make([]string, 0, len(ds))
	for _, d := range ds {
		lines = append(lines, data(fmt.Sprintf("- %s (%s): %s %s", oneLine(d.ID), oneLine(d.Scope), oneLine(d.Short), oneLine(d.Link))))
	}
	return cutLines(lines, MaxTurnRecordsBytes, "GET /v1/decisions lists them")
}

func stateText(ts []StateTask, total int) string {
	var b strings.Builder
	shown := 0
	const room = 200
	for _, t := range ts {
		status := oneLine(t.Status)
		if t.Level != "" {
			status += ", level " + t.Level
		}
		l := data(fmt.Sprintf("- #%d %s: %s", t.Number, status, cutBytes(oneLine(t.Title), maxStateTitle)))
		if b.Len()+len(l)+room > MaxTurnStateLineBytes {
			break
		}
		b.WriteString(l + "\n")
		shown++
	}
	if rest := total - shown; rest > 0 {
		fmt.Fprintf(&b, "[cut: %d more open tasks, GET /v1/tasks lists them]", rest)
	}
	return orNone(strings.TrimRight(b.String(), "\n"), "No open task.")
}

// backlogText writes the modes and one line per task, as many as fit.
func backlogText(b Backlog) string {
	if b.Tasks == "" && b.StartOthers == "" {
		return ""
	}
	head := fmt.Sprintf("Authority: tasks (yours) %s, start_others (of others) %s.\n", b.Tasks, b.StartOthers)
	lines := make([]string, 0, len(b.List))
	for _, t := range b.List {
		title := []rune(oneLine(t.Title))
		if len(title) > maxBacklogTitle {
			title = append(title[:maxBacklogTitle], []rune(" [cut]")...)
		}
		lines = append(lines, data(fmt.Sprintf("- #%d %s %s", t.Number, t.ID, string(title))))
	}
	return head + orNone(cutLines(lines, MaxTurnBacklogBytes-len(head), "GET /v1/tasks?state=backlog lists them"), "- none")
}

// runnersText writes the version of the server, the modes and one line per
// runner, the ones behind or paused first.
func runnersText(r Runners) string {
	if r.Projects == "" && r.Modes == "" {
		return ""
	}
	head := fmt.Sprintf("Server %s. Authority: projects %s, runners %s.", data(oneLine(r.Server)), r.Projects, r.Modes)
	enabled := 0
	for _, x := range r.List {
		if x.Enabled {
			enabled++
		}
	}
	if enabled == 1 {
		head += " Only one runner is enabled: when it is paused, all work stops, the built-in turns included."
	}
	head += "\n"
	list := slices.Clone(r.List)
	first := func(x RunnerState) int {
		if x.Behind || !x.Enabled {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(list, func(a, b RunnerState) int {
		return cmp.Or(cmp.Compare(first(a), first(b)), cmp.Compare(a.Name, b.Name))
	})
	lines := make([]string, 0, len(list))
	for _, x := range list {
		lines = append(lines, data(runnerLine(x)))
	}
	return head + orNone(cutLines(lines, MaxTurnRunnersBytes-len(head), "GET /v1/runners lists all"), "- none")
}

func runnerLine(x RunnerState) string {
	name := []rune(oneLine(x.Name))
	if len(name) > maxRunnerName {
		name = append(name[:maxRunnerName], []rune(" [cut]")...)
	}
	version := cutBytes(oneLine(x.Version), 40)
	if version == "" {
		version = "version unknown"
	}
	if x.Behind {
		version += " behind"
	}
	state := "enabled"
	if !x.Enabled {
		state = "paused"
	}
	work := fmt.Sprintf("%d runs %d checks", x.Runs, x.Checks)
	if !x.Enabled && x.Runs == 0 && x.Checks == 0 {
		work = "empty"
	}
	parts := []string{version, state, work}
	for _, c := range x.Capacity {
		slot := c.AgentType
		if c.Account != "" {
			slot += " " + c.Account
		}
		parts = append(parts, fmt.Sprintf("%s slots %d", slot, c.Slots))
	}
	if x.Managed {
		parts = append(parts, "managed host")
	}
	if x.OperationRuns {
		parts = append(parts, "operation runs")
	}
	return fmt.Sprintf("- %s %s: %s", x.ID, string(name), strings.Join(parts, ", "))
}

func itemLines(in OrchestratorInput) string {
	var lines []string
	add := func(kind string, items []OpenItem, route string) {
		for _, i := range items {
			l := kind
			if i.ID != "" {
				l += " " + i.ID
			}
			lines = append(lines, "- "+l+": "+cutText(data(oneLine(i.Text)), maxItemLine, route))
		}
	}
	// First: what a session did must not be what gets cut.
	add("done since", in.Done, "GET /v1/orchestrator/log")
	add("open", in.Questions, "GET /v1/orchestrator/messages")
	add("time", in.Times, "GET /v1/orchestrator/turns has the whole note in open_times")
	add("hold", in.Holds, "GET /v1/tasks")
	add("refused", in.Refused, "GET /v1/orchestrator/log")
	add("proposal", in.Proposals, "GET /v1/orchestrator/log?state=proposed")
	return orNone(cutLines(lines, MaxTurnItemsBytes,
		"GET /v1/orchestrator/messages and GET /v1/orchestrator/log hold them"), "Nothing is open.")
}

func execute(t *template.Template, v orchestratorView) (string, error) {
	var b bytes.Buffer
	if err := t.Execute(&b, v); err != nil {
		return "", fmt.Errorf("build the brief of a turn: %w", err)
	}
	return strings.TrimSpace(b.String()) + "\n", nil
}

// decideView fills what the strong model and a session outside are both given.
func decideView(in OrchestratorInput) (orchestratorView, []uuid.UUID) {
	input, taken := fitInput(in.Input, MaxTurnInputBytes)
	v := orchestratorView{
		// A rule is never cut: saving one checks RulesBytes against the limit.
		Rules:    ruleLines(in.Rules),
		State:    stateText(in.Tasks, in.TaskTotal),
		Backlog:  backlogText(in.Backlog),
		Items:    itemLines(in),
		Notes:    orNone(cutText(data(in.Notes), MaxTurnNotesBytes, "GET /v1/orchestrator/turns"), "Empty: there are no notes yet."),
		Recent:   orNone(recentText(in.Recent, MaxTurnRecentBytes), "None."),
		Input:    orNone(input, "Nothing new."),
		Projects: projectLines(in.Projects, MaxTurnProjectsBytes),
		Models:   modelText(in.Models),
		Runners:  runnersText(in.Runners),
		Failure:  cutBytes(data(oneLine(in.Failure)), 500),
		Now:      in.Now.UTC().Format(time.RFC3339),
	}
	if len(in.Records) > 0 {
		v.Records = recordLines(in.Records)
	}
	return v, taken
}

// BuildDecide writes the input of the strong model. It returns the events of
// the new input that fits into it.
func BuildDecide(in OrchestratorInput, readAccess bool) (string, []uuid.UUID, error) {
	v, taken := decideView(in)
	v.ReadAccess = readAccess
	out, err := execute(decideTmpl, v)
	return out, taken, err
}

// ExternalTurn is what the brief of a session outside says about its turn.
type ExternalTurn struct {
	// ID is the open turn, or nil without one.
	ID *uuid.UUID
	// InterruptedAt is when the first of the unfinished turns before this one
	// was delivered, or zero.
	InterruptedAt time.Time
	// Waiting is how many events wait, for the brief without a turn.
	Waiting int
}

// FitExternal returns the events a turn of a session outside takes: what does
// not fit into its brief stays for the next one.
func FitExternal(input []NewInput) []uuid.UUID {
	_, taken := fitInput(input, MaxTurnInputBytes)
	return taken
}

// BuildExternal writes the brief of a session outside.
func BuildExternal(in OrchestratorInput, turn ExternalTurn) (string, error) {
	v, taken := decideView(in)
	switch {
	case turn.ID == nil && turn.Waiting > 0:
		v.Input = fmt.Sprintf("%d events wait. `windkraft orchestrator wait` delivers them.", turn.Waiting)
	case turn.ID == nil:
		v.Input = "Nothing new. `windkraft orchestrator wait` waits for the next event."
	case len(taken) < len(in.Input):
		v.Input += fmt.Sprintf("\n[cut: %d more of this turn, GET /v1/orchestrator/messages]", len(in.Input)-len(taken))
	}
	if turn.ID != nil {
		v.TurnID = turn.ID.String()
	}
	if !turn.InterruptedAt.IsZero() {
		v.Interrupted = turn.InterruptedAt.UTC().Format(time.RFC3339)
	}
	return execute(externalTmpl, v)
}

// BuildSortStage writes the input of the small model. ok is false when the new
// messages or the rules do not fit into it: the strong model takes over then,
// so that no rule and no message is left out.
func BuildSortStage(in OrchestratorInput, readAccess bool) (out string, taken []uuid.UUID, ok bool, err error) {
	input, taken := fitInput(in.Input, MaxSortNewBytes)
	rules := ruleLines(in.Rules)
	if len(taken) != len(in.Input) || len(rules) > MaxTurnRulesBytes {
		return "", nil, false, nil
	}
	v := orchestratorView{
		Rules:      rules,
		Recent:     orNone(recentText(in.Recent, MaxSortRecentBytes), "None."),
		Input:      input,
		Projects:   projectLines(in.Projects, MaxSortStageProjBytes),
		Failure:    cutBytes(data(oneLine(in.Failure)), 500),
		Now:        in.Now.UTC().Format(time.RFC3339),
		ReadAccess: readAccess,
	}
	out, err = execute(sortStageTmpl, v)
	return out, taken, err == nil, err
}

func orNone(s, none string) string {
	if strings.TrimSpace(s) == "" {
		return none
	}
	return s
}

// cutBytes cuts a text to at most limit bytes on a rune boundary and marks the cut.
func cutBytes(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return head(s, limit) + " [cut]"
}
