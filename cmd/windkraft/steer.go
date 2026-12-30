// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// printResult prints the task after a command that changed it: its JSON, or a
// line that names the task, then its state and step.
func (a *app) printResult(verb string, t gen.Task) error {
	if a.output == "json" {
		return a.json(t)
	}
	_, _ = fmt.Fprintf(a.stdout, "%s task #%d\n", verb, t.Number)
	a.printPosition(t)
	return nil
}

func (a *app) printPosition(t gen.Task) {
	_, _ = fmt.Fprintf(a.stdout, "state: %s\n", t.State)
	if t.StepKey != nil {
		step := *t.StepKey
		if t.StepStatus != nil {
			step += " (" + string(*t.StepStatus) + ")"
		}
		_, _ = fmt.Fprintf(a.stdout, "step:  %s\n", oneLine(step))
	}
}

// --- tasks list --attention ---

// tasksAttention lists the waiting tasks, open proposals and caught secrets
// across all projects.
func (a *app) tasksAttention(ctx context.Context, project string, limit int, audience string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	fetch := limit
	var pid uuid.UUID
	if project != "" {
		p, err := c.FindProject(ctx, project)
		if err != nil {
			return err
		}
		pid = p.Id
		// The limit applies after the filter, so read the whole inbox.
		fetch = math.MaxInt
	}
	items, err := c.ListInbox(ctx, fetch, audience)
	if err != nil {
		return err
	}
	if pid != uuid.Nil {
		items = slices.DeleteFunc(items, func(i gen.InboxItem) bool { return !cli.InProject(i, pid) })
	}
	if len(items) > limit {
		items = items[:limit]
	}
	if a.output == "json" {
		if items == nil {
			items = []gen.InboxItem{}
		}
		return a.json(items)
	}
	w := a.table()
	_, _ = fmt.Fprintln(w, "NUMBER\tID\tPROJECT\tPRIORITY\tGROUP\tAUDIENCE\tLEVEL\tREASON\tWAITING\tTITLE")
	proposals := false
	for _, i := range items {
		number, id, project, priority, group, title := "-", i.Id.String(), "-", string(gen.PriorityNormal), "-", ""
		if t := i.Task; t != nil {
			number, priority, title = fmt.Sprintf("#%d", t.Number), string(t.Priority), t.Title
			if g := t.PriorityGroup; g != nil {
				group = strconv.Itoa(g.Number)
			}
			// A server without caught secrets and proposals sends no ID of the item.
			if i.Id == uuid.Nil {
				id = t.Id.String()
			}
		}
		if i.ProjectName != nil {
			project = *i.ProjectName
		}
		if p := i.Proposal; p != nil {
			title = strings.TrimSpace(title + " (" + p.Reason + ")")
		} else if t := i.Task; t != nil && t.Hold != nil {
			title += " [" + cli.HoldText(*t.Hold) + "]"
		}
		if i.Secret != nil {
			// A caught secret ranks as urgent, whatever its task has.
			priority, group, title = string(gen.PriorityUrgent), "-", cli.SecretText(*i.Secret)
		}
		proposals = proposals || i.Proposal != nil || i.OpenProposals > 0
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", number, id, oneLine(project), priority, group, i.Audience, oneLine(string(i.Level)),
			inboxReason(i), i.WaitingSince.UTC().Format(time.RFC3339), oneLine(title))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if proposals {
		_, _ = fmt.Fprintln(a.stdout, cli.ProposalNote)
	}
	return nil
}

// inboxReason says why an item waits, and in brackets why it needs a person or
// how many proposals it stands for.
func inboxReason(i gen.InboxItem) string {
	out := oneLine(string(i.Reason))
	switch {
	case i.Proposal != nil:
		return out + "/" + oneLine(i.Proposal.Operation)
	case i.Secret != nil:
		return out + "/" + oneLine(string(i.Secret.Source))
	case i.Reason == gen.InboxReasonHumanStep && i.HumanKind != nil:
		out += "/" + oneLine(string(*i.HumanKind))
	case i.Reason == gen.InboxReasonNeedsAttention && i.Task != nil && i.Task.AttentionReason != nil:
		out += "/" + oneLine(string(*i.Task.AttentionReason))
	}
	if t := i.Task; t != nil && t.PersonReason != nil {
		out += " (" + oneLine(string(*t.PersonReason)) + ")"
		if t.PassedOnReason != nil {
			out += ": " + oneLine(*t.PassedOnReason)
		}
	}
	if i.OpenProposals > 0 {
		out += fmt.Sprintf(" [%d proposed]", i.OpenProposals)
	}
	return out
}

