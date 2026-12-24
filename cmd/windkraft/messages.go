// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// maxMessage is the most characters the API takes as a message.
const maxMessage = 100000

// sendPoll is how often send asks whether the turn is over. A test lowers it.
var sendPoll = 2 * time.Second

// turnResult is what `send --wait -o json` prints.
type turnResult struct {
	Message gen.OrchestratorMessage   `json:"message"`
	Turn    gen.OrchestratorTurn      `json:"turn"`
	Replies []gen.OrchestratorMessage `json:"replies"`
}

func (a *app) sendCommand() *cobra.Command {
	var (
		wait    bool
		timeout time.Duration
	)
	cmd := &cobra.Command{
		Use:   "send <text>",
		Short: "Write into the conversation",
		Long: "Writes one message, or the standard input for -, into the conversation and prints its ID. The orchestrator of the installation reads it; with the orchestrator off the server refuses it.\n" +
			"With --wait the command waits for the turn of the built-in orchestrator and prints what came of the message.",
		Example: "  windkraft send \"Fix the typo in the hint of the login page\"\n  windkraft send --wait \"What holds the next release back?\"",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			text := args[0]
			if text == "-" {
				var err error
				if text, err = a.readText("-", "message", maxMessage); err != nil {
					return err
				}
			}
			text = strings.TrimSpace(text)
			if text == "" {
				return usagef("the message is empty")
			}
			if n := utf8.RuneCountInString(text); n > maxMessage {
				return usagef("the message has %d characters: use at most %d", n, maxMessage)
			}
			if timeout <= 0 {
				return usagef("--timeout is %s: use a positive duration", timeout)
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			m, err := c.PostMessage(cmd.Context(), text)
			if err != nil {
				return err
			}
			if !wait {
				if a.output == "json" {
					return a.json(m)
				}
				_, _ = fmt.Fprintf(a.stdout, "message %s\n", m.Id)
				return nil
			}
			res, err := a.waitForTurn(cmd.Context(), c, m, timeout)
			if err != nil {
				return err
			}
			if res.Turn.State == gen.TurnFailed {
				return fmt.Errorf("message %s: the turn failed: %s", m.Id, turnFailure(res.Turn))
			}
			if a.output == "json" {
				return a.json(res)
			}
			a.printTurn(res)
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&wait, "wait", false, "wait for the turn and print what came of the message")
	f.DurationVar(&timeout, "timeout", 15*time.Minute, "how long --wait waits")
	return cmd
}

func turnFailure(t gen.OrchestratorTurn) string {
	for _, s := range []*string{t.FailureDetail, t.Comment} {
		if s != nil && *s != "" {
			return oneLine(printable(*s))
		}
	}
	return "no reason is stored"
}

// waitForTurn asks until the turn that took the message is over.
func (a *app) waitForTurn(ctx context.Context, c *cli.Client, m gen.OrchestratorMessage, timeout time.Duration) (turnResult, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	id := m.Id
	res := turnResult{Message: m, Replies: []gen.OrchestratorMessage{}}
	for {
		next, turn, err := turnOf(ctx, c, id)
		switch {
		case err != nil && ctx.Err() == nil:
			return res, err
		case err == nil:
			res.Message = next
			if turn != nil && cli.TurnOver(*turn) {
				res.Turn = *turn
				res.Replies, err = repliesOf(ctx, c, turn.Id)
				return res, err
			}
			if turn == nil {
				// A call the deadline cut off says nothing: the timeout below does.
				if err := stopped(ctx, c, next); err != nil && ctx.Err() == nil {
					return res, err
				}
			}
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return res, fmt.Errorf("no turn finished the message %s within %s: `windkraft messages` shows the result", id, timeout)
			}
			return res, ctx.Err()
		case <-time.After(sendPoll):
		}
	}
}

// turnOf returns the message and the turn that took it, or nil.
func turnOf(ctx context.Context, c *cli.Client, id uuid.UUID) (gen.OrchestratorMessage, *gen.OrchestratorTurn, error) {
	m, err := c.GetMessage(ctx, id)
	if err != nil || m.TurnId == nil {
		return m, nil, err
	}
	turns, err := c.ListOrchestratorTurns(ctx, 20)
	if err != nil {
		return m, nil, err
	}
	for _, t := range turns {
		if t.Id == *m.TurnId {
			// The message carries what came of the turn once it is over.
			if cli.TurnOver(t) {
				m, err = c.GetMessage(ctx, id)
			}
			return m, &t, err
		}
	}
	return m, nil, nil
}

