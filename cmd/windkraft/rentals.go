// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// How often the commands ask while they wait, and for how long. A test shortens them.
var (
	rentalPoll   = 5 * time.Second
	sshWait      = 5 * time.Minute
	connectWait  = 2 * time.Minute
	slotsPerCore = "three for each eight cores"
)

const defaultServerType = "cpx62"

func (a *app) rentalsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rentals",
		Short: "Rent a Hetzner server as a runner for some hours and delete it again",
		Long: "A rental is a server of Hetzner Cloud that runs agents for 1 to 48 hours. `rentals start` shows the price, asks, buys the server with the program hcloud and sets it up. The Windkraft server deletes it at the end, also when this computer is off.\n" +
			"The server of Windkraft needs WINDKRAFT_HCLOUD_TOKEN, a token of the same Hetzner project as the hcloud context. Without it every command except status answers 409.\n" +
			"A server with work that is not pushed is never deleted. It stays and costs money until the work is saved.",
		Args: cobra.NoArgs,
		RunE: helpRun,
	}
	cmd.AddCommand(a.rentalsStart(), a.rentalsContinue(), a.rentalsStatus(), a.rentalsStop())
	return cmd
}

// notes is where progress goes: with -o json the standard output holds only JSON.
func (a *app) notes() io.Writer {
	if a.output == "json" {
		return a.stderr
	}
	return a.stdout
}

func (a *app) say(format string, args ...any) { _, _ = fmt.Fprintf(a.notes(), format+"\n", args...) }

func (a *app) rentalFiles() (cli.RentalFiles, error) {
	dir, err := cli.ConfigDir(a.lookup, runtime.GOOS)
	return cli.NewRentalFiles(dir), err
}

// rentalAccess is how start and continue reach the machine.
type rentalAccess struct {
	sshKey, setupFile string
	ssh               string
	identity          cli.SSHIdentity
	files             cli.RentalFiles
	form              gen.HostSetup
}

func (r *rentalAccess) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&r.sshKey, "ssh-key", "", "file of your public SSH key (default: the first of id_ed25519.pub, id_ecdsa.pub and id_rsa.pub in ~/.ssh)")
	cmd.Flags().StringVar(&r.setupFile, "setup-file", "", "a JSON file with the setup form of the host, as for `hosts operation setup`; it holds secrets")
}

// prepare reads everything from this computer that could fail after the purchase.
func (r *rentalAccess) prepare(a *app) error {
	var err error
	if r.ssh, err = cli.FindProgram(a.lookup, "ssh"); err != nil {
		return err
	}
	if r.files, err = a.rentalFiles(); err != nil {
		return err
	}
	if r.identity, err = cli.ReadSSHIdentity(r.sshKey, a.lookup); err != nil {
		return usageError{err}
	}
	if r.setupFile != "" {
		if r.form, err = cli.ReadRentalSetupFile(r.setupFile); err != nil {
			return usageError{err}
		}
	}
	return nil
}

type rentalOrder struct {
	rentalAccess
	name, location, serverType, hcloudContext string
	hours, priority                           int
	slots                                     []string
	yes                                       bool
}