// --- tasks respond ---

const respondAgainHint = "hint: the step changed; run `windkraft tasks show` again"

// respondFlags are the flags of tasks respond, with the files already read.
type respondFlags struct {
	// CancelReason is why a reject that cancels the task does so.
	CancelReason string
	Outcome      string
	Approve      bool
	Reject       bool
	Comment      string
	CommentSet   bool // --comment or --comment-file was given
	// Request is the ID of the request the person read, when --request was given.
	Request    string
	RequestSet bool
	Answers    []string
	Selects    []string
	// SelectNone holds the IDs of the questions of --select-none.
	SelectNone []string
	// FileAnswers holds the answers of --answers-file, when it was given.
	FileAnswers []gen.Answer
	HaveFile    bool
}

// check finds the mistakes that need no request.
func (f respondFlags) check() error {
	n := 0
	for _, set := range []bool{f.Outcome != "", f.Approve, f.Reject} {
		if set {
			n++
		}
	}
	if n > 1 {
		return usagef("use only one of --outcome, --approve and --reject")
	}
	if err := cli.CheckLength("comment", f.Comment, cli.MaxComment); err != nil {
		return usageError{err}
	}
	if f.HaveFile && (len(f.Answers) > 0 || len(f.Selects) > 0 || len(f.SelectNone) > 0) {
		return usagef("use --answers-file or --answer, --select and --select-none, not both")
	}
	for _, id := range f.SelectNone {
		if strings.TrimSpace(id) == "" {
			return usagef("--select-none needs a question ID")
		}
	}
	if f.RequestSet {
		if _, err := uuid.Parse(f.Request); err != nil {
			return usagef("--request is not the ID of a request: %q", oneLine(f.Request))
		}
	}
	return nil
}

// buildResponse turns the flags and the request that waits into the answer to
// send. It checks the use of the flags and the outcome, never the content of
// the answers: the server does that.
func buildResponse(f respondFlags, req gen.HumanRequest) (gen.HumanResponse, error) {
	if err := f.check(); err != nil {
		return gen.HumanResponse{}, err
	}
	// Checked before the outcome: the request that waits now may have others.
	if f.RequestSet && uuid.MustParse(f.Request) != req.Id {
		return gen.HumanResponse{}, fmt.Errorf("the request changed, nothing was sent; %s", respondAgainHint)
	}
	outcome := f.Outcome
	switch {
	case f.Approve:
		outcome = "approve"
	case f.Reject:
		outcome = "reject"
	}
	if outcome == "" {
		if req.Kind != gen.Answers || len(req.Outcomes) != 1 {
			return gen.HumanResponse{}, usagef("say the outcome with --outcome, --approve or --reject: the valid outcomes are %s", strings.Join(req.Outcomes, ", "))
		}
		outcome = req.Outcomes[0]
	}
	if !slices.Contains(req.Outcomes, outcome) {
		return gen.HumanResponse{}, usagef("the outcome %q is not valid for this request: the valid outcomes are %s", oneLine(outcome), strings.Join(req.Outcomes, ", "))
	}
	out := gen.HumanResponse{RequestId: req.Id, Outcome: outcome}
	reason, err := cli.ParseCancelReason(f.CancelReason)
	if err != nil {
		return gen.HumanResponse{}, usageError{err}
	}
	out.CancelReason = reason
	if f.CommentSet && f.Comment != "" {
		comment := f.Comment
		out.Comment = &comment
	}
	answers := f.FileAnswers
	if !f.HaveFile {
		var err error
		if answers, err = mergeAnswers(f.Answers, f.Selects, f.SelectNone); err != nil {
			return gen.HumanResponse{}, err
		}
	}
	if len(answers) > 0 {
		out.Answers = &answers
	}
	return out, nil
}

