// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
)

// shippedBoundary is newBoundary as it ships: Go sets package variables before
// an init replaces newBoundary for the tests.
var shippedBoundary = newBoundary

func TestTheShippedRunnerUsesTheBoxOfTheSystem(t *testing.T) {
	got, want := reflect.TypeOf(shippedBoundary()), reflect.TypeOf(boundary.New())
	if got != want {
		t.Errorf("the shipped box is %v, want %v", got, want)
	}
}

func TestTheOptionsHoldTheBoxAndHideTheSecrets(t *testing.T) {
	previous := newBoundary
	newBoundary = func() boundary.Boundary { return noBox{} }
	t.Cleanup(func() { newBoundary = previous })

	secrets, workDir := t.TempDir(), t.TempDir()
	tokenFile := filepath.Join(secrets, "token")
	if err := os.WriteFile(tokenFile, []byte("secret-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	flags := config.Sources{ServerURL: "https://windkraft.example.com", TokenFile: tokenFile, WorkDir: workDir}
	noEnvironment := func(string) (string, bool) { return "", false }

	for _, tt := range []struct {
		name    string
		options func(t *testing.T) runner.Options
		hidden  []string
	}{
		{name: "run", hidden: []string{secrets}, options: func(t *testing.T) runner.Options {
			cfg, err := config.Resolve(flags, config.File{}, noEnvironment)
			if err != nil {
				t.Fatal(err)
			}
			return runOptions(cfg, "wss://windkraft.example.com", nil, nil, slog.New(slog.DiscardHandler))
		}},
		{name: "check --run", hidden: []string{secrets, workDir}, options: func(t *testing.T) runner.Options {
			s := smokeSettings{workDir: workDir}
			var err error
			if s.readPaths, s.secretFiles, err = config.BoxPaths(flags, config.File{}, noEnvironment, workDir); err != nil {
				t.Fatal(err)
			}
			return s.options(nil, nil)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := tt.options(t)
			if _, ok := o.Boundary.(noBox); !ok {
				t.Errorf("Boundary = %#v, want the one of newBoundary", o.Boundary)
			}
			for _, dir := range tt.hidden {
				if !slices.Contains(o.HidePaths, dir) {
					t.Errorf("HidePaths = %v, want %s in it", o.HidePaths, dir)
				}
			}
		})
	}
}