func (a *app) rentalsStart() *cobra.Command {
	var o rentalOrder
	cmd := &cobra.Command{
		Use:   "start --name <name> --location <location> --hours <n> --slots <type[:account]=n,…>",
		Short: "Show the price, ask, buy a server and set it up as a runner",
		Long: "Shows the price of a Hetzner server, asks, buys it with hcloud and sets it up as a runner. hcloud and ssh must be installed, and the hcloud context must belong to the Hetzner project whose token the Windkraft server has.\n" +
			"Nothing is bought before you agree and before the Windkraft server proved that it sees the project. Without a terminal the command refuses, unless --yes is set.\n" +
			"After the set-up the command lists the sign-ins that are missing and waits for them. It sets the slots of an account only after its sign-in works. Ctrl-C stops the waiting: `rentals continue` goes on.\n" +
			"The rental ends by itself after --hours, and the Windkraft server deletes the server and everything that belongs to it. Hetzner bills each started hour.\n" +
			"--slots is a list as in `runners set`. The command warns when there are more than " + slotsPerCore + ".\n" +
			"-o json prints the rental as the API returns it, and the progress on the standard error.",
		Example: "  windkraft rentals start --name burst-1 --location fsn1 --hours 4 --slots claude=4,codex=2\n  windkraft rentals start --name burst-1 --location fsn1 --hours 1 --slots claude:work=2 --hcloud-context windkraft --yes",
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return a.startRental(cmd, o) },
	}
	o.register(cmd)
	f := cmd.Flags()
	f.StringVar(&o.name, "name", "", "the name of the rental, its host, its runner and its server (required)")
	f.StringVar(&o.location, "location", "", "location at Hetzner, for example fsn1 (required)")
	f.StringVar(&o.serverType, "type", defaultServerType, "server type at Hetzner")
	f.IntVar(&o.hours, "hours", 0, fmt.Sprintf("hours until the rental ends, 1 to %d (required)", cli.MaxRentalHours))
	f.StringArrayVar(&o.slots, "slots", nil, "slots of each agent type or account, for example claude=4,codex:work=2 (required)")
	f.IntVar(&o.priority, "priority", 0, "runner priority, -100 to 100 (default: 10 below the lowest of the other runners)")
	f.StringVar(&o.hcloudContext, "hcloud-context", "", "context of hcloud (default: the active one)")
	f.BoolVar(&o.yes, "yes", false, "buy without asking")
	return cmd
}

