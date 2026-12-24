// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

const (
	// maxTitle is the most characters the API takes as an initiative title.
	maxTitle = 200
	// maxIdea is the most characters the API takes as an idea.
	maxIdea = 100000
)

func (a *app) initiativesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "initiatives",
		Short: "Work with initiatives",
		Long: "Initiatives turn an idea into an approved concept. These commands list them, show them, file them and talk about them: they save and answer rounds, ask for changes, retry a failed turn and cancel.\n" +
			"There is no command to approve a concept: a person approves it in the web app.",
		Args: cobra.NoArgs,
		RunE: helpRun,
	}
	cmd.AddCommand(a.initiativesList(), a.initiativesShow(), a.initiativesCreate(), a.initiativesSaveRound(), a.initiativesAnswer(), a.initiativesRequestChanges(), a.initiativesRetryTurn(), a.initiativesCancel())
	return cmd
}

func parseInitiativeState(v string) (gen.InitiativeState, error) {
	switch s := gen.InitiativeState(strings.ToLower(strings.TrimSpace(v))); s {
	case gen.InitiativeStateAsking, gen.InitiativeStateConceptReady, gen.InitiativeStateApproved, gen.InitiativeStateBuilding,
		gen.InitiativeStateWaitingForOwner, gen.InitiativeStateLive, gen.InitiativeStateFailed, gen.InitiativeStateCanceled:
		return s, nil
	default:
		return "", usagef("--state is %q: use asking, concept_ready, approved, building, waiting_for_owner, live, failed or canceled", oneLine(v))
	}
}

func (a *app) initiativesList() *cobra.Command {
	var (
		states []string
		limit  int
	)
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List initiatives, newest first",
		Example: "  windkraft initiatives list --state asking,concept_ready",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 1 {
				return usagef("--limit is %d: use 1 or more", limit)
			}
			var filter []gen.InitiativeState
			for _, s := range states {
				state, err := parseInitiativeState(s)
				if err != nil {
					return err
				}
				filter = append(filter, state)
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			list, err := c.ListInitiatives(cmd.Context(), filter, limit)
			if err != nil {
				return err
			}
			if a.output == "json" {
				if list == nil {
					list = []gen.InitiativeSummary{}
				}
				return a.json(list)
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "NUMBER\tID\tSTATE\tVERSION\tTITLE")
			for _, i := range list {
				_, _ = fmt.Fprintf(w, "#%d\t%s\t%s\t%s\t%s\n", i.Number, i.Id, i.State, versions(i.CurrentVersion, i.ApprovedVersion), oneLine(i.Title))
			}
			return w.Flush()
		},
	}
	f := cmd.Flags()
	f.StringSliceVar(&states, "state", nil, "only initiatives in these states, comma separated: asking, concept_ready, approved, building, waiting_for_owner, live, failed, canceled")
	f.IntVar(&limit, "limit", 50, "most initiatives to list")
	return cmd
}

// versions names the latest and the approved version of a concept.
func versions(current, approved *int) string {
	if current == nil {
		return "-"
	}
	s := fmt.Sprintf("v%d", *current)
	if approved != nil {
		s += fmt.Sprintf(" (approved v%d)", *approved)
	}
	return s
}

func (a *app) initiativesShow() *cobra.Command {
	var rounds bool
	cmd := &cobra.Command{
		Use:   "show <id|number>",
		Short: "Show an initiative by its ID or its number",
		Long: "Shows the idea, the state, the latest concept with its acceptance criteria and what is left out, and the latest round with its questions and answers.\n" +
			"With --rounds every round is shown. A number such as 12 or #12 is looked up in the list, newest first.",
		Example: "  windkraft initiatives show 12\n  windkraft initiatives show 12 --rounds --output json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			in, err := c.FindInitiative(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if !rounds {
				in = cli.WithLatestRound(in)
			}
			if a.output == "json" {
				return a.json(in)
			}
			a.printInitiative(in)
			return nil
		},
	}
	cmd.Flags().BoolVar(&rounds, "rounds", false, "show all rounds, not only the latest")
	return cmd
}