// mergeAnswers builds one Answer per question ID, in the order the IDs first
// appear: --answer sets the text, --select adds a label and --select-none chooses
// none of the options.
func mergeAnswers(texts, selects, none []string) ([]gen.Answer, error) {
	var out []gen.Answer
	index := map[string]int{}
	slot := func(id string) *gen.Answer {
		i, ok := index[id]
		if !ok {
			i = len(out)
			index[id] = i
			out = append(out, gen.Answer{QuestionId: id})
		}
		return &out[i]
	}
	// Both flags are in the order given, each in its own list. The order of
	// the questions follows the first use: --answer, --select, --select-none.
	for _, v := range texts {
		id, value, err := splitPair("--answer", v)
		if err != nil {
			return nil, err
		}
		slot(id).Answer = &value
	}
	for _, v := range selects {
		id, label, err := splitPair("--select", v)
		if err != nil {
			return nil, err
		}
		a := slot(id)
		sel := append(derefStrings(a.Selected), label)
		a.Selected = &sel
	}
	for _, v := range none {
		yes := true
		slot(strings.TrimSpace(v)).NoneSelected = &yes
	}
	return out, nil
}

func derefStrings(p *[]string) []string {
	if p == nil {
		return nil
	}
	return *p
}

func splitPair(flag, v string) (id, value string, err error) {
	id, value, ok := strings.Cut(v, "=")
	id = strings.TrimSpace(id)
	if !ok || id == "" {
		return "", "", usagef("%s is %q: use <question id>=<value>", flag, oneLine(v))
	}
	return id, value, nil
}

