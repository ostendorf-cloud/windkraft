// SPDX-License-Identifier: Elastic-2.0

// Command windkraft is the command line tool of windkraft. It lists projects
// and creates, lists, shows and steers tasks with a personal
// API token, so a person or an AI client can steer windkraft from a terminal.
// `windkraft mcp` serves the same operations as an MCP server over stdio.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// Set at build time: -ldflags "-X main.version=1.2.3 -X main.revision=<commit>".
var (
	version  = "dev"
	revision = "unknown"
)

// Exit codes: 1 for a failed call, 2 for a wrong use.
const (
	exitFailed = 1
	exitUsage  = 2
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := execute(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr, os.LookupEnv)
	stop()
	os.Exit(code)
}

// usageError marks a mistake of the person who runs the command.
type usageError struct{ error }

func usagef(format string, args ...any) error { return usageError{fmt.Errorf(format, args...)} }

func execute(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, lookup cli.Lookup) int {
	a := &app{stdin: stdin, stdout: stdout, stderr: stderr, lookup: lookup, startSender: cli.StartDetached}
	return a.run(ctx, args)
}

func (a *app) run(ctx context.Context, args []string) int {
	stdout, stderr := a.stdout, a.stderr
	root := a.command() //nolint:contextcheck // The commands take the context of cobra, which ExecuteContext sets.
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SilenceUsage = true
	root.SilenceErrors = true
	// A wrong flag is a mistake of use too.
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageError{err} })
	if err := root.ExecuteContext(ctx); err != nil {
		var proposed *cli.ProposedError
		if errors.As(err, &proposed) {
			if err := a.proposed(proposed.Entry); err != nil {
				_, _ = fmt.Fprintln(stderr, "error:", safeBlock(err.Error()))
				return exitFailed
			}
			return 0
		}
		_, _ = fmt.Fprintln(stderr, "error:", safeBlock(err.Error()))
		var u usageError
		if errors.As(err, &u) || errors.Is(err, cli.ErrReasonRequired) || errors.Is(err, cli.ErrReasonInvalid) || strings.HasPrefix(err.Error(), "unknown command") {
			return exitUsage
		}
		return exitFailed
	}
	return 0
}

type app struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	lookup         cli.Lookup

	flags  cli.Sources
	output string
	reason string
	// messageID names the message of a person that a change answers.
	messageID string
	// startSender starts the process that reports the usage of sessions. A test
	// replaces it.
	startSender func(program string, args ...string) error
	// terminal says whether the standard input is a terminal. Nil looks.
	terminal *bool
}

