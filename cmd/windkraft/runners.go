// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// signInPoll is how often `runners check-sign-in` reads the runner while it waits. A test shortens it.
var signInPoll = time.Second

const raceNote = "The API takes the whole runner, so the command reads it, changes it and writes it back: a change made in the web app at the same moment can be lost."

func (a *app) runnersCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "runners",
		Short: "List, show and change runners, read their metrics, create and delete them",
		Long: "A runner is a host that runs agents. These commands list the runners, show one, pause one (disable) or resume it (enable), set its slots and runner priority, read its metrics, ask it to check its sign-in, create one, make a new token and delete one.\n" +
			"A runner is named by its ID or its name. Starting, following and canceling the sign-in of an agent program in a browser stay in the web app.",
		Args: cobra.NoArgs,
		RunE: helpRun,
	}
	cmd.AddCommand(a.runnersList(), a.runnersShow(), a.runnersSwitch(true), a.runnersSwitch(false), a.runnersSet(), a.runnersMetrics(),
		a.runnersCheckSignIn(), a.runnersCreate(), a.runnersRotateToken(), a.runnersDelete())
	return cmd
}

func (a *app) runnersList() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the runners with their state, slots, accounts and problems",
		Long: "Lists the runners with their ID, name, whether they are enabled, whether they are connected, the state of the box agents run in (active, off, unavailable, or - for a runner that never said it), what the runner runs on (platform wsl, kubernetes or linux, or - for a runner that did not say it), the slots in use and in all, the runner priority, the accounts of each agent type and what they found missing on their host.\n" +
			"-o json prints the runners as the API returns them.",
		Example: "  windkraft runners list\n  windkraft runners list -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			runners, err := c.ListRunners(ctx)
			if err != nil {
				return err
			}
			if a.output == "json" {
				if runners == nil {
					runners = []gen.Runner{}
				}
				return a.json(runners)
			}
			sessions, err := c.RunningSessions(ctx, nil)
			if err != nil {
				return err
			}
			used := cli.RunningSlots(sessions)
			w := a.table()
			_, _ = fmt.Fprintln(w, "ID\tNAME\tSTATE\tCONNECTED\tBOX\tPLATFORM\tSLOTS\tPRIORITY\tACCOUNTS\tPROBLEMS")
			for _, r := range runners {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%d/%d\t%d\t%s\t%s\n", r.Id, oneLine(r.Name), runnerState(r), yesNo(r.Connected),
					oneLine(cli.BoxState(r)), platformText(r.Platform), used[r.Id], cli.TotalSlots(r), r.Priority, accountsText(r.Capacity), problemsText(r.Problems))
			}
			return w.Flush()
		},
	}
}

// accountsText is the accounts of each agent type, such as claude=ultra,codex=-, where - is a type without an
// account. A runner without capacities shows a single -.
func accountsText(capacity []gen.RunnerCapacityState) string {
	var parts []string
	for _, c := range capacity {
		account := "-"
		if c.Account != nil {
			account = oneLine(*c.Account)
		}
		parts = append(parts, oneLine(string(c.AgentType))+"="+account)
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ",")
}

func enabledText(enabled bool) string {
	if enabled {
		return "enabled"
	}
	return "disabled"
}

// runnerState is the state of a runner in a few words. A pause by a person wins over the hours.
func runnerState(r gen.Runner) string {
	if cli.OutsideHours(r) {
		return "outside hours"
	}
	if r.Enabled && r.NotReady != nil {
		return "not ready"
	}
	return enabledText(r.Enabled)
}