func (a *app) startRental(cmd *cobra.Command, o rentalOrder) error {
	ctx := cmd.Context()
	if err := cli.CheckRentalName(o.name); err != nil {
		return usageError{err}
	}
	if o.location == "" {
		return usagef("--location is required")
	}
	if o.hours < 1 || o.hours > cli.MaxRentalHours {
		return usagef("--hours is %d: use 1 to %d", o.hours, cli.MaxRentalHours)
	}
	slots, err := cli.RentalSlots(o.slots)
	if err != nil {
		return usageError{err}
	}
	if err := cli.CheckPriority(o.priority); err != nil {
		return usageError{err}
	}
	if !o.yes && !a.hasTerminal() {
		return usagef("there is no terminal to ask: add --yes to buy the server without a question")
	}
	hcloud := cli.Hcloud{Context: o.hcloudContext}
	if hcloud.Path, err = cli.FindProgram(a.lookup, "hcloud"); err != nil {
		return fmt.Errorf("%w: see https://github.com/hetznercloud/cli", err)
	}
	if err := o.prepare(a); err != nil {
		return err
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	live, err := c.ListRentals(ctx, false)
	if err != nil {
		return err
	}
	o.files.Clean(ctx, c)
	if slices.ContainsFunc(live, func(r gen.Rental) bool { return r.Name == o.name }) {
		return fmt.Errorf("the rental %s is not over: see `windkraft rentals status %s`, go on with `windkraft rentals continue %s` or choose another name", o.name, o.name, o.name)
	}
	if !cmd.Flags().Changed("priority") {
		runners, err := c.ListRunners(ctx)
		if err != nil {
			return err
		}
		if o.priority, err = cli.RentalPriority(runners); err != nil {
			return err
		}
	}
	offer, err := c.GetRentalOffer(ctx, o.serverType, o.location, o.hours)
	if err != nil {
		return err
	}
	a.printOffer(offer, slots, o.priority)
	if !o.yes {
		if agreed, err := a.agree(ctx, "Rent this server?"); err != nil || !agreed {
			return errors.Join(err, errors.New("nothing was bought"))
		}
	}
	rental, err := c.CreateRental(ctx, gen.RentalCreate{Name: o.name, ServerType: o.serverType, Location: o.location, Hours: o.hours, Slots: slots, Priority: o.priority})
	if err != nil {
		return err
	}
	machine, err := a.buy(ctx, c, hcloud, o, rental)
	if err != nil {
		return fmt.Errorf("%w\nEnd the rental before you start again: windkraft rentals stop %s", err, rental.Name)
	}
	return a.finishSetUp(ctx, c, o.rentalAccess, rental, machine)
}

func (a *app) printOffer(o gen.RentalOffer, slots []gen.RunnerCapacity, priority int) {
	w := a.table()
	if a.output == "json" {
		w.Init(a.stderr, 0, 8, 2, ' ', 0)
	}
	hourly := o.ServerPriceHourly + o.Ipv4PriceHourly
	runs := 0
	parts := make([]string, len(slots))
	for i, s := range slots {
		runs += s.Slots
		parts[i] = fmt.Sprintf("%s=%d", accountText(s.AgentType, s.Account), s.Slots)
	}
	_, _ = fmt.Fprintf(w, "server\t%s in %s, %d cores, %g GB memory\n", oneLine(o.ServerType), oneLine(o.Location), o.Cores, o.MemoryGb)
	_, _ = fmt.Fprintf(w, "price\t%.4f %s for each started hour, with the IPv4 address and VAT\n", hourly, oneLine(o.Currency))
	_, _ = fmt.Fprintf(w, "highest cost\t%.2f %s for %d h\n", o.HighestCost, oneLine(o.Currency), o.Hours)
	_, _ = fmt.Fprintf(w, "slots\t%s\n", strings.Join(parts, ","))
	_, _ = fmt.Fprintf(w, "priority\t%d\n", priority)
	_ = w.Flush()
	a.say("Work that is not pushed keeps the server after that. Each further started hour then costs %.4f %s.", hourly, oneLine(o.Currency))
	if most := cli.RentalRuns(o.Cores); runs > most {
		a.say("Warning: %d slots are more than %s, which is %d on this server. Runs can get slow or fail for lack of memory.", runs, slotsPerCore, most)
	}
}

// accountText names an account of a program, such as claude:work.
func accountText(t gen.AgentType, account *string) string {
	if account == nil {
		return oneLine(string(t))
	}
	return oneLine(string(t)) + ":" + oneLine(*account)
}

// hasTerminal says whether a question can be answered.
func (a *app) hasTerminal() bool {
	if a.terminal != nil {
		return *a.terminal
	}
	f, ok := a.stdin.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func (a *app) agree(ctx context.Context, question string) (bool, error) {
	_, _ = fmt.Fprintf(a.notes(), "%s [y/N] ", question)
	answer := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(a.stdin).ReadString('\n')
		answer <- line
	}()
	select {
	case <-ctx.Done():
		_, _ = fmt.Fprintln(a.notes())
		return false, ctx.Err()
	case line := <-answer:
		line = strings.ToLower(strings.TrimSpace(line))
		return line == "y" || line == "yes", nil
	}
}

// buy proves the project, buys the server and stores how to reach it.
func (a *app) buy(ctx context.Context, c *cli.Client, hcloud cli.Hcloud, o rentalOrder, rental gen.Rental) (cli.Machine, error) {
	id := rental.Id.String()
	firewall, err := hcloud.CreateFirewall(ctx, id)
	if err != nil {
		return cli.Machine{}, err
	}
	if _, err := c.ConfirmRentalProject(ctx, rental.Id, firewall); err != nil {
		var refused *cli.ProblemError
		if errors.As(err, &refused) && refused.Code == gen.Conflict {
			// The Windkraft server cannot delete what it does not see.
			if left := hcloud.DeleteFirewall(ctx, firewall); left != nil {
				err = fmt.Errorf("%w\nThe firewall %d is left in the project of your hcloud context: %w", err, firewall, left)
			}
		}
		return cli.Machine{}, fmt.Errorf("nothing was bought: %w", err)
	}
	key, err := hcloud.EnsureSSHKey(ctx, id, o.identity)
	if err != nil {
		return cli.Machine{}, err
	}
	userData, hostKey, err := cli.NewHostKey()
	if err != nil {
		return cli.Machine{}, err
	}
	a.say("Buying the server …")
	address, err := hcloud.CreateServer(ctx, cli.ServerOrder{Rental: id, Name: rental.Name, Type: o.serverType, Location: o.location, Firewall: firewall, SSHKey: key, UserData: userData})
	if err != nil {
		return cli.Machine{}, fmt.Errorf("%w. If a server was bought, the end of the rental deletes it", err)
	}
	if err := o.files.Write(rental.Id, address, hostKey); err != nil {
		return cli.Machine{}, err
	}
	a.say("Bought the server at %s", oneLine(address))
	return o.machine(rental, address), nil
}

func (r *rentalAccess) machine(rental gen.Rental, address string) cli.Machine {
	return cli.Machine{SSH: r.ssh, Address: address, KnownHosts: r.files.Path(rental.Id), Identity: r.identity, Wait: sshWait, Every: rentalPoll}
}

func (a *app) rentalsContinue() *cobra.Command {
	var access rentalAccess
	cmd := &cobra.Command{
		Use:   "continue <id|name>",
		Short: "Go on with the set-up of a rental that was interrupted",
		Long: "Goes on where `rentals start` stopped after the purchase: it adds the machine, sets it up, lists the missing sign-ins and sets the slots of each account once its sign-in works. What is done is not done again.\n" +
			"It works only on the computer that started the rental, because only that one knows the host key of the machine.\n" +
			"-o json prints the rental as the API returns it.",
		Example: "  windkraft rentals continue burst-1",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := access.prepare(a); err != nil {
				return err
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			rental, err := c.FindRental(ctx, args[0])
			if err != nil {
				return err
			}
			if rental.State == gen.RentalEnding || rental.State == gen.RentalEnded {
				return fmt.Errorf("the rental %s is %s, so there is nothing to go on with", oneLine(rental.Name), rental.State)
			}
			address, _, found, err := access.files.Read(rental.Id)
			if err != nil {
				return err
			}
			if !found {
				return fmt.Errorf("this computer did not buy a server for the rental %s. Stop it and start again: windkraft rentals stop %s", oneLine(rental.Name), oneLine(rental.Name))
			}
			return a.finishSetUp(ctx, c, access, rental, access.machine(rental, address))
		},
	}
	access.register(cmd)
	return cmd
}

// finishSetUp does what is left after the purchase. Each part looks first whether it is done.
func (a *app) finishSetUp(ctx context.Context, c *cli.Client, access rentalAccess, rental gen.Rental, machine cli.Machine) error {
	err := a.addMachine(ctx, c, access, rental, machine)
	if err == nil {
		err = a.setUpMachine(ctx, c, access.form, rental)
	}
	if err == nil {
		err = a.openSlots(ctx, c, rental, machine)
	}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			err = errors.New("stopped")
		}
		return fmt.Errorf("%w\nThe server runs and costs money. Go on with: windkraft rentals continue %s\nOr end the rental with: windkraft rentals stop %s", err, rental.Name, rental.Name)
	}
	if rental, err = c.GetRental(ctx, rental.Id); err != nil {
		return err
	}
	if a.output == "json" {
		return a.json(rental)
	}
	a.say("\nThe rental %s is ready. It ends by itself at %s.\nEnd it earlier with: windkraft rentals stop %s", oneLine(rental.Name), timeText(rental.EndsAt), oneLine(rental.Name))
	return nil
}