func (a *app) printInitiative(in gen.Initiative) {
	w := a.stdout
	_, _ = fmt.Fprintf(w, "#%d  %s\n", in.Number, oneLine(in.Title))
	w2 := a.table()
	row := func(k, v string) { _, _ = fmt.Fprintf(w2, "%s\t%s\n", k, v) }
	row("id:", in.Id.String())
	row("state:", string(in.State))
	row("concept:", versions(in.CurrentVersion, in.ApprovedVersion))
	row("created:", in.CreatedAt.UTC().Format(time.RFC3339))
	row("state changed:", in.StateChangedAt.UTC().Format(time.RFC3339))
	_ = w2.Flush()
	_, _ = fmt.Fprintf(w, "\nIdea\n%s\n", safeBlock(in.Idea))
	if c := in.Concept; c != nil {
		_, _ = fmt.Fprintf(w, "\nConcept v%d\n%s\n", c.Version, safeBlock(c.Concept))
		printList(w, "Acceptance criteria", c.AcceptanceCriteria)
		printList(w, "Out of scope", c.OutOfScope)
		if c.CostFrame.Text != "" {
			_, _ = fmt.Fprintf(w, "\nCost frame: %s\n", oneLine(c.CostFrame.Text))
		}
	}
	for _, r := range in.Rounds {
		a.printRound(r)
	}
}

func printList(w interface{ Write([]byte) (int, error) }, title string, items []string) {
	if len(items) == 0 {
		return
	}
	_, _ = fmt.Fprintf(w, "\n%s\n", title)
	for _, s := range items {
		_, _ = fmt.Fprintf(w, "- %s\n", oneLine(s))
	}
}

func (a *app) printRound(r gen.Round) {
	w := a.stdout
	kind, status := "questions", "open"
	if r.ConceptVersion != nil {
		kind = fmt.Sprintf("concept v%d", *r.ConceptVersion)
	}
	if r.AnsweredAt != nil {
		status = "answered"
	}
	_, _ = fmt.Fprintf(w, "\nRound %d, %s, %s\n", r.Number, kind, status)
	if r.ChangeRequest != nil && *r.ChangeRequest != "" {
		_, _ = fmt.Fprintf(w, "changes requested: %s\n", safeBlock(*r.ChangeRequest))
	}
	for _, q := range r.Questions {
		_, _ = fmt.Fprintf(w, "\n[%s] %s\n", oneLine(q.Id), oneLine(q.Title))
		if q.Body != "" {
			_, _ = fmt.Fprintf(w, "%s\n", safeBlock(q.Body))
		}
		if q.Options != nil {
			recommended := derefStrings(q.RecommendedOptions)
			for _, o := range *q.Options {
				mark := " "
				if slices.Contains(recommended, o.Label) {
					mark = "*"
				}
				_, _ = fmt.Fprintf(w, "  %s %s\n", mark, oneLine(o.Label))
			}
		}
		if q.Recommended != nil && *q.Recommended != "" {
			_, _ = fmt.Fprintf(w, "recommended: %s\n", oneLine(*q.Recommended))
		}
		switch {
		case q.DecideYourself != nil && *q.DecideYourself:
			_, _ = fmt.Fprintln(w, "answer: decide yourself")
		case q.Selected != nil && len(*q.Selected) > 0:
			_, _ = fmt.Fprintf(w, "answer: %s\n", oneLine(strings.Join(*q.Selected, ", ")))
			if q.Answer != nil && *q.Answer != "" {
				_, _ = fmt.Fprintf(w, "note: %s\n", safeBlock(*q.Answer))
			}
		case q.Answer != nil:
			_, _ = fmt.Fprintf(w, "answer: %s\n", safeBlock(*q.Answer))
		}
	}
}

// printInitiativeResult prints an initiative after a command that changed it.
func (a *app) printInitiativeResult(verb string, in gen.Initiative) error {
	if a.output == "json" {
		return a.json(cli.WithLatestRound(in))
	}
	_, _ = fmt.Fprintf(a.stdout, "%s initiative #%d\nid:    %s\nstate: %s\n", verb, in.Number, in.Id, in.State)
	if in.CurrentVersion != nil {
		_, _ = fmt.Fprintf(a.stdout, "concept: %s\n", versions(in.CurrentVersion, in.ApprovedVersion))
	}
	return nil
}