// platformText is what a runner runs on, - when it did not say it.
func platformText(p *gen.RunnerPlatform) string {
	if p == nil {
		return "-"
	}
	return oneLine(string(*p))
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func problemsText(problems []string) string {
	if len(problems) == 0 {
		return "-"
	}
	parts := make([]string, len(problems))
	for i, p := range problems {
		parts[i] = oneLine(p)
	}
	return strings.Join(parts, "; ")
}

func timeText(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.UTC().Format(time.RFC3339)
}

func (a *app) runnersShow() *cobra.Command {
	return &cobra.Command{
		Use:   "show <id|name>",
		Short: "Show a runner: state, metrics, capacities, sign-in and running work",
		Long: "Shows what list shows, plus the version, when the runner was last seen, why it refuses work and until when, why it is not ready and what to do, the box its agents run in with the reason when there is none, the latest sample of its host, one row per account with its agent type, slots and sign-in state, and the work that runs on it now. The row hours says when the runner takes work, always without hours. Outside them (state outside hours) the row takes work again says when it does. A paused runner (state disabled) and a runner outside its hours have the row work left: what still runs, or that the machine can be switched off.\n" +
			"The reason program_missing means the latest runner report omitted the program. Install it and reconnect before signing in. A state other than signed_in is fixed on the runner page of the web app.\n" +
			"-o json prints the runner as the API returns it.",
		Example: "  windkraft runners show workstation\n  windkraft runners show workstation -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			found, err := c.FindRunnerRecord(ctx, args[0])
			if err != nil {
				return err
			}
			r, err := c.GetRunner(ctx, found.Id)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(r)
			}
			sessions, err := c.RunningSessions(ctx, &r.Id)
			if err != nil {
				return err
			}
			a.printRunner(r, cli.RunningSlots(sessions)[r.Id])
			a.printCapacities(r)
			a.printRunning(sessions)
			return nil
		},
	}
}

func (a *app) printRunner(r gen.Runner, used int) {
	w := a.table()
	row := func(k, v string) { _, _ = fmt.Fprintf(w, "%s\t%s\n", k, v) }
	row("ID", r.Id.String())
	row("name", oneLine(r.Name))
	row("state", runnerState(r))
	row("connected", yesNo(r.Connected))
	row("hours", oneLine(cli.HoursText(r.Hours)))
	if cli.OutsideHours(r) {
		row("takes work again", timeText(r.OutsideHoursUntil))
	}
	if !r.Enabled || cli.OutsideHours(r) {
		row("work left", cli.WorkLeft(r))
	}
	row("slots", fmt.Sprintf("%d/%d", used, cli.TotalSlots(r)))
	row("priority", strconv.Itoa(r.Priority))
	row("read access", yesNo(r.ReadAccess))
	row("box", oneLine(cli.BoxState(r)))
	row("platform", platformText(r.Platform))
	if b := r.Boundary; b != nil && b.Reason != nil {
		row("box reason", oneLine(*b.Reason))
	}
	if advice := cli.BoxAdvice(r); advice != "" {
		row("about the box", advice)
	}
	row("problems", problemsText(r.Problems))
	if r.Version != nil {
		row("version", oneLine(*r.Version))
	} else {
		row("version", "-")
	}
	row("last seen", timeText(r.LastSeenAt))
	if n := r.NotReady; n != nil {
		row("cause", oneLine(string(n.Cause)))
		row("reason", oneLine(n.Reason))
		row("not ready since", n.Since.UTC().Format(time.RFC3339))
		row("what to do", cli.NotReadyAdvice(n.Cause))
	}
	if r.Refused != nil {
		row("refuses work", fmt.Sprintf("%s, until %s", oneLine(r.Refused.Reason), r.Refused.Until.UTC().Format(time.RFC3339)))
	} else {
		row("refuses work", "no")
	}
	if r.RefusedProjects != nil {
		for _, f := range *r.RefusedProjects {
			row("refuses project", fmt.Sprintf("%s: %s, until %s", oneLine(f.ProjectName), oneLine(f.Reason), f.Until.UTC().Format(time.RFC3339)))
		}
	}
	if m := r.Metrics; m != nil {
		row("metrics", fmt.Sprintf("%s: cpu %s, memory %s, disk %s", m.SampledAt.UTC().Format(time.RFC3339),
			percent(m.CpuPercent), usage(m.MemoryUsedBytes, m.MemoryTotalBytes), usage(m.DiskUsedBytes, m.DiskTotalBytes)))
	} else {
		row("metrics", "-")
	}
	_ = w.Flush()
}