func (a *app) tasksRespond() *cobra.Command {
	var (
		f                        respondFlags
		commentFile, answersFile string
		comment                  string
	)
	cmd := &cobra.Command{
		Use:   "respond <id|number>",
		Short: "Answer the human step a task waits on",
		Long: "Answers the human step that waits now: approves or rejects a plan, or answers the questions of an agent.\n" +
			"The command reads the task first and sends the ID of its request, so an answer to a step that has changed is refused with a conflict.\n" +
			"With --request the answer counts only for the request you read with tasks show: when the step or the text of an approval changed since, nothing is answered.\n" +
			"Say the outcome with --outcome, --approve or --reject. A request of the kind answers with one outcome needs none.\n" +
			"--answer, --select and --select-none build the answers; --select-none chooses none of the options of a multiple question. --answers-file takes a JSON array of the answers as the API has them. - reads the standard input, once only.\n" +
			"The server checks the content of the answers, for example that a required question is answered.\n" +
			"A concept is approved in the web app: the server refuses a token on a step only a person approves.",
		Example: "  windkraft tasks respond 42 --approve\n" +
			"  windkraft tasks respond 42 --approve --request 01990000-0000-7000-8000-000000000000\n" +
			"  windkraft tasks respond 42 --reject --comment \"The plan misses the migration\"\n" +
			"  windkraft tasks respond 42 --answer q1=\"Use a cursor\" --select q2=Cursor --comment-file note.md\n" +
			"  windkraft tasks respond 42 --select-none q2 --answer q2=\"Keep it as it is\"\n" +
			"  windkraft tasks respond 42 --answers-file answers.json",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			hasComment := cmd.Flags().Changed("comment")
			if hasComment && commentFile != "" {
				return usagef("use --comment or --comment-file, not both")
			}
			if commentFile == "-" && answersFile == "-" {
				return usagef("--comment-file and --answers-file cannot both read the standard input")
			}
			f.Comment, f.CommentSet = comment, hasComment
			f.RequestSet = cmd.Flags().Changed("request")
			if commentFile != "" {
				text, err := a.readText(commentFile, "comment", cli.MaxComment)
				if err != nil {
					return err
				}
				f.Comment, f.CommentSet = text, true
			}
			f.HaveFile = answersFile != ""
			if err := f.check(); err != nil {
				return err
			}
			if _, err := cli.ParseCancelReason(f.CancelReason); err != nil {
				return usageError{err}
			}
			if f.HaveFile {
				raw, err := a.readText(answersFile, "answers", cli.MaxDescription)
				if err != nil {
					return err
				}
				if err := json.Unmarshal([]byte(raw), &f.FileAnswers); err != nil {
					return usagef("--answers-file is not a JSON array of answers: %v", err)
				}
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			task, err := c.FindTask(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if task.PendingRequest == nil {
				return fmt.Errorf("task #%d waits for no answer", task.Number)
			}
			in, err := buildResponse(f, *task.PendingRequest)
			if err != nil {
				return err
			}
			out, err := c.RespondToTask(cmd.Context(), task.Id, in)
			if err != nil {
				var p *cli.ProblemError
				if errors.As(err, &p) && p.Code == gen.Conflict {
					return fmt.Errorf("%w; %s", err, respondAgainHint)
				}
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			_, _ = fmt.Fprintf(a.stdout, "Answered task #%d: %s\n", out.Number, oneLine(in.Outcome))
			a.printPosition(out)
			return nil
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.Request, "request", "", "answer only this request, as `tasks show` printed it")
	fl.StringVar(&f.Outcome, "outcome", "", "the outcome, one of the outcomes of the request")
	fl.BoolVar(&f.Approve, "approve", false, "short for --outcome approve")
	fl.BoolVar(&f.Reject, "reject", false, "short for --outcome reject (the server requires a comment)")
	fl.StringVar(&f.CancelReason, "cancel-reason", "", "why the task is not needed, for an outcome that cancels it: duplicate or not-wanted")
	fl.StringVar(&comment, "comment", "", "the comment, up to 20000 characters")
	fl.StringVar(&commentFile, "comment-file", "", "file with the comment, or - for the standard input")
	fl.StringArrayVar(&f.Answers, "answer", nil, "a text answer or a note: <question id>=<text>, repeatable")
	fl.StringArrayVar(&f.Selects, "select", nil, "selects an option: <question id>=<label>, repeat it for a multiple question")
	fl.StringArrayVar(&f.SelectNone, "select-none", nil, "chooses none of the options of a multiple question: <question id>, repeatable")
	fl.StringVar(&answersFile, "answers-file", "", "file with a JSON array of answers (question_id, answer, selected, none_selected), or - for the standard input")
	return cmd
}

// --- tasks comment ---

func (a *app) tasksComment() *cobra.Command {
	var body, bodyFile string
	cmd := &cobra.Command{
		Use:     "comment <id|number>",
		Short:   "Write a comment on a task",
		Long:    "Writes a comment on a task. The text is Markdown, 1 to 20000 characters. --body-file reads it from a file, or from the standard input with -.",
		Example: "  windkraft tasks comment 42 --body \"Please also cover the error case\"\n  echo \"Looks good\" | windkraft tasks comment 42 --body-file -",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			hasBody := cmd.Flags().Changed("body")
			if hasBody == (bodyFile != "") {
				return usagef("use exactly one of --body and --body-file")
			}
			text := body
			if bodyFile != "" {
				var err error
				if text, err = a.readText(bodyFile, "comment", cli.MaxComment); err != nil {
					return err
				}
			}
			text = strings.TrimSpace(text)
			if text == "" {
				return usagef("the comment is empty")
			}
			if err := cli.CheckLength("comment", text, cli.MaxComment); err != nil {
				return usageError{err}
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			task, err := c.FindTask(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			comment, err := c.CreateComment(cmd.Context(), task.Id, text)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(comment)
			}
			_, _ = fmt.Fprintf(a.stdout, "Commented on task #%d\ncomment: %s\n", task.Number, comment.Id)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&body, "body", "", "the comment in Markdown")
	f.StringVar(&bodyFile, "body-file", "", "file with the comment, or - for the standard input")
	return cmd
}

// --- tasks move, retry, cancel ---

func (a *app) tasksMove() *cobra.Command {
	var step string
	cmd := &cobra.Command{
		Use:     "move <id|number> --step <key>",
		Short:   "Move a task that needs attention to a step",
		Long:    "Moves a task in the state needs_attention to a step of its workflow. The server refuses a move in any other state.",
		Example: "  windkraft tasks move 42 --step implement",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			step = strings.TrimSpace(step)
			if step == "" {
				return usagef("--step is required")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			task, err := c.FindTask(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			out, err := c.MoveTask(cmd.Context(), task.Id, step)
			if err != nil {
				return err
			}
			return a.printResult("Moved", out)
		},
	}
	cmd.Flags().StringVar(&step, "step", "", "the key of the step (required)")
	return cmd
}

func (a *app) tasksRebind() *cobra.Command {
	var runner string
	cmd := &cobra.Command{
		Use:   "rebind <id|number> [--runner <id|name>]",
		Short: "Move a task to another runner",
		Long: "Binds a task in the state needs_attention, or one that waits for its runner that is paused or outside its hours, to another runner, as Move to another runner does in the web app. " +
			"The same goes for a task kept on a runner without read access that did not start its run: tasks show names it in the row kept on runner. " +
			"The runner is an ID or the name of a runner. Without --runner the scheduler chooses a runner when the task enters its next step. " +
			"Commits of the last run that were not pushed are lost. The server refuses a rebind of any other task.",
		Example: "  windkraft tasks rebind 42\n  windkraft tasks rebind 42 --runner workstation",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			runner = strings.TrimSpace(runner)
			if cmd.Flags().Changed("runner") && runner == "" {
				return usagef("--runner is empty")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			var runnerID *uuid.UUID
			if runner != "" {
				id, err := c.RunnerID(cmd.Context(), runner)
				if err != nil {
					return err
				}
				runnerID = &id
			}
			return a.change(cmd.Context(), args[0], "Rebound", func(c *cli.Client, ctx context.Context, id uuid.UUID) (gen.Task, error) {
				return c.RebindTask(ctx, id, runnerID)
			})
		},
	}
	cmd.Flags().StringVar(&runner, "runner", "", "the ID or the name of the runner; without it the scheduler chooses")
	return cmd
}

func (a *app) tasksPassOn() *cobra.Command {
	var reason, level string
	cmd := &cobra.Command{
		Use:   "pass-on <id|number> --reason <text> [--level normal|important|urgent]",
		Short: "Pass an item of the orchestrator to a person",
		Long: "Passes an item that waits with the orchestrator to a person. --level says how urgent it is, only with the token of the orchestrator. " +
			"Without it the item is normal and the person gets no push. The rules of tasks level apply: a refused level does not pass the item on.",
		Example: "  windkraft tasks pass-on 42 --reason \"Pick the database\" --level important",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			reason = strings.TrimSpace(reason)
			if reason == "" {
				return usagef("--reason is required")
			}
			var parsed gen.NotificationLevel
			if cmd.Flags().Changed("level") {
				var err error
				if parsed, err = cli.ParseLevel(level); err != nil {
					return usagef("--level: %v", err)
				}
			}
			// The text passed on says why, so nobody has to write it twice.
			if strings.TrimSpace(a.reason) == "" {
				a.reason = cli.PassOnLogReason(reason)
			}
			return a.change(cmd.Context(), args[0], "Passed on", func(c *cli.Client, ctx context.Context, id uuid.UUID) (gen.Task, error) {
				return c.PassOnTask(ctx, id, reason, parsed)
			})
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "what the person needs to decide or do")
	cmd.Flags().StringVar(&level, "level", "", "how urgent it is: normal, important or urgent")
	return cmd
}

func (a *app) tasksHold() *cobra.Command {
	var reason, until string
	cmd := &cobra.Command{
		Use:     "hold <id|number> --reason <text> [--until <id|number>]",
		Short:   "Hold an item that waits on purpose, or a task in the backlog, with a reason",
		Long:    "Marks a waiting task of one of the two lists, or a task in the backlog, as held. A waiting task keeps its place and nothing stops: a dependency does that. A held item of the orchestrator does not go to a person for a missing reaction. While a person holds a task in the backlog, the orchestrator does not start it. The hold ends by itself when the task of --until is done or canceled, when the item ends or is passed on, and when the task leaves the backlog.",
		Example: `  windkraft tasks hold 42 --reason "Waits for the release of the library." --until 41`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			reason = strings.TrimSpace(reason)
			if reason == "" {
				return usagef("--reason is required")
			}
			// The reason of the hold says why, so nobody has to write it twice.
			if strings.TrimSpace(a.reason) == "" {
				a.reason = cli.PassOnLogReason(reason)
			}
			var untilID *uuid.UUID
			if cmd.Flags().Changed("until") {
				c, err := a.client()
				if err != nil {
					return err
				}
				awaited, err := c.FindTask(cmd.Context(), until)
				if err != nil {
					return err
				}
				untilID = &awaited.Id
			}
			return a.change(cmd.Context(), args[0], "Held", func(c *cli.Client, ctx context.Context, id uuid.UUID) (gen.Task, error) {
				return c.HoldTask(ctx, id, reason, untilID)
			})
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "why the item waits, up to 500 characters")
	cmd.Flags().StringVar(&until, "until", "", "the ID or the number of a task the item waits for")
	return cmd
}

func (a *app) tasksEndHold() *cobra.Command {
	return &cobra.Command{
		Use:     "end-hold <id|number>",
		Short:   "End the hold of a task",
		Long:    "Ends the hold of a task. The token of the orchestrator cannot end a hold that a person set.",
		Example: "  windkraft tasks end-hold 42",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.change(cmd.Context(), args[0], "Hold ended of", (*cli.Client).EndTaskHold)
		},
	}
}

func (a *app) tasksLevel() *cobra.Command {
	return &cobra.Command{
		Use:   "level <id|number> <normal|important|urgent> --log-reason <text>",
		Short: "Say how urgent an item is that waits for a person",
		Long: "Sets the level of an item that waits for a person. Only the token of the orchestrator may. " +
			"normal sends no push, important one after 2 minutes unless the item is answered by then, urgent one at once, also in quiet hours. " +
			"Another level sends one new notification, the same level again changes nothing. A level has no way back.\n" +
			"urgent needs one of these: 3 open tasks wait for the task, directly or indirectly; the task or one that waits for it has a target release; " +
			"it has a caught secret that nobody closed. At most 3 urgent notifications go out in 24 hours. A refusal names the reason.",
		Example: "  windkraft tasks level 42 important --log-reason \"Three tasks wait for the answer\"",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			level, err := cli.ParseLevel(args[1])
			if err != nil {
				return usagef("%v", err)
			}
			return a.change(cmd.Context(), args[0], "Level set", func(c *cli.Client, ctx context.Context, id uuid.UUID) (gen.Task, error) {
				return c.SetTaskLevel(ctx, id, level)
			})
		},
	}
}

func (a *app) tasksRetry() *cobra.Command {
	return &cobra.Command{
		Use:     "retry <id|number>",
		Short:   "Run the step of a task that needs attention again",
		Example: "  windkraft tasks retry 42",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.change(cmd.Context(), args[0], "Retried", (*cli.Client).RetryTask)
		},
	}
}

func (a *app) tasksCancel() *cobra.Command {
	var why string
	cmd := &cobra.Command{
		Use:   "cancel <id|number>",
		Short: "Cancel a task",
		Long: "Cancels a task. The command asks no question, because it runs unattended: name the right task. " +
			"--reason says why the task is not needed. `runs statistics` counts the reasons of tasks that agents filed. " +
			"The token of the orchestrator cannot cancel a task that a person holds.",
		Example: "  windkraft tasks cancel 42\n  windkraft tasks cancel 43 --reason duplicate",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			reason, err := cli.ParseCancelReason(why)
			if err != nil {
				return usageError{err}
			}
			return a.change(cmd.Context(), args[0], "Canceled", func(c *cli.Client, ctx context.Context, id uuid.UUID) (gen.Task, error) {
				return c.CancelTaskWithReason(ctx, id, reason)
			})
		},
	}
	cmd.Flags().StringVar(&why, "reason", "", "why the task is not needed: duplicate or not-wanted")
	return cmd
}

func (a *app) tasksReopen() *cobra.Command {
	return &cobra.Command{
		Use:   "reopen <id|number>",
		Short: "Reopen a canceled task",
		Long: "Starts a canceled task again. A task of an agent waits for the triage approval, a task of a person goes to the backlog. " +
			"A duplicate loses its link to the original.",
		Example: "  windkraft tasks reopen 42",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.change(cmd.Context(), args[0], "Reopened", (*cli.Client).ReopenTask)
		},
	}
}