func (a *app) initiativesCreate() *cobra.Command {
	var title, idea, ideaFile string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "File an initiative",
		Long: "Files an initiative from an idea in the words of the person. The idea cannot be changed later.\n" +
			"--idea-file reads it from a file, or from the standard input with -.",
		Example: "  windkraft initiatives create --title \"Webhooks\" --idea \"Tell other systems when a task is done\"\n" +
			"  windkraft initiatives create --title \"Webhooks\" --idea-file idea.md",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			title = strings.TrimSpace(title)
			if title == "" {
				return usagef("--title is required")
			}
			if len([]rune(title)) > maxTitle {
				return usagef("the title has more than %d characters", maxTitle)
			}
			hasIdea := cmd.Flags().Changed("idea")
			if hasIdea == (ideaFile != "") {
				return usagef("use exactly one of --idea and --idea-file")
			}
			text := idea
			if ideaFile != "" {
				var err error
				if text, err = a.readText(ideaFile, "idea", maxIdea); err != nil {
					return err
				}
			}
			if strings.TrimSpace(text) == "" {
				return usagef("the idea is empty")
			}
			if len([]rune(text)) > maxIdea {
				return usagef("the idea has more than %d characters", maxIdea)
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			in, err := c.CreateInitiative(cmd.Context(), gen.CreateInitiative{Title: title, Idea: text})
			if err != nil {
				return err
			}
			return a.printInitiativeResult("Created", in)
		},
	}
	f := cmd.Flags()
	f.StringVar(&title, "title", "", "title of the initiative (required)")
	f.StringVar(&idea, "idea", "", "the idea")
	f.StringVar(&ideaFile, "idea-file", "", "file with the idea, or - for the standard input")
	return cmd
}

func (a *app) initiativesSaveRound() *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use:   "save-round <id|number> --file <json|->",
		Short: "Save a round of questions or a concept",
		Long: "Saves the next round of an initiative. The file holds JSON with either \"questions\" or \"concept\", as the API has it.\n" +
			"Use it when no turn of an agent does it: a session of a client asks the questions or writes the concept itself.",
		Example: "  windkraft initiatives save-round 12 --file round.json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if file == "" {
				return usagef("--file is required")
			}
			raw, err := a.readText(file, "round", maxDescription)
			if err != nil {
				return err
			}
			var body gen.SaveRound
			if err := json.Unmarshal([]byte(raw), &body); err != nil {
				return usagef("--file is not a round as JSON: %v", err)
			}
			if (body.Questions == nil) == (body.Concept == nil) {
				return usagef("the round needs either \"questions\" or \"concept\"")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			in, err := c.FindInitiative(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			out, err := c.SaveInitiativeRound(cmd.Context(), in.Id, body)
			if err != nil {
				return err
			}
			return a.printInitiativeResult("Saved a round of", out)
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "file with the round as JSON, or - for the standard input (required)")
	return cmd
}