// printCapacities prints one row per account, or per agent type without one, with its sign-in state.
func (a *app) printCapacities(r gen.Runner) {
	_, _ = fmt.Fprintln(a.stdout)
	if len(r.Capacity) == 0 {
		_, _ = fmt.Fprintln(a.stdout, "No agent type has slots on this runner.")
		return
	}
	a.printSignIn(a.stdout, r.Capacity)
}

func (a *app) printSignIn(out io.Writer, capacity []gen.RunnerCapacityState) {
	w := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "AGENT TYPE\tSLOTS\tACCOUNT\tSIGN-IN\tKIND\tREASON\tENDS AT\tCHECKED AT")
	for _, c := range capacity {
		kind := "-"
		if c.SignIn.Kind != nil {
			kind = oneLine(string(*c.SignIn.Kind))
		}
		_, _ = fmt.Fprintf(w, "%s\t%d\t%s\t%s\t%s\t%s\t%s\t%s\n", oneLine(string(c.AgentType)), c.Slots, dash(c.Account),
			oneLine(cli.SignInText(c.SignIn)), kind, dash(c.SignIn.Reason), timeText(c.SignIn.EndsAt), timeText(c.SignIn.CheckedAt))
	}
	_ = w.Flush()
}

func (a *app) printRunning(sessions []gen.Session) {
	_, _ = fmt.Fprintln(a.stdout)
	rows := runRows(sessions)
	running := rows[:0:0]
	for _, r := range rows {
		if r.run.State == gen.RunStateStarting || r.run.State == gen.RunStateRunning {
			running = append(running, r)
		}
	}
	if len(running) == 0 {
		_, _ = fmt.Fprintln(a.stdout, "No work runs on this runner.")
		return
	}
	w := a.table()
	_, _ = fmt.Fprintln(w, "TASK\tPROJECT\tRUN\tSTEP\tSTARTED")
	for _, r := range running {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", subject(r.session), projectNames(r.session), r.run.Id, oneLine(r.session.StepKey), started(r.run))
	}
	_ = w.Flush()
}

func percent(p *float64) string {
	if p == nil {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", *p)
}

func usage[U, T int64 | float64](used *U, total *T) string {
	if used == nil && total == nil {
		return "-"
	}
	return bytesText(used) + "/" + bytesText(total)
}

func bytesText[T int64 | float64](n *T) string {
	if n == nil {
		return "-"
	}
	v := float64(*n)
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

// runnersSwitch is enable and disable.
func (a *app) runnersSwitch(enable bool) *cobra.Command {
	verb, past, short := "disable", "disabled", "Pause a runner"
	effect := "Pauses the runner, for example before its machine is switched off: it gets no new work, and work that runs now finishes. " +
		"The output says what is left, and `windkraft runners show` says so again: switch the machine off once it can be switched off. " +
		"A task that cannot leave the runner safely waits until it is resumed."
	if enable {
		verb, past, short = "enable", "enabled", "Resume a paused runner"
		effect = "Resumes a paused runner: it gets work again, and the tasks that waited for it go on."
	}
	return &cobra.Command{
		Use:   verb + " <id|name>",
		Short: short,
		Long: effect + " The command asks nothing.\n" + raceNote + "\n" +
			"The token of the orchestrator may do this with --log-reason. By default it waits for a person, and it is refused while an operation of the host of the runner runs.\n" +
			"-o json prints the runner as the API returns it.",
		Example: "  windkraft runners " + verb + " workstation",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			r, err := c.ChangeRunner(cmd.Context(), args[0], func(w *gen.RunnerWrite) error {
				w.Enabled = enable
				return nil
			})
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(r)
			}
			_, _ = fmt.Fprintf(a.stdout, "runner %s %s\n", oneLine(r.Name), past)
			if !enable {
				_, _ = fmt.Fprintln(a.stdout, cli.WorkLeft(r))
			}
			return nil
		},
	}
}