var errNoHost = errors.New("the host of the rental is gone")

// addMachine gives the machine its own host key and connects it with the Windkraft server.
func (a *app) addMachine(ctx context.Context, c *cli.Client, access rentalAccess, rental gen.Rental, machine cli.Machine) error {
	if rental.HostId == nil {
		return errNoHost
	}
	host, err := c.GetHost(ctx, *rental.HostId)
	if err != nil || host.Connected {
		return err
	}
	_, trusted, _, err := access.files.Read(rental.Id)
	if err != nil {
		return err
	}
	a.say("Waiting for the server to answer on SSH …")
	store := func(keys ...string) error { return access.files.Write(rental.Id, machine.Address, keys...) }
	if err := machine.ReplaceHostKey(ctx, trusted, store); err != nil {
		return err
	}
	command, err := c.CreateShortHostCommand(ctx, host.Id, cli.RentalCommandSeconds)
	if err != nil {
		return err
	}
	address, err := cli.InstallAddress(command.Command)
	if err != nil {
		return err
	}
	a.say("Adding the server to Windkraft …")
	if err := machine.Enroll(ctx, address, command.Token); err != nil {
		return fmt.Errorf("add the machine: %w", err)
	}
	deadline := time.Now().Add(connectWait)
	for {
		if host, err = c.GetHost(ctx, host.Id); err != nil || host.Connected {
			return err
		}
		if time.Now().After(deadline) {
			return errors.New("the machine was added, but it does not connect to the Windkraft server")
		}
		if err := pause(ctx, rentalPoll); err != nil {
			return err
		}
	}
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// setUpMachine runs the operation setup with the agent programs of the slots.
func (a *app) setUpMachine(ctx context.Context, c *cli.Client, form gen.HostSetup, rental gen.Rental) error {
	if rental.HostId == nil {
		return errNoHost
	}
	host, err := c.GetHost(ctx, *rental.HostId)
	if err != nil {
		return err
	}
	var op gen.HostOperation
	if last := host.LastOperation; last != nil && last.Kind == gen.HostOperationKindSetup {
		op = *last
	}
	switch op.State {
	case gen.HostOperationStateSucceeded:
		return nil
	case gen.HostOperationStateRunning:
	case gen.HostOperationStateFailed, "":
		has := func(t gen.AgentType) *bool {
			named := slices.ContainsFunc(rental.Slots, func(s gen.RunnerCapacity) bool { return s.AgentType == t })
			return &named
		}
		form.Agents = &gen.HostSetupAgents{Claude: has(gen.Claude), Codex: has(gen.Codex), Antigravity: has(gen.Antigravity)}
		if form.RunnerName == nil {
			form.RunnerName = &rental.Name
		}
		a.warnMissingLogin(ctx, c, host, form)
		if op, err = c.StartHostOperation(ctx, host.Id, gen.HostOperationStart{Kind: gen.HostOperationKindSetup, Setup: &form}); err != nil {
			return err
		}
	}
	a.say("Setting the server up as a runner. This takes some minutes …")
	op, err = c.WaitHostOperation(ctx, host.Id, op.Id, hostPoll, func(s gen.HostStep) {
		a.say("  %s %s %s", oneLine(s.Key), s.State, oneLine(s.Message))
	})
	if err != nil {
		return err
	}
	if op.State == gen.HostOperationStateFailed {
		return errors.New("the set-up failed")
	}
	return nil
}

// openSlots lists the missing sign-ins and sets the slots of each account once it is signed in. Slots
// that somebody set stay.
func (a *app) openSlots(ctx context.Context, c *cli.Client, rental gen.Rental, machine cli.Machine) error {
	told := false
	for {
		var err error
		if rental, err = c.GetRental(ctx, rental.Id); err != nil {
			return err
		}
		if rental.State != gen.RentalActive || rental.RunnerId == nil {
			return fmt.Errorf("the rental is %s, so its slots stay closed", rental.State)
		}
		runner, err := c.GetRunner(ctx, *rental.RunnerId)
		if err != nil {
			return err
		}
		var missing []gen.RunnerCapacityState
		for _, want := range rental.Slots {
			i := slices.IndexFunc(runner.Capacity, func(s gen.RunnerCapacityState) bool {
				return s.AgentType == want.AgentType && (want.Account == nil || (s.Account != nil && *s.Account == *want.Account))
			})
			if i < 0 {
				return fmt.Errorf("the runner has no account %s any more", accountText(want.AgentType, want.Account))
			}
			state := runner.Capacity[i]
			switch {
			case state.Slots > 0:
			case state.SignIn.State != gen.RunnerSignInStateSignedIn:
				missing = append(missing, state)
			default:
				set := cli.SlotSetting{AgentType: want.AgentType, Slots: want.Slots}
				if want.Account != nil {
					set.Account = *want.Account
				}
				if _, err := c.ChangeRunner(ctx, runner.Id.String(), func(w *gen.RunnerWrite) error { return cli.ApplySlots(w, []cli.SlotSetting{set}) }); err != nil {
					return err
				}
				a.say("%s is signed in and takes work: %d slots", accountText(want.AgentType, want.Account), want.Slots)
			}
		}
		if len(missing) == 0 {
			return nil
		}
		if !told {
			told = true
			a.printMissingSignIns(missing, rental, machine)
		}
		// A runner that is not connected at this moment is asked again in the next round.
		if err := c.CheckRunnerSignIn(ctx, runner.Id); err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if err := pause(ctx, rentalPoll); err != nil {
			return err
		}
	}
}

func (a *app) printMissingSignIns(missing []gen.RunnerCapacityState, rental gen.Rental, machine cli.Machine) {
	a.say("\nSign in. Each account takes work as soon as its sign-in works.")
	for _, m := range missing {
		name := accountText(m.AgentType, m.Account)
		switch {
		case cli.ProgramMissing(m.SignIn):
			a.say("  %s: the program is missing on the runner. The page of the runner in the web app says how to install it", name)
		case m.AgentType == gen.Codex:
			page := "the Runners page of the web app"
			if rental.RunnersUrl != nil {
				page = oneLine(*rental.RunnersUrl)
			}
			a.say("  %s: open %s, choose Sign in on the runner %s and enter the device code it shows", name, page, oneLine(rental.Name))
		case m.SignInCommand != nil:
			a.say("  %s: %s", name, machine.Command("sudo -u windkraft -i "+oneLine(*m.SignInCommand)))
		}
	}
	a.say("Waiting for the sign-ins. Ctrl-C stops the waiting, `windkraft rentals continue %s` goes on.", oneLine(rental.Name))
}

func (a *app) rentalsStatus() *cobra.Command {
	return &cobra.Command{
		Use:   "status [<id|name>]",
		Short: "Show the rentals with their age, cost, running tasks and end",
		Long: "Shows the rentals that are not over: state, age of the server, cost so far, planned end, running tasks and what holds the end up. With a name or an ID it shows one rental, also one that is over. A name means its newest rental.\n" +
			"The cost is what Hetzner bills: each started hour, at most the price of a month.\n" +
			"-o json prints the rentals, or the one, as the API returns them.",
		Example: "  windkraft rentals status\n  windkraft rentals status burst-1 -o json",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if len(args) == 1 {
				r, err := c.FindRental(ctx, args[0])
				if err != nil {
					return err
				}
				a.cleanRentals(ctx, c)
				if a.output == "json" {
					return a.json(r)
				}
				return a.printRental(r)
			}
			live, err := c.ListRentals(ctx, false)
			if err != nil {
				return err
			}
			a.cleanRentals(ctx, c)
			if a.output == "json" {
				if live == nil {
					live = []gen.Rental{}
				}
				return a.json(live)
			}
			if len(live) == 0 {
				a.say("No server is rented.")
				return nil
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "NAME\tSTATE\tSERVER\tAGE\tCOST\tENDS\tTASKS\tWAITING FOR")
			for _, r := range live {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s\n", oneLine(r.Name), r.State, oneLine(r.ServerType), rentalAge(r, time.Now()), costText(r), timeText(r.EndsAt), len(r.RunningTasks), rentalWaiting(r))
			}
			return w.Flush()
		},
	}
}

