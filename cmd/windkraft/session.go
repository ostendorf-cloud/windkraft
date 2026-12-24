// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// waitPoll is how often `orchestrator wait` asks, and waitBackoff the longest
// pause while the server does not answer. A test shortens them.
var (
	waitPoll    = 5 * time.Second
	waitBackoff = time.Minute
)

// maxTurnFile is the most characters of a file of a turn. The server holds
// each part to its own, far smaller limit.
const maxTurnFile = 100_000

func (a *app) orchestratorWait() *cobra.Command {
	return &cobra.Command{
		Use:   "wait",
		Short: "Wait for the next turn of the orchestrator and print its brief",
		Long: "Waits until something is due for the orchestrator, prints the brief of the turn and ends. A session runs it in the background with the token of the orchestrator, in the mode Outside session.\n" +
			"The newest wait wins: an older one ends with an error. A turn whose notes were not saved is delivered again by the next wait, so start it only after save-notes.\n" +
			"A server that cannot be reached does not end it. -o json prints the turn with its ID, its events and the brief.",
		Example: "  windkraft orchestrator wait\n  windkraft orchestrator wait -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			var (
				wait  *uuid.UUID
				pause time.Duration
			)
			for {
				d, err := c.TakeTurn(cmd.Context(), wait)
				switch {
				case err != nil && cli.Temporary(err) && cmd.Context().Err() == nil:
					if pause == 0 {
						_, _ = fmt.Fprintln(a.stderr, "the server does not answer, trying again:", err)
						pause = waitPoll
					} else {
						pause = min(2*pause, waitBackoff)
					}
				case err != nil:
					return err
				case d.Turn != nil:
					if a.output == "json" {
						return a.json(d.Turn)
					}
					_, err := fmt.Fprintln(a.stdout, printable(d.Turn.Brief))
					return err
				default:
					first := wait == nil
					wait, pause = &d.WaitId, 0
					// The first question only registers the wait, so ask
					// again at once.
					if first {
						continue
					}
				}
				select {
				case <-cmd.Context().Done():
					return cmd.Context().Err()
				case <-time.After(max(pause, waitPoll)):
				}
			}
		},
	}
}

func (a *app) orchestratorBrief() *cobra.Command {
	return &cobra.Command{
		Use:     "brief",
		Short:   "Print the brief of a session outside without taking a turn",
		Long:    "Prints the brief with the state of now and changes nothing: the brief of the open turn, or what waits for the next one.\n-o json prints it as the API returns it.",
		Example: "  windkraft orchestrator brief",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client()
			if err != nil {
				return err
			}
			out, err := c.GetOrchestratorBrief(cmd.Context())
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			_, err = fmt.Fprintln(a.stdout, printable(out.Brief))
			return err
		},
	}
}

// turnFlag adds --turn to a command that writes into a turn.
func turnFlag(cmd *cobra.Command, turn *string) {
	cmd.Flags().StringVar(turn, "turn", "", "ID of the turn, as wait printed it")
}

func parseID(what, v string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(v))
	if err != nil {
		return uuid.Nil, usagef("%s is %q: use an ID", what, v)
	}
	return id, nil
}

// readJSON reads a JSON object from a file, or from the standard input for -.
// It is sent as it is, so the server refuses a field it does not know.
func (a *app) readJSON(path, what string) (json.RawMessage, error) {
	text, err := a.readText(path, what, maxTurnFile)
	if err != nil {
		return nil, err
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &object); err != nil || object == nil {
		return nil, usagef("the %s file holds no JSON object", what)
	}
	return json.RawMessage(text), nil
}

func (a *app) orchestratorMessage() *cobra.Command {
	var turn, bodyFile, file string
	cmd := &cobra.Command{
		Use:   "message",
		Short: "Write the message of a turn into the conversation",
		Long: "Writes one message per turn. --body-file takes the text. --file takes JSON with the text in body and, at most 5 of each, questions and cards, in the shape of the API.\n" +
			"-o json prints the message as the API returns it.",
		Example: "  windkraft orchestrator message --turn <id> --body-file answer.md\n  windkraft orchestrator message --turn <id> --file questions.json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			id, err := parseID("--turn", turn)
			if err != nil {
				return err
			}
			if (bodyFile == "") == (file == "") {
				return usagef("use --body-file or --file")
			}
			var in any
			if file != "" {
				in, err = a.readJSON(file, "message")
			} else {
				var text string
				text, err = a.readText(bodyFile, "message", maxTurnFile)
				in = gen.OrchestratorTurnMessage{Body: text}
			}
			if err != nil {
				return err
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			m, err := c.WriteTurnMessage(cmd.Context(), id, in)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(m)
			}
			_, _ = fmt.Fprintf(a.stdout, "message %s\n", m.Id)
			for _, q := range m.Questions {
				_, _ = fmt.Fprintf(a.stdout, "%s %s: %s\n", q.Kind, q.Id, oneLine(printable(q.Title)))
			}
			return nil
		},
	}
	turnFlag(cmd, &turn)
	cmd.Flags().StringVar(&bodyFile, "body-file", "", "file with the text of the message, or - for the standard input")
	cmd.Flags().StringVar(&file, "file", "", "file with the message as JSON, or - for the standard input")
	return cmd
}