func (a *app) runnersSet() *cobra.Command {
	var (
		slots    []string
		priority int
		hours    hoursFlags
		noHours  bool
	)
	cmd := &cobra.Command{
		Use:   "set <id|name> [--slots <type>[:<account>]=<n> …] [--priority <n>] [--hours <window> … --time-zone <zone> | --no-hours]",
		Short: "Set the slots, the runner priority and the hours of a runner",
		Long: "Sets the slots of agent types or accounts of a runner, its runner priority, its hours, or several of them. At least one of --slots, --priority, --hours and --no-hours is needed. --slots repeats and takes a comma list. <type>=<n> changes the slots of a type the runner has, and adds a new type unless its number is 0. It fails when the runner has several accounts of the type: <type>:<account>=<n> sets the slots of one of them. The number is 0 to " + fmt.Sprint(cli.MaxSlots) + ". The agent types are " + agentTypesText() + ". Accounts are put on a runner with `windkraft providers attach`, not here.\n" +
			priorityText + "\n" +
			hoursText + " --hours replaces the whole list, and --no-hours removes the hours.\n" +
			"The name, whether it is enabled, whether its runs read, and its runner priority without --priority, its hours without --hours and --no-hours and every capacity you do not name stay as they are.\n" +
			"The token of the orchestrator changes only the slots of a type or account the runner has, with --log-reason. By default that waits for a person.\n" +
			raceNote + "\n-o json prints the runner as the API returns it.",
		Example: "  windkraft runners set workstation --slots claude=3\n  windkraft runners set workstation --slots claude=2,codex=1\n  windkraft runners set workstation --slots codex:work-2=1\n  windkraft runners set workstation --priority 10\n  windkraft runners set workstation --priority=-10\n  windkraft runners set workstation --hours \"mon-fri 18:00-23:00\" --hours \"sat,sun 00:00-00:00\" --time-zone Europe/Berlin\n  windkraft runners set workstation --no-hours",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			hasSlots, hasPriority := cmd.Flags().Changed("slots"), cmd.Flags().Changed("priority")
			hasHours := cmd.Flags().Changed("hours") || cmd.Flags().Changed("time-zone")
			if noHours && hasHours {
				return usagef("--no-hours stands alone, without --hours and --time-zone")
			}
			if !hasSlots && !hasPriority && !hasHours && !noHours {
				return usagef("give --slots, --priority, --hours or --no-hours")
			}
			next, err := hours.parse(cmd)
			if err != nil {
				return usageError{err}
			}
			set, err := cli.ParseSlots(slots)
			if err != nil {
				return usageError{err}
			}
			if hasSlots && len(set) == 0 {
				return usagef("--slots is empty: use <agent type>=<number>")
			}
			if err := cli.CheckPriority(priority); err != nil {
				return usageError{err}
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			r, err := c.ChangeRunner(cmd.Context(), args[0], func(w *gen.RunnerWrite) error {
				if hasPriority {
					w.Priority = &priority
				}
				if next != nil || noHours {
					if err := cli.WriteHours(w, next); err != nil {
						return err
					}
				}
				return cli.ApplySlots(w, set)
			})
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(r)
			}
			_, _ = fmt.Fprintf(a.stdout, "runner %s changed\n", oneLine(r.Name))
			if hasPriority {
				_, _ = fmt.Fprintf(a.stdout, "runner priority %d\n", r.Priority)
			}
			if next != nil || noHours {
				_, _ = fmt.Fprintf(a.stdout, "hours %s\n", oneLine(cli.HoursText(r.Hours)))
				if cli.OutsideHours(r) {
					_, _ = fmt.Fprintf(a.stdout, "takes work again %s\n", timeText(r.OutsideHoursUntil))
				}
			}
			a.printCapacities(r)
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&slots, "slots", nil, slotsHelp)
	cmd.Flags().IntVar(&priority, "priority", 0, priorityHelp)
	hours.register(cmd)
	cmd.Flags().BoolVar(&noHours, "no-hours", false, "remove the hours: the runner takes work at any time")
	return cmd
}