func (a *app) command() *cobra.Command {
	root := &cobra.Command{
		Use:     "windkraft",
		Short:   "The command line tool of Windkraft",
		Long:    "windkraft lists, shows, creates and changes projects, orders them in priority groups, and creates, lists, shows and steers tasks of a Windkraft server with a personal API token. A token can be read only or limited to creating tasks. The server and the token come from flags, from the environment or from the current context, which context create sets up. The token never comes from the command line. tasks similar lists the open tasks with a similar title, so that a task is not filed twice. decisions lists, searches and shows the decision records of the repositories, and projects concept shows the concept of a project.\nSteering means to answer the questions of agents, approve or reject plans, comment, move, rebind, retry, hold, cancel, reopen, update, park and start, and to list the finished tasks not seen yet and acknowledge them. send hands one message to Windkraft, which writes it into the conversation. runs lists the runs of agents, shows one, reads what its agent wrote in the terminal and stops it. activity shows what holds the work up: the numbers of today, waiting times, host load, quota and a reading in words. usage shows tokens, estimated cost and budgets, usage external shows the sessions outside Windkraft and sets a computer up to report them, usage series shows the usage over time and tasks usage the usage of a task, and scheduler whether it is paused, its slots and what stops new runs. runners lists and shows runners, switches them on and off, sets their slots, reads their metrics, checks their sign-in, creates one and makes a new token. hosts lists, shows, creates, changes and deletes hosts, pins their host key and runs an operation on a host (check, setup, update, remove) and follows it; the private key and the setup secrets come from files only. rentals rents a server of Hetzner Cloud as a runner for some hours, shows what it costs and ends it. status tells what needs a person, and mcp serves all of it to an AI client. A concept is approved in the web app only.\nWith the token of the orchestrator every change needs --log-reason, and a change that the settings let only a person decide waits as a proposal: the command says so and names the entry of the log. orchestrator show and orchestrator log read what the orchestrator may do and what it did. With that token a session outside Windkraft is the orchestrator: orchestrator wait waits for the next turn and prints its brief, and the other orchestrator commands write into the conversation, save the notes and propose rules.\nThe token comes from " + cli.EnvToken + " or from the file named by --token-file or " + cli.EnvTokenFile + ", never from the command line.",
		Version: version + " (" + revision + ")",
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	root.SetVersionTemplate("windkraft {{.Version}}\n")
	f := root.PersistentFlags()
	f.StringVar(&a.flags.Server, "server", "", "base URL of the server (env "+cli.EnvServer+")")
	f.StringVar(&a.flags.TokenFile, "token-file", "", "file that holds the API token, readable by you only (env "+cli.EnvTokenFile+")")
	f.StringVar(&a.flags.Context, "context", "", "context of the config file to use (env "+cli.EnvContext+")")
	f.StringVar(&a.reason, "log-reason", "", "why you change something, for the log of the orchestrator; required with its token")
	f.StringVar(&a.messageID, "message-id", "", "ID of the message of a person that a change answers, with the token of the orchestrator")
	f.StringVarP(&a.output, "output", "o", "text", "output format: text or json")

	tasks := &cobra.Command{Use: "tasks", Short: "Work with tasks", Args: cobra.NoArgs, RunE: helpRun}
	tasks.AddCommand(a.tasksCreate(), a.tasksSimilar(), a.tasksList(), a.tasksShow(), a.tasksRespond(), a.tasksComment(), a.tasksMove(), a.tasksRebind(), a.tasksPassOn(), a.tasksLevel(), a.tasksHold(), a.tasksEndHold(), a.tasksRetry(), a.tasksCancel(), a.tasksReopen(), a.tasksStartAnyway(), a.tasksUpdate(), a.tasksPark(), a.tasksStart(), a.tasksAcknowledge(), a.tasksDone(), a.tasksTarget(), a.tasksOpinions(), a.tasksAskModels(), a.tasksRounds(), a.tasksUsage())

	root.AddCommand(a.projectsCommand(), a.decisionsCommand(), a.priorityGroupsCommand(), tasks, a.sendCommand(), a.messagesCommand(), a.runsCommand(), a.activityCommand(), a.usageCommand(), a.schedulerCommand(), a.usageReviewsCommand(), a.runnersCommand(), a.providersCommand(), a.workflowsCommand(), a.hostsCommand(), a.rentalsCommand(), a.runnerLoginCommand(), a.releasesCommand(), a.orchestratorCommand(), a.sourcesCommand(), a.incomingCommand(), a.statusCommand(), a.mcpCommand(), a.contextCommand(), &cobra.Command{
		Use:   "version",
		Short: "Print the version and the revision",
		Args:  cobra.NoArgs,
		Run: func(_ *cobra.Command, _ []string) {
			_, _ = fmt.Fprintf(a.stdout, "windkraft %s (%s)\n", version, revision)
		},
	})
	usageArgs(root)
	return root
}

// usageArgs makes the error of every argument check in the tree a usageError.
func usageArgs(cmd *cobra.Command) {
	if check := cmd.Args; check != nil {
		cmd.Args = func(cmd *cobra.Command, args []string) error {
			if err := check(cmd, args); err != nil {
				return usageError{err}
			}
			return nil
		}
	}
	for _, sub := range cmd.Commands() {
		usageArgs(sub)
	}
}

func helpRun(cmd *cobra.Command, _ []string) error { return cmd.Help() }

// client resolves the settings and builds the client. It checks the output
// format first, so a typo fails before a call.
func (a *app) client() (*cli.Client, error) {
	if a.output != "text" && a.output != "json" {
		return nil, usagef("--output is %q: use text or json", a.output)
	}
	cfg, err := cli.Resolve(a.flags, a.lookup)
	if err != nil {
		return nil, usageError{err}
	}
	return cli.NewClient(cfg, "windkraft/"+version).WithReason(a.reason).WithMessage(a.messageID), nil
}

func (a *app) json(v any) error {
	enc := json.NewEncoder(a.stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func (a *app) table() *tabwriter.Writer { return tabwriter.NewWriter(a.stdout, 0, 8, 2, ' ', 0) }

func (a *app) tasksCreate() *cobra.Command {
	var (
		project, title, description, descriptionFile, priority, askLevel, branch string
		release, workflow                                                        string
		backlog                                                                  bool
		blockedBy                                                                []string
	)
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a task",
		Long: "Creates a task in a project and prints its number and ID. It names a likely duplicate, an open task of the project with a similar title.\n" +
			"A create-tasks token accepts only --project, --title, --description, --description-file, --priority and --backlog.\n" +
			"The description is Markdown. --description-file reads it from a file, or from the standard input with -.",
		Example: "  windkraft tasks create --project shop-api --title \"Add cursor pagination\" --description-file plan.md\n" +
			"  echo \"Fix the typo in the readme\" | windkraft tasks create --project shop-api --title \"Typo\" --description-file - --output json",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(project) == "" {
				return usagef("--project is required")
			}
			if strings.TrimSpace(title) == "" {
				return usagef("--title is required")
			}
			if cmd.Flags().Changed("description") && descriptionFile != "" {
				return usagef("use --description or --description-file, not both")
			}
			var prio *gen.Priority
			if priority != "" {
				p, err := cli.ParsePriority(priority)
				if err != nil {
					return usageError{err}
				}
				prio = &p
			}
			var level *gen.AskLevel
			if askLevel != "" {
				l, err := cli.ParseAskLevel(askLevel)
				if err != nil {
					return usageError{err}
				}
				level = &l
			}
			var target *string
			if release != "" {
				v, err := cli.ParseRelease(release)
				if err != nil {
					return usageError{err}
				}
				target = &v
			}
			text, err := a.descriptionText(description, descriptionFile)
			if err != nil {
				return err
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			p, err := c.FindProject(cmd.Context(), project)
			if err != nil {
				return err
			}
			in := gen.TaskCreate{ProjectId: p.Id, Title: strings.TrimSpace(title), Priority: prio, AskLevel: level, TargetRelease: target}
			if b := strings.TrimSpace(branch); b != "" {
				in.Branch = &b
			}
			if text != "" {
				in.Description = &text
			}
			if w := strings.TrimSpace(workflow); w != "" {
				id, err := c.WorkflowID(cmd.Context(), w)
				if err != nil {
					return err
				}
				in.WorkflowId = &id
			}
			if len(blockedBy) > 0 {
				ids, err := c.TaskIDs(cmd.Context(), blockedBy)
				if err != nil {
					return err
				}
				ids = cli.ChangedDependencies(nil, ids, nil)
				in.BlockedBy = &ids
			}
			if backlog {
				state := gen.TaskCreateState("backlog")
				in.State = &state
			}
			task, err := c.CreateTask(cmd.Context(), in)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(task)
			}
			_, _ = fmt.Fprintf(a.stdout, "Created task #%d in %s\n", task.Number, oneLine(p.Name))
			_, _ = fmt.Fprintf(a.stdout, "id:    %s\nstate: %s\n", task.Id, task.State)
			if task.WebUrl != nil {
				_, _ = fmt.Fprintf(a.stdout, "url:   %s\n", oneLine(*task.WebUrl))
			}
			if d := task.LikelyDuplicate; d != nil {
				_, _ = fmt.Fprintf(a.stdout, "Likely duplicate of #%d: %s\n", d.Number, oneLine(d.Title))
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&project, "project", "", "name or ID of the project (required)")
	f.StringVar(&title, "title", "", "title of the task (required)")
	f.StringVar(&description, "description", "", "description in Markdown")
	f.StringVar(&descriptionFile, "description-file", "", "file with the description, or - for the standard input")
	f.StringVar(&priority, "priority", "", "urgent, high, normal or low (the server's default is normal)")
	f.StringVar(&askLevel, "ask-level", "", "everything or owner_decisions: how much the agent asks (the server uses the default of the project)")
	f.StringVar(&branch, "branch", "", "branch of the task as <type>/<slug>, for example feat/cursor-pagination (otherwise the server names it before a push-enabled run)")
	f.StringVar(&release, "release", "", "release the task is planned for: next or a version such as 0.9.0")
	f.StringVar(&workflow, "workflow", "", "name or ID of the workflow of the task, for example Concept (without it the workflow of the project)")
	f.BoolVar(&backlog, "backlog", false, "park the task in the backlog instead of starting it")
	f.StringArrayVar(&blockedBy, "blocked-by", nil, "a task this task waits for, by ID or number (repeatable)")
	return cmd
}

func (a *app) tasksSimilar() *cobra.Command {
	var project string
	var closed bool
	cmd := &cobra.Command{
		Use:   "similar <title>",
		Short: "List open tasks with a similar title",
		Long: "Lists at most 5 open tasks whose title is similar to the one given, the most alike first. Open tasks are new, in the backlog, active or in need of attention.\n" +
			"--closed adds the done and canceled tasks that still take repeats: canceled ones, and done ones that are not released.\n" +
			"Only titles are compared. Without --project it looks in all projects.",
		Example: "  windkraft tasks similar --project shop-api \"Add cursor pagination\"",
		Args:    cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
				return usagef("tasks similar takes one title")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			var projectID *uuid.UUID
			if project != "" {
				p, err := c.FindProject(cmd.Context(), project)
				if err != nil {
					return err
				}
				projectID = &p.Id
			}
			tasks, err := c.SimilarTasks(cmd.Context(), strings.TrimSpace(args[0]), projectID, closed)
			if err != nil {
				return err
			}
			if a.output == "json" {
				if tasks == nil {
					tasks = []gen.SimilarTask{}
				}
				return a.json(tasks)
			}
			if len(tasks) == 0 {
				kind := "open task"
				if closed {
					kind = "task"
				}
				_, _ = fmt.Fprintf(a.stdout, "No %s has a similar title.\n", kind)
				return nil
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "NUMBER\tSTATE\tTITLE")
			for _, t := range tasks {
				_, _ = fmt.Fprintf(w, "#%d\t%s\t%s\n", t.Number, t.State, oneLine(t.Title))
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&closed, "closed", false, "also the closed tasks that take repeats")
	cmd.Flags().StringVar(&project, "project", "", "only tasks of this project, by name or ID")
	return cmd
}

// descriptionText returns the description from the flag or, when a file is
// named, from the file (- is the standard input). It enforces the limit.
func (a *app) descriptionText(description, file string) (string, error) {
	text := description
	if file != "" {
		var err error
		if text, err = a.readText(file, "description", cli.MaxDescription); err != nil {
			return "", err
		}
	}
	if err := cli.CheckLength("description", text, cli.MaxDescription); err != nil {
		return "", usageError{err}
	}
	return text, nil
}

// readText reads a text of at most limit characters from a file, or from the
// standard input for -. what names the text in an error. Trailing line breaks
// are dropped.
func (a *app) readText(path, what string, limit int) (string, error) {
	var r io.Reader
	if path == "-" {
		r = a.stdin
	} else {
		f, err := os.Open(path) //nolint:gosec // The path is the file the person named.
		if err != nil {
			return "", fmt.Errorf("read the %s file: %w", what, err)
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	// Four bytes for a character is the most: read one more than the limit allows.
	data, err := io.ReadAll(io.LimitReader(r, int64(limit)*4+1))
	if err != nil {
		return "", fmt.Errorf("read the %s: %w", what, err)
	}
	return strings.TrimRight(string(data), "\r\n"), nil
}

func (a *app) tasksList() *cobra.Command {
	var (
		project   string
		states    []string
		statuses  []string
		limit     int
		attention string
		release   string
		search    string
	)
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List tasks, newest first, or what waits for a person",
		Long: "Lists tasks, newest first.\n" +
			"With --search it lists the tasks that have every word in their title or description, without regard to case, in every state unless --state narrows them. " +
			"A number such as 42 or #42 also finds that task. The task with the number comes first, then the tasks with all words in the title, then the rest, each group newest first.\n" +
			"With --attention it lists what waits, tasks, open proposals of the orchestrator and caught secrets, across all projects instead: ordered by the priority group of the project and the priority of the task, then the longest waiting first. A caught secret stands with the urgent tasks. The column GROUP is the number of the priority group of the task, - without groups or a task. " +
			"Only a person closes a caught secret, in the web app. With --project, an item without a task is left out.",
		Example: "  windkraft tasks list --project shop-api --state active\n" +
			"  windkraft tasks list --step-status running,checking\n" +
			"  windkraft tasks list --search \"login timeout\"\n" +
			"  windkraft tasks list --attention person",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit < 1 {
				return usagef("--limit is %d: use 1 or more", limit)
			}
			if cmd.Flags().Changed("attention") {
				// A bare flag keeps the original unfiltered inbox.
				if len(args) == 1 && attention == "all" {
					attention = args[0]
				} else if len(args) > 0 {
					return usagef("use one audience")
				}
				if !gen.ListInboxParamsAudience(attention).Valid() {
					return usagef("--attention needs person, orchestrator or all")
				}
				if len(states) > 0 {
					return usagef("--attention cannot be combined with --state")
				}
				if len(statuses) > 0 {
					return usagef("--attention cannot be combined with --step-status")
				}
				if release != "" {
					return usagef("--attention cannot be combined with --release")
				}
				if search != "" {
					return usagef("--attention cannot be combined with --search")
				}
				return a.tasksAttention(cmd.Context(), project, limit, attention)
			}
			if len(args) > 0 {
				return usagef("tasks list takes no arguments")
			}
			filter := cli.TaskFilter{Search: search}
			for _, s := range states {
				state, err := cli.ParseState(s)
				if err != nil {
					return usageError{err}
				}
				filter.States = append(filter.States, state)
			}
			for _, s := range statuses {
				status, err := cli.ParseStepStatus(s)
				if err != nil {
					return usagef("--step-status: %v", err)
				}
				filter.StepStatuses = append(filter.StepStatuses, status)
			}
			if release != "" {
				v, err := cli.ParseRelease(release)
				if err != nil {
					return usageError{err}
				}
				filter.Release = v
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			if project != "" {
				p, err := c.FindProject(cmd.Context(), project)
				if err != nil {
					return err
				}
				filter.ProjectID = &p.Id
			}
			tasks, err := c.ListTasks(cmd.Context(), filter, limit)
			if err != nil {
				return err
			}
			if a.output == "json" {
				if tasks == nil {
					tasks = []gen.TaskSummary{}
				}
				return a.json(tasks)
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "NUMBER\tID\tSTATE\tPRIORITY\tRELEASE\tTITLE")
			for _, t := range tasks {
				_, _ = fmt.Fprintf(w, "#%d\t%s\t%s\t%s\t%s\t%s\n", t.Number, t.Id, t.State, t.Priority, releaseText(t.TargetRelease, t.ReleasedIn), taskTitle(t))
			}
			return w.Flush()
		},
	}
	f := cmd.Flags()
	f.StringVar(&project, "project", "", "only tasks of this project, by name or ID")
	f.StringSliceVar(&states, "state", nil, "only tasks in these states, comma separated: backlog, new, active, needs_attention, done, canceled")
	f.StringSliceVar(&statuses, "step-status", nil, "only active tasks with these step statuses, comma separated: waiting, running, waiting_for_person, checking")
	f.IntVar(&limit, "limit", 50, "most tasks to list")
	f.StringVar(&release, "release", "", "only tasks of this release: next or a version such as 0.9.0")
	f.StringVar(&search, "search", "", "only tasks with these words in the title or description, or with this number")
	f.StringVar(&attention, "attention", "", "list inbox items for person, orchestrator or all")
	f.Lookup("attention").NoOptDefVal = "all"
	return cmd
}

// handoverLines are the rows of the handover record that have a value, as pairs
// of label and text.
type handoverLines struct{ responsibility, links [][2]string }

func handoverRows(h gen.TaskHandover) handoverLines {
	var out handoverLines
	add := func(rows *[][2]string, label, text string) { *rows = append(*rows, [2]string{label, text}) }
	if h.Lease != nil {
		add(&out.responsibility, "lease:", strconv.FormatInt(*h.Lease, 10))
	}
	if s := h.LastStep; s != nil {
		add(&out.responsibility, "last step:", oneLine(s.Name)+", finished "+s.FinishedAt.UTC().Format(time.RFC3339))
	}
	if h.PushedCommit != nil {
		add(&out.responsibility, "pushed commit:", oneLine(*h.PushedCommit))
	}
	if u := h.Usage; u != nil {
		cost := usd(&u.CostUsd)
		if u.CostedRequests < u.Requests {
			cost += " or more"
		}
		if u.EstimatedRequests > 0 {
			cost += ", estimated by Windkraft"
		}
		add(&out.responsibility, "usage:", fmt.Sprintf("%s, run time %s, runs: %d", cost, time.Duration(u.RunSeconds*float64(time.Second)).Round(time.Second), u.Runs))
	}
	if r := h.Rules; r != nil {
		var parts []string
		if r.WorkflowRevision != nil {
			parts = append(parts, fmt.Sprintf("revision %d", *r.WorkflowRevision))
		}
		if r.Release != nil {
			parts = append(parts, "release "+oneLine(*r.Release))
		}
		if len(parts) > 0 {
			add(&out.responsibility, "rules:", strings.Join(parts, ", "))
		}
	}
	if h.ReleaseUrl != nil {
		add(&out.links, "release url:", oneLine(*h.ReleaseUrl))
	}
	if h.DeploymentUrl != nil {
		add(&out.links, "deployment url:", oneLine(*h.DeploymentUrl))
	}
	return out
}

func (a *app) tasksShow() *cobra.Command {
	var comments bool
	cmd := &cobra.Command{
		Use:   "show <id|number>",
		Short: "Show a task by its ID or its number",
		Long: "Shows a task, with the reason it needs attention, the actions valid now and the request of the human step it waits on. A task that is bound to a runner shows its name and whether it is connected.\n" +
			"A number such as 42 or #42 is looked up in the list of tasks, newest first, so an old task is slower to find than its ID.\n" +
			"With --comments the comments follow the description, oldest first. In JSON the output is then {\"task\": …, \"comments\": […]}.",
		Example: "  windkraft tasks show 42\n  windkraft tasks show 42 --comments --output json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			task, err := c.FindTask(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var list []gen.Comment
			if comments {
				if list, err = c.ListComments(cmd.Context(), task.Id); err != nil {
					return err
				}
			}
			if a.output == "json" {
				if !comments {
					return a.json(task)
				}
				if list == nil {
					list = []gen.Comment{}
				}
				return a.json(struct {
					Task     gen.Task      `json:"task"`
					Comments []gen.Comment `json:"comments"`
				}{task, list})
			}
			a.printTask(task, c.RunnerOfTask(cmd.Context(), task))
			if comments {
				a.printComments(list)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&comments, "comments", false, "also load and show the comments")
	return cmd
}

func (a *app) printTask(t gen.Task, runner *cli.TaskRunner) {
	w := a.stdout
	_, _ = fmt.Fprintf(w, "#%d  %s\n", t.Number, oneLine(t.Title))
	w2 := tabwriter.NewWriter(w, 0, 8, 2, ' ', 0)
	row := func(k, v string) { _, _ = fmt.Fprintf(w2, "%s\t%s\n", k, v) }
	row("id:", t.Id.String())
	if t.WebUrl != nil {
		row("url:", oneLine(*t.WebUrl))
	}
	row("project:", t.ProjectId.String())
	row("state:", string(t.State))
	if l := t.LimitsEffective; l != nil && l.UsedTokens != nil && l.Tokens != nil {
		row("weighted tokens:", fmt.Sprintf("%d / %d (0 means off)", *l.UsedTokens, *l.Tokens))
	}
	if t.StepKey != nil {
		step := *t.StepKey
		if t.StepStatus != nil {
			step += " (" + string(*t.StepStatus) + ")"
		}
		row("step:", step)
	}
	if t.RepeatingChecks != nil {
		row("repeating checks:", oneLine(strings.Join(*t.RepeatingChecks, ", ")))
	}
	for _, d := range []struct {
		label string
		tasks []gen.TaskDependency
	}{{"waits for:", t.BlockedBy}, {"before that:", t.BlockedByIndirect}, {"blocks:", t.Blocking}} {
		for i, dep := range d.tasks {
			label := d.label
			if i > 0 {
				label = ""
			}
			row(label, dependencyText(dep))
		}
	}
	if t.DuplicateOf != nil {
		row("duplicate of:", fmt.Sprintf("#%d %s (%s)", t.DuplicateOf.Number, oneLine(t.DuplicateOf.Title), t.DuplicateOf.State))
	}
	if t.ReportCount > 1 {
		numbers := make([]string, 0, len(t.Reports))
		for _, r := range t.Reports {
			numbers = append(numbers, "#"+strconv.Itoa(r.Task.Number))
		}
		row("reported:", fmt.Sprintf("%d times, again by %s", t.ReportCount, strings.Join(numbers, ", ")))
	}
	row("priority:", string(t.Priority))
	if place := placeText(t.Priority, t.PriorityGroup); place != "" {
		row("place:", place)
	}
	if t.TargetRelease != nil || t.ReleasedIn != nil {
		row("release:", releaseText(t.TargetRelease, t.ReleasedIn))
	}
	if runner != nil {
		text := runner.ID.String()
		if runner.Name != "" {
			text = oneLine(runner.Name)
		}
		if runner.Known {
			text = oneLine(runner.Name) + " (" + map[bool]string{true: "connected", false: "not connected"}[runner.Connected] + ")"
		}
		row("runner:", text)
	}
	if t.WaitsForPausedRunner {
		row("waiting for:", "a runner that is paused or outside its hours")
	}
	for _, r := range t.RunnersNotReady {
		row("waiting for:", fmt.Sprintf("runner %s, not ready (%s): %s", oneLine(r.Name), oneLine(string(r.Cause)), oneLine(r.Reason)))
	}
	if t.KeptOnRunnerReason != nil {
		row("kept on runner:", fmt.Sprintf("%s (move it with windkraft tasks rebind %d)", oneLine(*t.KeptOnRunnerReason), t.Number))
	}
	if text := waitingText(t); text != "" {
		row("waiting for:", text)
	}
	handover := handoverRows(t.Handover)
	for _, r := range handover.responsibility {
		row(r[0], r[1])
	}
	row("ask level:", string(t.AskLevel))
	if t.BranchPushed {
		row("branch:", t.Branch)
	} else {
		row("branch:", t.Branch+" (not pushed yet)")
	}
	row("created by:", string(t.CreatedBy))
	row("created:", t.CreatedAt.UTC().Format(time.RFC3339))
	row("updated:", t.UpdatedAt.UTC().Format(time.RFC3339))
	if t.PullRequestUrl != nil {
		row("pull request:", *t.PullRequestUrl)
	}
	for _, r := range handover.links {
		row(r[0], r[1])
	}
	if t.AttentionAudience != nil {
		row("audience:", string(*t.AttentionAudience))
	}
	if t.AttentionLevel != nil {
		row("level:", string(*t.AttentionLevel))
	}
	if t.PersonReason != nil {
		row("needs a person:", string(*t.PersonReason))
	}
	if t.PassedOnReason != nil {
		row("passed on:", oneLine(*t.PassedOnReason))
	}
	if t.NoReactionSince != nil {
		row("no reaction:", "of the orchestrator since "+t.NoReactionSince.UTC().Format(time.RFC3339))
	}
	if t.Hold != nil {
		row("hold:", oneLine(cli.HoldText(*t.Hold)))
	}
	if t.CheckLimitedUntil != nil {
		row("check waits:", "for the API limit of GitHub until "+t.CheckLimitedUntil.UTC().Format(time.RFC3339))
	}
	if t.MergeHeldSince != nil {
		row("merge held:", "since "+t.MergeHeldSince.UTC().Format(time.RFC3339)+", the default branch is red")
	}
	if t.AttentionReason != nil {
		row("attention reason:", oneLine(string(*t.AttentionReason)))
	}
	if t.AttentionDetail != nil && *t.AttentionDetail != "" {
		row("attention:", oneLine(*t.AttentionDetail))
	}
	if len(t.Actions) > 0 {
		actions := make([]string, len(t.Actions))
		for i, act := range t.Actions {
			actions[i] = oneLine(string(act))
		}
		row("actions:", strings.Join(actions, ", "))
	}
	_ = w2.Flush()
	if t.Description != "" {
		_, _ = fmt.Fprintf(w, "\n%s\n", safeBlock(t.Description))
	}
	if t.PendingRequest != nil {
		a.printRequest(*t.PendingRequest)
	}
}

// placeText says where a task stands in the order, for example "group 3, high".
// Without priority groups it is empty.
func placeText(priority gen.Priority, group *gen.PriorityGroupPlace) string {
	switch {
	case group == nil:
		return ""
	case priority == gen.PriorityUrgent:
		return string(priority)
	case group.Name == nil:
		return fmt.Sprintf("group %d (no group of its own), %s", group.Number, priority)
	}
	return fmt.Sprintf("group %d, %s", group.Number, priority)
}

// printRequest prints what the human step of a task asks.
func (a *app) printRequest(r gen.HumanRequest) {
	w := a.stdout
	outcomes := make([]string, len(r.Outcomes))
	for i, o := range r.Outcomes {
		outcomes[i] = oneLine(o)
	}
	_, _ = fmt.Fprintf(w, "\nWaiting for: %s\nrequest: %s\noutcomes: %s\n", oneLine(string(r.Kind)), r.Id, strings.Join(outcomes, ", "))
	if r.Instruction != nil && *r.Instruction != "" {
		_, _ = fmt.Fprintf(w, "\n%s\n", safeBlock(*r.Instruction))
	}
	if r.Questions == nil {
		return
	}
	for _, q := range *r.Questions {
		kind := gen.Text
		if q.Kind != nil {
			kind = *q.Kind
		}
		_, _ = fmt.Fprintf(w, "\n[%s] %s (%s)\n", oneLine(q.Id), oneLine(q.Title), oneLine(string(kind)))
		if q.Body != "" {
			_, _ = fmt.Fprintf(w, "%s\n", safeBlock(q.Body))
		}
		recommended := map[string]bool{}
		if q.RecommendedOptions != nil {
			for _, label := range *q.RecommendedOptions {
				recommended[label] = true
			}
		}
		if q.Options != nil {
			for _, o := range *q.Options {
				mark := " "
				if recommended[o.Label] {
					mark = "*"
				}
				line := fmt.Sprintf("  %s %s", mark, oneLine(o.Label))
				if o.Description != nil && *o.Description != "" {
					line += ": " + oneLine(*o.Description)
				}
				_, _ = fmt.Fprintln(w, line)
			}
		}
		if q.Recommended != nil && *q.Recommended != "" {
			_, _ = fmt.Fprintf(w, "recommended: %s\n", oneLine(*q.Recommended))
		}
	}
}

// printComments prints the comments of a task in the order given.
func (a *app) printComments(list []gen.Comment) {
	if len(list) == 0 {
		return
	}
	_, _ = fmt.Fprintf(a.stdout, "\nComments (%d)\n", len(list))
	for _, c := range list {
		who := string(c.Kind)
		if c.Code != nil && *c.Code == "pre_review_return" {
			who = "automatic pre-review return"
		}
		if c.User != nil {
			who = c.User.GithubLogin
		}
		if c.ByOrchestrator {
			who = "orchestrator"
		}
		if c.StepName != nil && *c.StepName != "" {
			who += ", " + *c.StepName
		}
		if c.Outcome != nil && *c.Outcome != "" {
			who += ", " + *c.Outcome
		}
		_, _ = fmt.Fprintf(a.stdout, "\n%s  %s\n%s\n", c.CreatedAt.UTC().Format(time.RFC3339), oneLine(who), safeBlock(c.Body))
	}
}

// waitingText says why the scheduler found no run for a waiting task. It is empty
// when another row says it already, the cases the task page leaves out too.
func waitingText(t gen.Task) string {
	if t.WaitingReason == nil || *t.WaitingReason == "dependency" ||
		t.WaitsForPausedRunner || t.KeptOnRunnerReason != nil || len(t.RunnersNotReady) > 0 {
		return ""
	}
	on := ""
	if t.RunnerName != nil {
		on = " on " + oneLine(*t.RunnerName)
	}
	if *t.WaitingReason != "no_slot" {
		return oneLine(*t.WaitingReason) + on
	}
	text := "a free slot" + on
	if t.WaitsWithUnpushedWork {
		text += " (stays: the last run may have left work that is not pushed)"
	}
	return text
}

// steers reports whether a character could drive the terminal or change the
// order in which a text shows: a control character or a Unicode format
// character such as U+202E.
func steers(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }

// oneLine keeps a title or a name from breaking a table or the terminal: a
// control character, a newline included, becomes a space, and a format
// character goes.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r):
			return ' '
		case steers(r):
			return -1
		}
		return r
	}, s)
}

// safeBlock keeps a text of several lines but drops the characters that steer
// the terminal. A tab and a line break stay.
func safeBlock(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && steers(r) {
			return -1
		}
		return r
	}, s)
}