// cleanRentals deletes what this computer kept of rentals that are over.
func (a *app) cleanRentals(ctx context.Context, c *cli.Client) {
	if files, err := a.rentalFiles(); err == nil {
		files.Clean(ctx, c)
	}
}

func costText(r gen.Rental) string { return fmt.Sprintf("%.2f %s", r.Cost, oneLine(r.Currency)) }

func rentalWaiting(r gen.Rental) string {
	if r.WaitingFor == nil {
		return "-"
	}
	return oneLine(*r.WaitingFor)
}

// rentalAge is how long the server exists or existed, in hours and minutes.
func rentalAge(r gen.Rental, now time.Time) string {
	if r.ServerCreatedAt == nil {
		return "-"
	}
	if r.EndedAt != nil {
		now = *r.EndedAt
	}
	d := max(now.Sub(*r.ServerCreatedAt), 0).Truncate(time.Minute)
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}

func (a *app) printRental(r gen.Rental) error {
	w := a.table()
	row := func(k, v string) { _, _ = fmt.Fprintf(w, "%s\t%s\n", k, v) }
	row("ID", r.Id.String())
	row("name", oneLine(r.Name))
	row("state", string(r.State))
	row("server", fmt.Sprintf("%s in %s", oneLine(r.ServerType), oneLine(r.Location)))
	row("age", rentalAge(r, time.Now()))
	row("price per hour", fmt.Sprintf("%.4f %s", r.PriceHourly, oneLine(r.Currency)))
	row("cost so far", costText(r))
	if r.EndedAt != nil {
		row("ended", timeText(r.EndedAt))
	} else {
		row("ends", timeText(r.EndsAt))
	}
	for i, t := range r.RunningTasks {
		key := ""
		if i == 0 {
			key = "running"
		}
		row(key, fmt.Sprintf("#%d %s", t.Number, oneLine(t.Title)))
	}
	row("waiting for", rentalWaiting(r))
	// Only the computer that started the rental knows the host key. It is the way in to save work by hand.
	if files, err := a.rentalFiles(); err == nil && r.State != gen.RentalEnded {
		if address, _, found, err := files.Read(r.Id); err == nil && found {
			row("connect", oneLine(cli.Machine{Address: address, KnownHosts: files.Path(r.Id)}.Command("")))
		}
	}
	return w.Flush()
}