// change finds a task and applies a call that needs nothing more.
func (a *app) change(ctx context.Context, ref, verb string, call func(*cli.Client, context.Context, uuid.UUID) (gen.Task, error)) error {
	return a.changeAll(ctx, []string{ref}, verb, func(c *cli.Client, ctx context.Context, id uuid.UUID, _ gen.Task) (gen.Task, error) {
		return call(c, ctx, id)
	})
}

// changeAll finds each task and applies a call to it. A failure on one task
// does not stop the others: it is printed at once and the command fails at the
// end. One ref prints the task as a single JSON object, several refs print an
// array of the tasks that changed.
func (a *app) changeAll(ctx context.Context, refs []string, verb string, call func(*cli.Client, context.Context, uuid.UUID, gen.Task) (gen.Task, error)) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	changed := []gen.Task{}
	failed := 0
	for _, ref := range refs {
		task, err := c.FindTask(ctx, ref)
		if err == nil {
			task, err = call(c, ctx, task.Id, task)
		}
		if err != nil {
			if len(refs) == 1 {
				return err
			}
			failed++
			_, _ = fmt.Fprintf(a.stderr, "error: task %s: %s\n", ref, oneLine(err.Error()))
			continue
		}
		if a.output == "json" {
			changed = append(changed, task)
			continue
		}
		if err := a.printResult(verb, task); err != nil {
			return err
		}
	}
	if a.output == "json" {
		var err error
		if len(refs) == 1 {
			err = a.json(changed[0])
		} else {
			err = a.json(changed)
		}
		if err != nil {
			return err
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d tasks failed", failed, len(refs))
	}
	return nil
}

