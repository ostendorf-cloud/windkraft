// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// maxMessage is the most characters the API takes as a message.
const maxMessage = 4000

// sendPoll is how often send asks whether the sorting is over. A test lowers it.
var sendPoll = 2 * time.Second

func (a *app) sendCommand() *cobra.Command {
	var (
		noWait  bool
		timeout time.Duration
	)
	cmd := &cobra.Command{
		Use:   "send <text>",
		Short: "Send a message that windkraft sorts into a task or a chat",
		Long: "Sends one message, or the standard input for -. A short agent run sorts it: a small, clear change or bug becomes a task that starts at once, a new subject opens a chat, and a message that fits an open chat is added to it.\n" +
			"The command waits until the sorting is over and prints what happened. With --no-wait it prints the ID of the message and returns, and `windkraft messages` shows the result later.",
		Example: "  windkraft send \"Fix the typo in the hint of the login page\"\n  windkraft send --no-wait \"Billing per project\"",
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
			if !noWait {
				if m, err = a.waitForSorting(cmd.Context(), c, m, timeout); err != nil {
					return err
				}
			}
			if a.output == "json" {
				return a.json(m)
			}
			switch {
			case noWait:
				_, _ = fmt.Fprintf(a.stdout, "message %s\n", m.Id)
			case m.State == gen.MessageStateFailed:
				return fmt.Errorf("%s", cli.WhatHappened(m))
			default:
				_, _ = fmt.Fprintf(a.stdout, "%s  (message %s)\n", sorted(m), m.Id)
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&noWait, "no-wait", false, "print the ID of the message and return before it is sorted")
	f.DurationVar(&timeout, "timeout", 5*time.Minute, "how long to wait for the sorting")
	return cmd
}

// waitForSorting asks for the message until its sorting is over or the time is up.
func (a *app) waitForSorting(ctx context.Context, c *cli.Client, m gen.Message, timeout time.Duration) (gen.Message, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	id := m.Id
	for !cli.Sorted(m) {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return m, fmt.Errorf("the message %s is still being sorted after %s: `windkraft messages` shows the result", id, timeout)
			}
			return m, ctx.Err()
		case <-time.After(sendPoll):
		}
		next, err := c.GetMessage(ctx, id)
		if err != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				continue
			}
			return m, err
		}
		m = next
	}
	return m, nil
}

func (a *app) messagesCommand() *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:     "messages",
		Short:   "List your newest messages and what became of them",
		Example: "  windkraft messages --limit 5",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 1 {
				return usagef("--limit is %d: use 1 or more", limit)
			}
			c, err := a.client()
			if err != nil {
				return err
			}
			list, err := c.ListMessages(cmd.Context(), limit)
			if err != nil {
				return err
			}
			if a.output == "json" {
				if list == nil {
					list = []gen.Message{}
				}
				return a.json(list)
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "ID\tRESULT\tMESSAGE")
			for _, m := range list {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", m.Id, oneLine(cli.WhatHappened(m)), oneLine(shorten(m.Body, 60)))
			}
			return w.Flush()
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 10, "most messages to list")
	return cmd
}

// shorten cuts a text to at most n characters and marks the cut.
func shorten(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// sorted says in a sentence what the sorting did with a message that is sorted.
func sorted(m gen.Message) string {
	switch what := cli.WhatHappened(m); {
	case strings.HasPrefix(what, "task "):
		return "Sorted into " + what
	case strings.HasPrefix(what, "new chat "):
		return "Opened " + strings.TrimPrefix(what, "new ")
	case strings.HasPrefix(what, "added to "):
		return "Added to " + strings.TrimPrefix(what, "added to ")
	default:
		return what
	}
}
