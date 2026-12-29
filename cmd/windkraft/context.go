// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

// maxTokenInput bounds what context create reads of the standard input.
const maxTokenInput = 8192

func (a *app) contextCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "context",
		Short: "Create, list, choose, show and delete the contexts of the config file",
		Long: "A context is a server and a file with the token for it, under a name. The other commands use the current context when flags and environment give no server or token.\n" +
			"The config file is config.yaml in $XDG_CONFIG_HOME/windkraft, else in ~/.config/windkraft, on Windows in %AppData%\\windkraft. It never holds a token.\n" +
			"These commands call no server. They refuse to run when " + cli.EnvNoConfig + " is set.",
		Args: cobra.NoArgs,
		RunE: helpRun,
	}
	cmd.AddCommand(a.contextCreate(), a.contextList(), a.contextUse(), a.contextShow(), a.contextDelete())
	return cmd
}

// contexts reads the config file for a context command.
func (a *app) contexts() (string, cli.File, error) {
	if a.output != "text" && a.output != "json" {
		return "", cli.File{}, usagef("--output is %q: use text or json", a.output)
	}
	if v, _ := a.lookup(cli.EnvNoConfig); strings.TrimSpace(v) != "" {
		return "", cli.File{}, usagef("%s is set, so the config directory is not used", cli.EnvNoConfig)
	}
	dir, err := cli.ConfigDir(a.lookup, runtime.GOOS)
	if err != nil {
		return "", cli.File{}, usageError{err}
	}
	file, err := cli.LoadFile(dir)
	if err != nil {
		return "", cli.File{}, usageError{err}
	}
	return dir, file, nil
}

func oneName(command string, args []string) (string, error) {
	if len(args) != 1 {
		return "", usagef("context %s takes one name", command)
	}
	return args[0], nil
}

func (a *app) contextCreate() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "create <name> --server <url>",
		Short: "Create a context and store its token",
		Long: "Reads the token from the standard input, or asks for it without showing it when the input is a terminal. It writes the token to tokens/<name> in the config directory, readable by you only.\n" +
			"The first context becomes the current one. --force replaces a context of the same name.",
		Example: "  windkraft context create prod --server https://api.example.com\n" +
			"  cat token.txt | windkraft context create prod --server https://api.example.com --force",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			name, err := oneName("create", args)
			if err != nil {
				return err
			}
			if err := cli.ValidName(name); err != nil {
				return usageError{err}
			}
			if a.flags.Server == "" {
				return usagef("--server is required")
			}
			server, err := cli.CheckServer(a.flags.Server)
			if err != nil {
				return usageError{err}
			}
			if a.flags.TokenFile != "" {
				return usagef("context create reads the token from the standard input: leave --token-file out")
			}
			dir, file, err := a.contexts()
			if err != nil {
				return err
			}
			if err := free(file, name, force); err != nil {
				return err
			}
			input, err := a.readToken(cmd.Context())
			if err != nil {
				return err
			}
			token, err := cli.CheckToken(input)
			if err != nil {
				return usageError{err}
			}
			path, err := cli.WriteToken(dir, name, token)
			if err != nil {
				return err
			}
			if file.Contexts == nil {
				file.Contexts = map[string]cli.Context{}
			}
			file.Contexts[name] = cli.Context{Server: server, TokenFile: path}
			first := file.Current == ""
			if first {
				file.Current = name
			}
			if err := file.Save(dir); err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(contextRow{Name: name, Server: server, TokenFile: path, Current: file.Current == name})
			}
			_, _ = fmt.Fprintf(a.stdout, "Context %s created.\n", name)
			if first {
				_, _ = fmt.Fprintf(a.stdout, "It is the current context.\n")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "replace a context of the same name")
	return cmd
}

// free tells whether a context of this name may be written. Names that differ
// in case only would share a token file on macOS and Windows.
func free(file cli.File, name string, force bool) error {
	for other := range file.Contexts {
		if other != name && strings.EqualFold(other, name) {
			return usagef("the context %s differs from %s in case only", name, other)
		}
	}
	if _, ok := file.Contexts[name]; ok && !force {
		return usagef("the context %s exists: --force replaces it", name)
	}
	return nil
}

// readToken reads the token from the standard input. On a terminal it asks for
// it and does not show what is typed.
func (a *app) readToken(ctx context.Context) (token string, err error) {
	var restore func() error
	if f, ok := a.stdin.(*os.File); ok {
		restore, err = hideInput(f)
		if err != nil {
			return "", fmt.Errorf("prepare terminal for token input: %w", err)
		}
	}
	if restore == nil {
		data, err := io.ReadAll(io.LimitReader(a.stdin, maxTokenInput))
		if err != nil {
			return "", fmt.Errorf("read the token: %w", err)
		}
		return string(data), nil
	}
	stop := catchPromptSIGPIPE()
	defer stop()
	defer func() {
		if restoreErr := restore(); restoreErr != nil {
			token = ""
			err = errors.Join(err, fmt.Errorf("restore the terminal: %w", restoreErr))
		}
		_, _ = fmt.Fprintln(a.stderr)
	}()
	if _, err := fmt.Fprint(a.stderr, "Token: "); err != nil {
		return "", fmt.Errorf("write the token prompt: %w", err)
	}
	if ctx.Err() != nil {
		return "", errors.New("canceled")
	}
	// A terminal read can outlive cancellation. Only the caller changes its mode.
	type input struct {
		line string
		err  error
	}
	read := make(chan input, 1)
	go func() {
		line, err := bufio.NewReader(a.stdin).ReadString('\n')
		read <- input{line, err}
	}()
	select {
	case in := <-read:
		if ctx.Err() != nil {
			return "", errors.New("canceled")
		}
		if in.err != nil && (!errors.Is(in.err, io.EOF) || in.line == "") {
			return "", fmt.Errorf("read the token: %w", in.err)
		}
		return in.line, nil
	case <-ctx.Done():
		return "", errors.New("canceled")
	}
}