// hoursFlags are --hours and --time-zone.
type hoursFlags struct {
	windows []string
	zone    string
}

const hoursText = "With hours a runner takes work only inside them: outside no new run and no new check starts, and running work finishes. --hours repeats and needs --time-zone. A window is " + cli.HoursHelp + ". An end that is not later than the start is on the next day."

func (h *hoursFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringArrayVar(&h.windows, "hours", nil, cli.HoursHelp+"; repeat for more windows")
	cmd.Flags().StringVar(&h.zone, "time-zone", "", "the IANA time zone of --hours, for example Europe/Berlin")
}

// parse is nil without --hours and --time-zone. A flag given with an empty value
// counts as given.
func (h *hoursFlags) parse(cmd *cobra.Command) (*gen.RunnerHours, error) {
	if !cmd.Flags().Changed("hours") && !cmd.Flags().Changed("time-zone") {
		return nil, nil
	}
	if len(h.windows) == 0 {
		return nil, errors.New("--time-zone needs --hours")
	}
	if strings.TrimSpace(h.zone) == "" {
		return nil, errors.New("--hours needs --time-zone, for example --time-zone Europe/Berlin")
	}
	out, err := cli.ParseHours(h.windows, h.zone)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (a *app) runnersDelete() *cobra.Command {
	var discard bool
	cmd := &cobra.Command{
		Use:   "delete <id|name> [--discard-unpushed]",
		Short: "Delete a paused runner",
		Long: "Removes the registration of a runner: its token stops working, its capacities and open sessions end, and it is in no list any more. Sessions and usage keep its name. Nothing on the machine changes, and the command cannot be undone. It asks nothing.\n" +
			"Pause the runner first (`runners disable`). The server refuses while a run is active, while a managed host holds the runner (use `hosts operation <host> remove`) and while it is the only allowed runner of a project.\n" +
			"When the last run of a task on the runner did not succeed, commits that only the machine holds could be lost: the command then names the tasks and needs --discard-unpushed.\n" +
			"-o json prints the ID of the deleted runner.",
		Example: "  windkraft runners delete workstation\n  windkraft runners delete workstation --discard-unpushed",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			// Read the name first: a deleted runner answers 404.
			r, err := c.FindRunnerRecord(ctx, args[0])
			if err != nil {
				return err
			}
			id, name := r.Id, r.Name
			if err := c.DeleteRunner(ctx, id, discard); err != nil {
				var p *cli.ProblemError
				if errors.As(err, &p) && p.Code == gen.CommitsMayBeLost {
					return fmt.Errorf("%w. Tasks: %s. Delete anyway with --discard-unpushed", err, p.TaskList())
				}
				return err
			}
			if a.output == "json" {
				return a.json(map[string]uuid.UUID{"id": id})
			}
			_, _ = fmt.Fprintf(a.stdout, "Deleted runner %s (%s)\n", oneLine(name), id)
			return nil
		},
	}
	cmd.Flags().BoolVar(&discard, "discard-unpushed", false, "delete although commits that were never pushed could be lost")
	return cmd
}

func agentTypesText() string {
	names := make([]string, len(cli.AgentTypes))
	for i, t := range cli.AgentTypes {
		names[i] = string(t)
	}
	return strings.Join(names, ", ")
}