func (a *app) initiativesAnswer() *cobra.Command {
	var (
		round         int
		answers       []string
		selects       []string
		decide        []string
		decideAllOpen bool
	)
	cmd := &cobra.Command{
		Use:   "answer <id|number> --round N",
		Short: "Answer the open round of questions",
		Long: "Answers the questions of a round. --answer sets a text, --select picks an option, --decide leaves one question to the agent, --decide-all-open leaves all others.\n" +
			"The command reads the initiative first and refuses a question the round does not have. The server checks the rest, for example that every question is answered.",
		Example: "  windkraft initiatives answer 12 --round 1 --answer q1=\"Use a cursor\" --select q2=Cursor --decide q3\n" +
			"  windkraft initiatives answer 12 --round 1 --answer q1=\"Use a cursor\" --decide-all-open",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if round < 1 {
				return usagef("--round is required: name the number of the round")
			}
			list, err := mergeAnswers(answers, selects)
			if err != nil {
				return err
			}
			for _, id := range decide {
				id = strings.TrimSpace(id)
				if id == "" {
					return usagef("--decide is empty: use a question id")
				}
				if i := slices.IndexFunc(list, func(x gen.Answer) bool { return x.QuestionId == id }); i >= 0 {
					return usagef("question %q has an answer and --decide", oneLine(id))
				}
				yes := true
				list = append(list, gen.Answer{QuestionId: id, DecideYourself: &yes})
			}
			if len(list) == 0 && !decideAllOpen {
				return usagef("give --answer, --select, --decide or --decide-all-open")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			in, err := c.FindInitiative(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := checkQuestions(in, round, list); err != nil {
				return err
			}
			// The API wants an array, never null.
			if list == nil {
				list = []gen.Answer{}
			}
			body := gen.AnswerRound{Round: round, Answers: list}
			if decideAllOpen {
				body.DecideAllOpen = &decideAllOpen
			}
			out, err := c.AnswerInitiativeRound(cmd.Context(), in.Id, body)
			if err != nil {
				return err
			}
			return a.printInitiativeResult("Answered round "+fmt.Sprint(round)+" of", out)
		},
	}
	f := cmd.Flags()
	f.IntVar(&round, "round", 0, "the number of the round (required)")
	f.StringArrayVar(&answers, "answer", nil, "a text answer or a note: <question id>=<text>, repeatable")
	f.StringArrayVar(&selects, "select", nil, "selects an option: <question id>=<label>, repeat it for a multiple question")
	f.StringArrayVar(&decide, "decide", nil, "leaves a question to the agent: <question id>, repeatable")
	f.BoolVar(&decideAllOpen, "decide-all-open", false, "leaves every question without an answer to the agent")
	return cmd
}

// checkQuestions refuses an answer for a question the round does not have.
func checkQuestions(in gen.Initiative, round int, list []gen.Answer) error {
	i := slices.IndexFunc(in.Rounds, func(r gen.Round) bool { return r.Number == round })
	if i < 0 {
		return fmt.Errorf("initiative #%d has no round %d", in.Number, round)
	}
	known := map[string]bool{}
	for _, q := range in.Rounds[i].Questions {
		known[q.Id] = true
	}
	for _, x := range list {
		if !known[x.QuestionId] {
			return usagef("round %d has no question %q", round, oneLine(x.QuestionId))
		}
	}
	return nil
}

func (a *app) initiativesRequestChanges() *cobra.Command {
	var comment, commentFile string
	cmd := &cobra.Command{
		Use:   "request-changes <id|number>",
		Short: "Ask for changes of the latest concept",
		Long: "Asks for changes of the latest concept of an initiative, with a comment that says what to change.\n" +
			"The command reads the initiative first and sends its latest version, so you do not type it.",
		Example: "  windkraft initiatives request-changes 12 --comment \"Leave out the export\"",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			hasComment := cmd.Flags().Changed("comment")
			if hasComment == (commentFile != "") {
				return usagef("use exactly one of --comment and --comment-file")
			}
			text := comment
			if commentFile != "" {
				var err error
				if text, err = a.readText(commentFile, "comment", maxComment); err != nil {
					return err
				}
			}
			text = strings.TrimSpace(text)
			if text == "" {
				return usagef("the comment is empty")
			}
			if len([]rune(text)) > maxComment {
				return usagef("the comment has more than %d characters", maxComment)
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			in, err := c.FindInitiative(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if in.CurrentVersion == nil {
				return fmt.Errorf("initiative #%d has no concept yet", in.Number)
			}
			out, err := c.RequestInitiativeChanges(cmd.Context(), in.Id, gen.RequestChanges{Comment: text, Version: *in.CurrentVersion})
			if err != nil {
				return err
			}
			return a.printInitiativeResult("Asked for changes of", out)
		},
	}
	f := cmd.Flags()
	f.StringVar(&comment, "comment", "", "what to change")
	f.StringVar(&commentFile, "comment-file", "", "file with the comment, or - for the standard input")
	return cmd
}

func (a *app) initiativesCancel() *cobra.Command {
	return &cobra.Command{
		Use:     "cancel <id|number>",
		Short:   "Cancel an initiative",
		Long:    "Cancels an initiative. The command asks no question, because it runs unattended: name the right initiative.",
		Example: "  windkraft initiatives cancel 12",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			in, err := c.FindInitiative(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			out, err := c.CancelInitiative(cmd.Context(), in.Id)
			if err != nil {
				return err
			}
			return a.printInitiativeResult("Canceled", out)
		},
	}
}

// --- status ---

func (a *app) statusCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show what blocks runs, what needs a person, what runs, what finished and which initiatives are open",
		Long: "Shows the short answer to \"what needs me?\": what blocks runs, the tasks and caught secrets that wait for a person, the number of tasks that run and that wait for a slot, the finished tasks not seen yet and the initiatives that are not finished.\n" +
			"On a server with an instance label the first line names the label and the server.\n" +
			"It asks the server six small questions and prints counts and short items, never a description. With --output json it prints one object.",
		Example: "  windkraft status\n  windkraft status --output json",
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return a.status(cmd.Context()) },
	}
}