func (a *app) rentalsStop() *cobra.Command {
	var stopRuns, noWait bool
	cmd := &cobra.Command{
		Use:   "stop <id|name> [--stop-runs] [--no-wait]",
		Short: "End a rental and follow the end",
		Long: "Ends a rental: its runner takes no new work, the live runs end, the work is checked, and the Windkraft server deletes the server with everything that belongs to it. --stop-runs stops the live runs instead of waiting for them.\n" +
			"The command follows the end and prints what it waits for. Ctrl-C or --no-wait stops only the command, not the end.\n" +
			"A server with work that is not pushed stays. Save the work, and the Windkraft server looks again within 10 minutes, or at once when you run the command again.\n" +
			"It needs neither hcloud nor ssh.\n" +
			"-o json prints the rental as the API returns it.",
		Example: "  windkraft rentals stop burst-1\n  windkraft rentals stop burst-1 --stop-runs --no-wait",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			r, err := c.FindRental(ctx, args[0])
			if err != nil {
				return err
			}
			if r.State != gen.RentalEnded {
				if r, err = c.StopRental(ctx, r.Id, stopRuns); err != nil {
					return err
				}
			}
			if !noWait {
				if r, err = a.followEnd(ctx, c, r); err != nil {
					return err
				}
			}
			a.cleanRentals(ctx, c)
			if a.output == "json" {
				return a.json(r)
			}
			if r.State == gen.RentalEnded {
				a.say("The rental %s is over. It cost %s.", oneLine(r.Name), costText(r))
				return nil
			}
			a.say("The rental %s ends. Follow it with: windkraft rentals status %s", oneLine(r.Name), oneLine(r.Name))
			return nil
		},
	}
	cmd.Flags().BoolVar(&stopRuns, "stop-runs", false, "stop the live runs instead of waiting for them")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "do not follow the end")
	return cmd
}

// followEnd prints what the end waits for until the rental is over.
func (a *app) followEnd(ctx context.Context, c *cli.Client, r gen.Rental) (gen.Rental, error) {
	last := ""
	for r.State != gen.RentalEnded {
		if r.WaitingFor != nil && *r.WaitingFor != last {
			last = *r.WaitingFor
			a.say("Waiting: %s", oneLine(last))
		}
		err := pause(ctx, rentalPoll)
		if err == nil {
			var next gen.Rental
			if next, err = c.GetRental(ctx, r.Id); err == nil {
				r = next
			}
		}
		if ctx.Err() != nil {
			return r, fmt.Errorf("stopped waiting: the Windkraft server goes on with the end, follow it with `windkraft rentals status %s`", oneLine(r.Name))
		}
		if err != nil {
			return r, err
		}
	}
	return r, nil
}