func (a *app) runnersMetrics() *cobra.Command {
	var rng string
	cmd := &cobra.Command{
		Use:   "metrics <id|name> [--range 1h|24h|7d|30d|365d]",
		Short: "Show the CPU, memory and disk of a runner over time",
		Long: "Shows one row per point: the time, the CPU, the memory and the disk of the host. A value the runner did not send prints as -. The default range is 24h.\n" +
			"-o json prints the series as the API returns it.",
		Example: "  windkraft runners metrics workstation\n  windkraft runners metrics workstation --range 7d -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rng, err := cli.ParseMetricsRange(rng)
			if err != nil {
				return usageError{err}
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			r, err := c.FindRunnerRecord(ctx, args[0])
			if err != nil {
				return err
			}
			series, err := c.RunnerMetrics(ctx, r.Id, rng)
			if err != nil {
				return err
			}
			if a.output == "json" {
				if series.Points == nil {
					series.Points = []gen.RunnerMetricsPoint{}
				}
				return a.json(series)
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "TIME\tCPU\tMEMORY\tDISK")
			for _, p := range series.Points {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", p.At.UTC().Format(time.RFC3339), percent(p.CpuPercent),
					usage(p.MemoryUsedBytes, p.MemoryTotalBytes), usage(p.DiskUsedBytes, p.DiskTotalBytes))
			}
			return w.Flush()
		},
	}
	cmd.Flags().StringVar(&rng, "range", "", "1h, 24h, 7d, 30d or 365d (default 24h)")
	return cmd
}