// stopped says why no turn will take the message for now.
func stopped(ctx context.Context, c *cli.Client, m gen.OrchestratorMessage) error {
	o, err := c.GetOrchestrator(ctx)
	if err != nil {
		return err
	}
	switch {
	case o.Mode == gen.ModeExternal:
		return fmt.Errorf("message %s is stored: the orchestrator is a session outside, which answers in its own time", m.Id)
	case o.Mode == gen.ModeOff:
		return fmt.Errorf("message %s: the orchestrator was turned off", m.Id)
	case o.DailyLimitReachedUntil != nil:
		return fmt.Errorf("message %s is stored: the daily limit is reached until %s", m.Id, o.DailyLimitReachedUntil.UTC().Format(time.RFC3339))
	case o.LastFailure != nil && o.LastFailure.At.After(m.CreatedAt):
		return fmt.Errorf("message %s: the turn failed: %s", m.Id, oneLine(printable(o.LastFailure.Detail)))
	}
	return nil
}

// repliesOf returns what a turn wrote.
func repliesOf(ctx context.Context, c *cli.Client, turn uuid.UUID) ([]gen.OrchestratorMessage, error) {
	list, err := c.ListMessages(ctx, 50, "")
	if err != nil {
		return nil, err
	}
	out := []gen.OrchestratorMessage{}
	for _, m := range list {
		if m.Author == gen.AuthorOrchestrator && m.TurnId != nil && *m.TurnId == turn {
			out = append(out, m)
		}
	}
	return out, nil
}

// printable drops control characters, so text of an agent cannot steer the
// terminal.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			return -1
		}
		return r
	}, s)
}

func (a *app) printTurn(res turnResult) {
	_, _ = fmt.Fprintf(a.stdout, "message %s\n", res.Message.Id)
	for _, act := range res.Message.Actions {
		task := ""
		if act.Task != nil {
			task = fmt.Sprintf(" #%d %s", act.Task.Number, oneLine(printable(act.Task.Title)))
		}
		_, _ = fmt.Fprintf(a.stdout, "%s: %s%s\n", act.State, act.Operation, task)
		if act.Detail != nil {
			_, _ = fmt.Fprintf(a.stdout, "  %s\n", oneLine(printable(*act.Detail)))
		}
	}
	for _, r := range res.Replies {
		_, _ = fmt.Fprintf(a.stdout, "\n%s\n", printable(r.Body))
		for _, q := range r.Questions {
			_, _ = fmt.Fprintf(a.stdout, "\nwaits for you in the web app: %s %q\n", q.Kind, q.Title)
		}
	}
	if len(res.Message.Actions) == 0 && len(res.Replies) == 0 {
		_, _ = fmt.Fprintln(a.stdout, "The turn took no action and wrote nothing.")
	}
}

func (a *app) messagesCommand() *cobra.Command {
	var (
		limit  int
		search string
	)
	cmd := &cobra.Command{
		Use:     "messages",
		Short:   "List the conversation, newest first, or search it",
		Example: "  windkraft messages --limit 5\n  windkraft messages --search \"login page\"",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 1 {
				return usagef("--limit is %d: use 1 or more", limit)
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			list, err := c.ListMessages(cmd.Context(), limit, search)
			if err != nil {
				return err
			}
			if a.output == "json" {
				if list == nil {
					list = []gen.OrchestratorMessage{}
				}
				return a.json(list)
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "ID\tFROM\tRESULT\tMESSAGE")
			for _, m := range list {
				from := string(m.Author)
				if m.User != nil {
					from = m.User.GithubLogin
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", m.Id, from, oneLine(cli.WhatCameOf(m)), oneLine(shorten(printable(m.Body), 60)))
			}
			return w.Flush()
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 10, "most messages to list")
	cmd.Flags().StringVar(&search, "search", "", "only messages with every one of these words")
	return cmd
}

// shorten cuts a text to at most n characters and marks the cut.
func shorten(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