func (a *app) status(ctx context.Context) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	s, err := c.Status(ctx)
	if err != nil {
		return err
	}
	if a.output == "json" {
		return a.json(s)
	}
	w := a.stdout
	if s.Instance != nil {
		_, _ = fmt.Fprintf(w, "%s  %s\n\n", oneLine(s.Instance.Label), c.Server())
	}
	if s.Blockers != nil && len(*s.Blockers) > 0 {
		_, _ = fmt.Fprintf(w, "Runs are blocked: %d\n", len(*s.Blockers))
		for _, b := range *s.Blockers {
			_, _ = fmt.Fprintf(w, "  %s\n", oneLine(blockerText(b)))
		}
		_, _ = fmt.Fprintln(w)
	}
	if s.Orchestrator != nil {
		_, _ = fmt.Fprintf(w, "The orchestrator %s\n\n", cli.NotReactingText(*s.Orchestrator))
	}
	_, _ = fmt.Fprintf(w, "Needs you: %d\n", s.NeedsYou.Total)
	proposals := false
	for _, i := range s.NeedsYou.Items {
		if p := i.Proposal; p != nil {
			proposals = true
			task := "(no task)"
			if i.Number > 0 {
				task = fmt.Sprintf("#%d  %s  %s", i.Number, oneLine(i.Project), oneLine(i.Title))
			}
			_, _ = fmt.Fprintf(w, "  proposal %s  %s: %s  %s\n", p.ID, oneLine(p.Operation), oneLine(p.Reason), task)
			continue
		}
		reason := i.Reason
		if i.HumanKind != "" {
			reason += "/" + i.HumanKind
		}
		if i.PersonReason != nil {
			reason += " (" + string(*i.PersonReason) + ")"
		}
		if i.NoReactionSince != nil {
			reason += " since " + i.NoReactionSince.UTC().Format(time.RFC3339)
		}
		if i.PassedOnReason != nil {
			reason += ": " + *i.PassedOnReason
		}
		if i.OpenProposals > 0 {
			proposals = true
			reason += fmt.Sprintf(" [%d proposed by the orchestrator]", i.OpenProposals)
		}
		if i.Hold != nil {
			reason += " [" + cli.HoldText(*i.Hold) + "]"
		}
		number, project := "-", i.Project
		if i.Number > 0 {
			number = "#" + strconv.Itoa(i.Number)
		} else {
			project = "-"
		}
		_, _ = fmt.Fprintf(w, "  %s  %s  %s  %s\n", number, oneLine(project), oneLine(reason), oneLine(i.Title))
	}
	if proposals {
		_, _ = fmt.Fprintf(w, "  %s\n", cli.ProposalNote)
	}
	if s.NeedsYou.Total > len(s.NeedsYou.Items) {
		_, _ = fmt.Fprintf(w, "  … %d more: windkraft tasks list --attention person\n", s.NeedsYou.Total-len(s.NeedsYou.Items))
	}
	slots := ""
	if s.WaitingForSlot > 0 {
		slots = fmt.Sprintf(" (%d waiting for a slot)", s.WaitingForSlot)
	}
	_, _ = fmt.Fprintf(w, "\nRunning: %d%s\n", s.Running, slots)
	_, _ = fmt.Fprintf(w, "\nFinished, not seen: %d\n", s.DoneUnseen.Total)
	for _, i := range s.DoneUnseen.Items {
		_, _ = fmt.Fprintf(w, "  #%d  %s  %s\n", i.Number, oneLine(i.Project), oneLine(i.Title))
	}
	more := ""
	if len(s.Initiatives) >= 20 {
		more = " or more"
	}
	_, _ = fmt.Fprintf(w, "\nInitiatives open: %d%s\n", len(s.Initiatives), more)
	for _, i := range s.Initiatives {
		_, _ = fmt.Fprintf(w, "  #%d  %s  %s  %s\n", i.Number, i.State, versions(i.CurrentVersion, i.ApprovedVersion), oneLine(i.Title))
	}
	return nil
}

// blockerText is one entry of what blocks runs: what is wrong and what to do.
func blockerText(b gen.RunBlocker) string {
	var account, runner, version, agentType string
	if b.Account != nil {
		account = *b.Account
	}
	if b.RunnerName != nil {
		runner = *b.RunnerName
	}
	if b.Version != nil && *b.Version != "" {
		version = " (version " + *b.Version + ")"
	}
	if b.AgentType != nil {
		agentType = string(*b.AgentType)
	}
	switch b.Kind {
	case gen.RunBlockerKindBillingUnknown:
		return fmt.Sprintf("Account %s has unknown billing. Set its billing in Providers.", account)
	case gen.RunBlockerKindApiWithoutBudget:
		return fmt.Sprintf("Account %s is billed by API and has no budget. Set a daily or monthly budget in Settings.", account)
	case gen.RunBlockerKindCapacityWithoutAccount:
		return fmt.Sprintf("Runner %s has no account for %s. Put an account on it in Providers.", runner, agentType)
	case gen.RunBlockerKindRunnerNotReady:
		if b.NotReady != nil {
			return fmt.Sprintf("Runner %s is not ready: %s %s", runner, cli.NotReadyAdvice(b.NotReady.Cause), b.NotReady.Reason)
		}
	case gen.RunBlockerKindRunnerOutdated:
		return fmt.Sprintf("Runner %s%s is older than the server. Install the runner of the release of the server.", runner, version)
	}
	// A kind of a newer server.
	return strings.TrimSpace(fmt.Sprintf("%s %s%s", b.Kind, account, runner))
}