func (a *app) runnersCheckSignIn() *cobra.Command {
	var (
		program, account string
		wait             time.Duration
	)
	cmd := &cobra.Command{
		Use:   "check-sign-in <id|name> [--program <agent type>] [--account <name>] [--wait 30s]",
		Short: "Ask a runner to check the sign-in of its agent programs",
		Long: "Asks a connected runner to read the sign-in state of its agent programs, waits until the runner answers and prints the state.\n" +
			"The runner checks every program at once. --program and --account only narrow what the command waits for and prints. --wait is how long it waits: after that it prints the state it has, says the runner has not answered and ends with success.\n" +
			"A program that is not signed in is signed in on the runner page of the web app. A program that is missing on the runner (reason program_missing) is not waited for: install it first. The command never starts a sign-in.\n" +
			"-o json prints the runner as the API returns it.",
		Example: "  windkraft runners check-sign-in workstation\n  windkraft runners check-sign-in workstation --program claude --wait 1m",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if wait < 0 {
				return usagef("--wait is %s: use 0 or more", wait)
			}
			if program != "" && !gen.AgentType(program).Valid() {
				return usagef("--program is %q: use %s", program, agentTypesText())
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			found, err := c.FindRunnerRecord(ctx, args[0])
			if err != nil {
				return err
			}
			r, err := c.GetRunner(ctx, found.Id)
			if err != nil {
				return err
			}
			var asked []capacityKey
			for _, cp := range r.Capacity {
				if (program == "" || string(cp.AgentType) == program) && (account == "" || keyOf(cp).account == account) {
					asked = append(asked, keyOf(cp))
				}
			}
			switch {
			case len(asked) > 0:
			case account != "":
				return fmt.Errorf("the runner %s has no capacity for the account %s", oneLine(r.Name), oneLine(account))
			default:
				return fmt.Errorf("the runner %s has no capacity for %s", oneLine(r.Name), program)
			}
			before := checkedAt(r)
			if err := c.CheckRunnerSignIn(ctx, r.Id); err != nil {
				return err
			}
			answered := false
			deadline := time.Now().Add(wait)
			for {
				if r, err = c.GetRunner(ctx, r.Id); err != nil {
					return err
				}
				if answeredAll(r, asked, before) {
					answered = true
					break
				}
				if !time.Now().Add(signInPoll).Before(deadline) {
					break
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(signInPoll):
				}
			}
			if a.output == "json" {
				return a.json(r)
			}
			rows := r.Capacity[:0:0]
			for _, cp := range r.Capacity {
				if slices.Contains(asked, keyOf(cp)) {
					rows = append(rows, cp)
				}
			}
			a.printSignIn(a.stdout, storedSignIn(rows))
			if !answered {
				_, _ = fmt.Fprintf(a.stdout, "\nThe runner has not answered within %s. This is the state it reported before.\n", wait)
			}
			missing := map[gen.AgentType]bool{}
			for _, cp := range rows {
				if cli.ProgramMissing(cp.SignIn) {
					// Every account of the program has the same next step.
					if !missing[cp.AgentType] {
						_, _ = fmt.Fprintf(a.stdout, "\n%s is missing on the runner. The runner page of the web app says how to install it.\n", oneLine(string(cp.AgentType)))
					}
					missing[cp.AgentType] = true
					continue
				}
				if !cp.SignIn.Checking && cp.SignIn.State != gen.RunnerSignInStateSignedIn {
					name := oneLine(string(cp.AgentType))
					if slices.ContainsFunc(r.Capacity, func(o gen.RunnerCapacityState) bool {
						return o.AgentType == cp.AgentType && keyOf(o) != keyOf(cp)
					}) {
						name += " with the account " + oneLine(keyOf(cp).account)
					}
					_, _ = fmt.Fprintf(a.stdout, "\n%s is not signed in. Sign in on the runner page of the web app.\n", name)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&program, "program", "", "only this agent type")
	cmd.Flags().StringVar(&account, "account", "", "only this provider account")
	cmd.Flags().DurationVar(&wait, "wait", 30*time.Second, "how long to wait for the answer of the runner")
	return cmd
}

// capacityKey names one capacity of a runner: an agent type and its account.
type capacityKey struct {
	agentType gen.AgentType
	account   string
}

func keyOf(c gen.RunnerCapacityState) capacityKey {
	k := capacityKey{agentType: c.AgentType}
	if c.Account != nil {
		k.account = *c.Account
	}
	return k
}

func checkedAt(r gen.Runner) map[capacityKey]*time.Time {
	out := map[capacityKey]*time.Time{}
	for _, cp := range r.Capacity {
		out[keyOf(cp)] = cp.SignIn.CheckedAt
	}
	return out
}

// storedSignIn is a copy of the capacities that prints the stored state also while the server
// still waits for the runner.
func storedSignIn(capacity []gen.RunnerCapacityState) []gen.RunnerCapacityState {
	out := slices.Clone(capacity)
	for i := range out {
		out[i].SignIn.Checking = false
	}
	return out
}

// answeredAll tells whether every asked capacity has a check that is newer than before and that
// the server no longer waits for. The server stores the new check time before it ends the check.
// A program the runner lacks has no check time: that it is missing is the answer.
func answeredAll(r gen.Runner, asked []capacityKey, before map[capacityKey]*time.Time) bool {
	for _, cp := range r.Capacity {
		if cp.SignIn.Checking && slices.Contains(asked, keyOf(cp)) {
			return false
		}
	}
	now := checkedAt(r)
	for _, t := range asked {
		if slices.ContainsFunc(r.Capacity, func(c gen.RunnerCapacityState) bool { return keyOf(c) == t && cli.ProgramMissing(c.SignIn) }) {
			continue
		}
		n, ok := now[t]
		if !ok || n == nil {
			return false
		}
		if b := before[t]; b != nil && !n.After(*b) {
			return false
		}
	}
	return true
}

const slotsHelp = "slots of an agent type as <type>=<n>, of one of several accounts as <type>:<account>=<n>; " +
	"repeat or comma-separate for more; a new type with 0 is not added"

const (
	priorityHelp = "the runner priority, -100 to 100: of several runners that are free for a task, the higher one gets it"
	priorityText = "The runner priority is a whole number from -100 to 100. Of several runners that could take a run, the one with the higher number gets it. Write a negative number as --priority=-10 or --priority -10."
)

func (a *app) runnersCreate() *cobra.Command {
	var (
		name, tokenFile string
		slots           []string
		priority        int
		hours           hoursFlags
	)
	cmd := &cobra.Command{
		Use:   "create --name <name> --runner-token-file <path> [--slots <type>=<n> …] [--priority <n>] [--hours <window> … --time-zone <zone>]",
		Short: "Create a runner and write its token to a file",
		Long: "Creates a runner that is enabled and whose runs get a read-only token, as the web app does. An agent type gets the only account of its program. With none or several it has no account and starts no run: put one on with `windkraft providers attach`. The runner needs the token to connect.\n" +
			priorityText + " Without --priority it is 0.\n" +
			hoursText + " Without --hours it takes work at any time.\n" +
			"The token is written only to the file, with mode 0600, and never printed. The file must not exist, and its folder must: an existing file is refused before the request. The file is the runner's token, not the API token that --token-file names.\n" +
			"-o json prints the runner without the token.",
		Example: "  windkraft runners create --name workstation --runner-token-file ~/.config/windkraft-runner/token --slots claude=2,codex=1\n  windkraft runners create --name strong --runner-token-file ./strong.token --slots claude=4 --priority 10",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			switch {
			case strings.TrimSpace(name) == "":
				return usagef("--name is required")
			case strings.TrimSpace(tokenFile) == "":
				return usagef("--runner-token-file is required")
			}
			set, err := cli.ParseSlots(slots)
			if err != nil {
				return usageError{err}
			}
			if err := cli.CheckPriority(priority); err != nil {
				return usageError{err}
			}
			in := gen.RunnerWrite{Name: strings.TrimSpace(name), Enabled: true, ReadAccess: true, Capacity: []gen.RunnerCapacity{}}
			if cmd.Flags().Changed("priority") {
				in.Priority = &priority
			}
			if err := cli.ApplySlots(&in, set); err != nil {
				return usageError{err}
			}
			next, err := hours.parse(cmd)
			if err != nil {
				return usageError{err}
			}
			if next != nil {
				if err := cli.WriteHours(&in, next); err != nil {
					return err
				}
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			return a.mintToken(tokenFile, "Created", func() (gen.RunnerWithToken, error) { return c.CreateRunner(cmd.Context(), in) })
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "the name of the runner (required)")
	f.StringVar(&tokenFile, "runner-token-file", "", "the file for the token of the runner, made with mode 0600 (required)")
	f.StringArrayVar(&slots, "slots", nil, slotsHelp)
	f.IntVar(&priority, "priority", 0, priorityHelp)
	hours.register(cmd)
	return cmd
}

func (a *app) runnersRotateToken() *cobra.Command {
	var tokenFile string
	cmd := &cobra.Command{
		Use:   "rotate-token <id|name> --runner-token-file <path>",
		Short: "Make a new token for a runner and write it to a file",
		Long: "Makes a new token for a runner. The old token stops working at once: the runner needs the new one to connect again.\n" +
			"The token is written only to the file, with mode 0600, and never printed. The file must not exist: an existing file is refused before the request. The file is the runner's token, not the API token that --token-file names.\n" +
			"-o json prints the runner without the token.",
		Example: "  windkraft runners rotate-token workstation --runner-token-file ./workstation.token",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(tokenFile) == "" {
				return usagef("--runner-token-file is required")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			r, err := c.FindRunnerRecord(ctx, args[0])
			if err != nil {
				return err
			}
			return a.mintToken(tokenFile, "Made a new token for", func() (gen.RunnerWithToken, error) { return c.RotateRunnerToken(ctx, r.Id) })
		},
	}
	cmd.Flags().StringVar(&tokenFile, "runner-token-file", "", "the file for the new token, made with mode 0600 (required)")
	return cmd
}

// mintToken opens the file first, so a mistake with the path shows before a token exists, then
// calls the API and writes the token to the file. The token goes nowhere else.
func (a *app) mintToken(path, verb string, call func() (gen.RunnerWithToken, error)) error {
	f, err := cli.OpenTokenFile(path)
	if err != nil {
		return usageError{err}
	}
	out, err := call()
	if err != nil {
		f.Discard()
		return err
	}
	if err := f.Write(out.Token); err != nil {
		return err
	}
	if a.output == "json" {
		return a.json(out.Runner)
	}
	_, _ = fmt.Fprintf(a.stdout, "%s runner %s (%s)\nThe token is in %s\n", verb, oneLine(out.Runner.Name), out.Runner.Id, f.Path())
	return nil
}