// --- tasks update, park, start ---

// taskTitle is the title of a task in a table, with what the task waits for.
func taskTitle(t gen.TaskSummary) string {
	title := oneLine(t.Title)
	if waits := cli.WaitsFor(t.State, t.BlockedBy); waits != "" {
		title += " [waits for " + waits + "]"
	}
	return title
}

// dependencyText is one task of a dependency in tasks show.
func dependencyText(d gen.TaskDependency) string {
	notes := []string{string(d.State)}
	if d.CreatedBy == gen.TaskCreatorAgent {
		notes = append(notes, "proposed by an agent")
	}
	if d.Waived {
		notes = append(notes, "started anyway")
	}
	return fmt.Sprintf("#%d %s (%s)", d.Number, oneLine(d.Title), strings.Join(notes, ", "))
}

func (a *app) tasksStartAnyway() *cobra.Command {
	return &cobra.Command{
		Use:   "start-anyway <id|number>...",
		Short: "Start tasks although their dependencies are open",
		Long: "Waives the open dependencies of tasks that wait for them, so they go on. The links stay visible as started anyway.\n" +
			"It is valid while a dependency holds the task before Implement, and for a task that needs attention because a dependency was canceled.",
		Example: "  windkraft tasks start-anyway 42",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.changeAll(cmd.Context(), args, "Started", func(c *cli.Client, ctx context.Context, id uuid.UUID, _ gen.Task) (gen.Task, error) {
				return c.StartTaskAnyway(ctx, id)
			})
		},
	}
}