func (a *app) orchestratorSaveNotes() *cobra.Command {
	var turn, file string
	cmd := &cobra.Command{
		Use:   "save-notes",
		Short: "Save the notes and end the turn",
		Long: "Ends the turn: what it was given counts as handled. --file takes JSON with text, open (id, text) and closed (id, reason). Every point that was open is in one of the two lists.\n" +
			"The same notes again change nothing. -o json prints the turn as the API returns it.",
		Example: "  windkraft orchestrator save-notes --turn <id> --file notes.json\n  echo '{\"text\":\"Nothing is open.\",\"open\":[],\"closed\":[]}' | windkraft orchestrator save-notes --turn <id> --file -",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			id, err := parseID("--turn", turn)
			if err != nil {
				return err
			}
			if file == "" {
				return usagef("--file is required")
			}
			in, err := a.readJSON(file, "notes")
			if err != nil {
				return err
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			t, err := c.SaveTurnNotes(cmd.Context(), id, in)
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(t)
			}
			_, err = fmt.Fprintf(a.stdout, "turn %s is %s\n", t.Id, t.State)
			return err
		},
	}
	turnFlag(cmd, &turn)
	cmd.Flags().StringVar(&file, "file", "", "file with the notes as JSON, or - for the standard input")
	return cmd
}

// parseAt reads a time in RFC 3339 or a duration from now.
func parseAt(v string, now time.Time) (time.Time, error) {
	if d, err := time.ParseDuration(v); err == nil {
		return now.Add(d).UTC(), nil
	}
	at, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, usagef("--at is %q: use a time such as 2026-01-02T15:04:05Z or a duration such as 2h", v)
	}
	return at, nil
}

func (a *app) orchestratorSetTime() *cobra.Command {
	var turn, at, note string
	cmd := &cobra.Command{
		Use:     "set-time",
		Short:   "Set a time at which the orchestrator looks again",
		Long:    "Sets a time, 5 minutes to 7 days from now, at most 10 open. The note is in the brief of the turn that the time starts.",
		Example: "  windkraft orchestrator set-time --turn <id> --at 2h --note \"Look at the deployment.\"",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			id, err := parseID("--turn", turn)
			if err != nil {
				return err
			}
			if at == "" || strings.TrimSpace(note) == "" {
				return usagef("--at and --note are required")
			}
			when, err := parseAt(at, time.Now())
			if err != nil {
				return err
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			out, err := c.SetTurnTime(cmd.Context(), id, gen.OrchestratorTimeSet{At: when, Note: note})
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			_, err = fmt.Fprintf(a.stdout, "time %s at %s\n", out.Id, when.Format(time.RFC3339))
			return err
		},
	}
	turnFlag(cmd, &turn)
	cmd.Flags().StringVar(&at, "at", "", "when: a time in RFC 3339 or a duration from now, such as 2h")
	cmd.Flags().StringVar(&note, "note", "", "what to look at then")
	return cmd
}

func (a *app) orchestratorDropTime() *cobra.Command {
	var turn string
	cmd := &cobra.Command{
		Use:     "drop-time <time id>",
		Short:   "Drop a time",
		Example: "  windkraft orchestrator drop-time --turn <id> <time id>",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID("--turn", turn)
			if err != nil {
				return err
			}
			at, err := parseID("the time", args[0])
			if err != nil {
				return err
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			if err := c.DropTurnTime(cmd.Context(), id, at); err != nil {
				return err
			}
			return a.done("dropped", at)
		},
	}
	turnFlag(cmd, &turn)
	return cmd
}

func (a *app) orchestratorCloseQuestion() *cobra.Command {
	var turn, reason string
	cmd := &cobra.Command{
		Use:     "close-question <question id>",
		Short:   "Close a question or a card that needs no answer any more",
		Example: "  windkraft orchestrator close-question --turn <id> <question id> --reason \"The person answered in a message.\"",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseID("--turn", turn)
			if err != nil {
				return err
			}
			question, err := parseID("the question", args[0])
			if err != nil {
				return err
			}
			if strings.TrimSpace(reason) == "" {
				return usagef("--reason is required")
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			if err := c.CloseTurnQuestion(cmd.Context(), id, question, reason); err != nil {
				return err
			}
			return a.done("closed", question)
		},
	}
	turnFlag(cmd, &turn)
	cmd.Flags().StringVar(&reason, "reason", "", "why it needs no answer; the person reads it")
	return cmd
}

// done prints the result of a write the server answers without a body.
func (a *app) done(what string, id uuid.UUID) error {
	if a.output == "json" {
		return a.json(map[string]uuid.UUID{what: id})
	}
	_, err := fmt.Fprintf(a.stdout, "%s %s\n", what, id)
	return err
}

func (a *app) orchestratorProposeRule() *cobra.Command {
	var project, rule string
	cmd := &cobra.Command{
		Use:   "propose-rule <text>",
		Short: "Propose a rule for the orchestrator; a person accepts it",
		Long: "Files a new rule, or with --rule a new text for an existing one, with the token of the orchestrator. It holds only after a person accepts it in the web app.\n" +
			"--log-reason is required: the person reads why.",
		Example: "  windkraft orchestrator propose-rule \"Ask before you cancel a task.\" --log-reason \"The person said so.\"",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var ruleID uuid.UUID
			if rule != "" {
				id, err := parseID("--rule", rule)
				if err != nil {
					return err
				}
				ruleID = id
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
			var out gen.OrchestratorRule
			if rule != "" {
				out, err = c.UpdateOrchestratorRule(cmd.Context(), ruleID, gen.OrchestratorRuleUpdate{Text: &args[0], ProjectId: projectID})
			} else {
				out, err = c.CreateOrchestratorRule(cmd.Context(), gen.OrchestratorRuleCreate{Text: args[0], ProjectId: projectID})
			}
			if err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(out)
			}
			_, err = fmt.Fprintf(a.stdout, "rule %s\n", out.Id)
			return err
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "ID or name of the project the rule is for")
	cmd.Flags().StringVar(&rule, "rule", "", "ID of the rule to change")
	return cmd
}