// contextRow is a context in the output of list and create.
type contextRow struct {
	Name      string `json:"name"`
	Server    string `json:"server"`
	TokenFile string `json:"token_file"`
	Current   bool   `json:"current"`
}

func (a *app) contextList() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Short:   "List the contexts and mark the current one",
		Example: "  windkraft context list\n  windkraft context list -o json",
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			dir, file, err := a.contexts()
			if err != nil {
				return err
			}
			rows := []contextRow{}
			for _, name := range slices.Sorted(maps.Keys(file.Contexts)) {
				rows = append(rows, contextRow{Name: name, Server: file.Contexts[name].Server, TokenFile: file.TokenPath(dir, name), Current: name == file.Current})
			}
			if a.output == "json" {
				return a.json(rows)
			}
			if len(rows) == 0 {
				_, _ = fmt.Fprintln(a.stdout, "No contexts. \"windkraft context create <name> --server <url>\" creates one.")
				return nil
			}
			w := a.table()
			_, _ = fmt.Fprintln(w, "CURRENT\tNAME\tSERVER")
			for _, r := range rows {
				mark := ""
				if r.Current {
					mark = "*"
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", mark, r.Name, oneLine(r.Server))
			}
			return w.Flush()
		},
	}
}

func (a *app) contextUse() *cobra.Command {
	return &cobra.Command{
		Use:     "use <name>",
		Short:   "Make a context the current one",
		Example: "  windkraft context use prod",
		Args:    cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			name, err := oneName("use", args)
			if err != nil {
				return err
			}
			dir, file, err := a.contexts()
			if err != nil {
				return err
			}
			if _, ok := file.Contexts[name]; !ok {
				return usageError{cli.UnknownContext(name)}
			}
			file.Current = name
			if err := file.Save(dir); err != nil {
				return err
			}
			if a.output == "json" {
				return a.json(contextRow{Name: name, Server: file.Contexts[name].Server, TokenFile: file.TokenPath(dir, name), Current: true})
			}
			_, _ = fmt.Fprintf(a.stdout, "Context %s is now current.\n", name)
			return nil
		},
	}
}

func (a *app) contextShow() *cobra.Command {
	return &cobra.Command{
		Use:   "show [<name>]",
		Short: "Show a context and check its token file",
		Long: "Shows the server and the token file of the context named, else of the one of --context or " + cli.EnvContext + ", else of the current one.\n" +
			"token check is ok, or says what is wrong with the file. The token is never printed.",
		Example: "  windkraft context show\n  windkraft context show prod -o json",
		Args:    cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) > 1 {
				return usagef("context show takes at most one name")
			}
			dir, file, err := a.contexts()
			if err != nil {
				return err
			}
			env, _ := a.lookup(cli.EnvContext)
			name := a.flags.Context
			if name == "" {
				name = strings.TrimSpace(env)
			}
			if len(args) == 1 {
				name = args[0]
			}
			if name == "" {
				name = file.Current
			}
			if name == "" {
				return usageError{cli.NotConfigured("context", false)}
			}
			c, ok := file.Contexts[name]
			if !ok {
				return usageError{cli.UnknownContext(name)}
			}
			path := file.TokenPath(dir, name)
			check := "ok"
			if _, err := cli.CheckTokenFile(path); err != nil {
				check = err.Error()
			}
			if a.output == "json" {
				return a.json(struct {
					Name       string `json:"name"`
					Server     string `json:"server"`
					TokenFile  string `json:"token_file"`
					TokenCheck string `json:"token_check"`
				}{name, c.Server, path, check})
			}
			w := a.table()
			_, _ = fmt.Fprintf(w, "name\t%s\n", name)
			_, _ = fmt.Fprintf(w, "server\t%s\n", oneLine(c.Server))
			_, _ = fmt.Fprintf(w, "token file\t%s\n", oneLine(path))
			_, _ = fmt.Fprintf(w, "token check\t%s\n", oneLine(check))
			return w.Flush()
		},
	}
}

func (a *app) contextDelete() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a context",
		Long: "Removes the context from the config file. It deletes the token file only when that is tokens/<name> in the config directory, the one context create wrote. A file you named yourself stays.\n" +
			"Deleting the current context leaves none current. The token stays valid: revoke it in the settings of the web app.",
		Example: "  windkraft context delete prod",
		Args:    cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			name, err := oneName("delete", args)
			if err != nil {
				return err
			}
			dir, file, err := a.contexts()
			if err != nil {
				return err
			}
			c, ok := file.Contexts[name]
			if !ok {
				return usageError{cli.UnknownContext(name)}
			}
			own := cli.OwnTokenPath(dir, name)
			remove := c.TokenFile == "" || filepath.Clean(file.TokenPath(dir, name)) == own
			delete(file.Contexts, name)
			if file.Current == name {
				file.Current = ""
			}
			if err := file.Save(dir); err != nil {
				return err
			}
			if remove {
				if err := os.Remove(own); err != nil && !errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("delete the token file: %w", err)
				}
			}
			if a.output == "json" {
				return a.json(struct {
					Name string `json:"name"`
				}{name})
			}
			_, _ = fmt.Fprintf(a.stdout, "Context %s deleted.\n", name)
			return nil
		},
	}
}