func (a *app) tasksUpdate() *cobra.Command {
	var tokens string
	var title, description, descriptionFile, priority, branch string
	var blockedBy, unblock []string
	cmd := &cobra.Command{
		Use:   "update <id|number>...",
		Short: "Change the priority, the title, the branch, the description or the dependencies of tasks",
		Long: "Changes the fields of one or more tasks and prints each task after the change.\n" +
			"--priority, --blocked-by and --remove-blocked-by can change several tasks at once. The title, branch and description change one task at a time.\n" +
			"--blocked-by adds a task to wait for and --remove-blocked-by takes one away, both by ID or number.\n" +
			"The description is Markdown. --description-file reads it from a file, or from the standard input with -. --description \"\" clears it.\n" +
			"Finished tasks (done, canceled) cannot change.",
		Example: "  windkraft tasks update 11 12 15 --priority low\n" +
			"  windkraft tasks update 42 --title \"Add cursor pagination\" --description-file plan.md",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			fl := cmd.Flags()
			setTitle, setDescription := fl.Changed("title"), fl.Changed("description") || fl.Changed("description-file")
			setBranch := fl.Changed("branch")
			setPriority := fl.Changed("priority")
			setDependencies := len(blockedBy) > 0 || len(unblock) > 0
			if !setBranch && !setTitle && !setDescription && !setPriority && !setDependencies && tokens == "" {
				return usagef("give --priority, --title, --branch, --description, --description-file, --blocked-by or --remove-blocked-by")
			}
			if (setTitle || setDescription || setBranch) && len(args) > 1 {
				return usagef("--title, --branch and the description change one task at a time")
			}
			if fl.Changed("description-file") && descriptionFile == "" {
				return usagef("--description-file is empty: name a file, or - for the standard input (--description \"\" clears the description)")
			}
			if fl.Changed("description") && fl.Changed("description-file") {
				return usagef("use --description or --description-file, not both")
			}
			var in gen.TaskUpdate
			if setBranch {
				if !wire.NamedTaskBranch(branch) {
					return usagef("--branch needs a name like fix/save-draft")
				}
				in.Branch = &branch
			}
			if setPriority {
				p, err := cli.ParsePriority(priority)
				if err != nil {
					return usageError{err}
				}
				in.Priority = &p
			}
			if setTitle {
				t := strings.TrimSpace(title)
				if t == "" {
					return usagef("--title is empty")
				}
				in.Title = &t
			}
			if setDescription {
				text, err := a.descriptionText(description, descriptionFile)
				if err != nil {
					return err
				}
				in.Description = &text
			}
			var add []uuid.UUID
			if len(blockedBy) > 0 {
				c, err := a.client()
				if err != nil {
					return err
				}
				if add, err = c.TaskIDs(cmd.Context(), blockedBy); err != nil {
					return err
				}
			}
			return a.changeAll(cmd.Context(), args, "Updated", func(c *cli.Client, ctx context.Context, id uuid.UUID, task gen.Task) (gen.Task, error) {
				body := in
				if tokens != "" {
					l, err := cli.TaskTokens(task.Limits, tokens)
					if err != nil {
						return gen.Task{}, err
					}
					body.Limits = l
				}
				if setDependencies {
					if ref := cli.NotLinked(task.BlockedBy, unblock); ref != "" {
						return gen.Task{}, fmt.Errorf("task #%d does not wait for %s", task.Number, oneLine(ref))
					}
					ids := cli.ChangedDependencies(task.BlockedBy, add, unblock)
					body.BlockedBy = &ids
				}
				return c.UpdateTask(ctx, id, body)
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&priority, "priority", "", "urgent, high, normal or low")
	f.StringVar(&tokens, "tokens", "", "weighted tokens per task (number, off or reset)")
	f.StringArrayVar(&blockedBy, "blocked-by", nil, "add a task to wait for, by ID or number (repeatable)")
	f.StringArrayVar(&unblock, "remove-blocked-by", nil, "stop waiting for a task, by ID or number (repeatable)")
	f.StringVar(&branch, "branch", "", "new branch before push, for example fix/save-draft (one task only)")
	f.StringVar(&title, "title", "", "the new title (one task only)")
	f.StringVar(&description, "description", "", "the new description in Markdown (one task only)")
	f.StringVar(&descriptionFile, "description-file", "", "file with the new description, or - for the standard input (one task only)")
	return cmd
}

func (a *app) tasksPark() *cobra.Command {
	return &cobra.Command{
		Use:   "park <id|number>...",
		Short: "Move tasks into the backlog",
		Long: "Moves one or more tasks into the backlog. Parking an active task stops its run; the server remembers its state and step.\n" +
			"The server refuses a task in the backlog and a finished one (done, canceled).\n" +
			"The token of the orchestrator cannot park a task that waits for a person or that a person holds.",
		Example: "  windkraft tasks park 11 12",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.changeAll(cmd.Context(), args, "Parked", func(c *cli.Client, ctx context.Context, id uuid.UUID, _ gen.Task) (gen.Task, error) {
				return c.DeferTask(ctx, id)
			})
		},
	}
}

func (a *app) tasksStart() *cobra.Command {
	return &cobra.Command{
		Use:   "start <id|number>...",
		Short: "Start tasks from the backlog",
		Long: "Takes one or more tasks out of the backlog and puts each back in the state it was parked from (new, needs_attention, or active at its step). A task created in the backlog becomes new. The server refuses a task in any other state.\n" +
			"For the token of the orchestrator, a task that it filed or parked follows the authority key tasks, every other one the key start_others. " +
			"It cannot start a task that a person holds, or one from a source.",
		Example: "  windkraft tasks start 11 12",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.changeAll(cmd.Context(), args, "Started", func(c *cli.Client, ctx context.Context, id uuid.UUID, _ gen.Task) (gen.Task, error) {
				return c.ActivateTask(ctx, id)
			})
		},
	}
}
