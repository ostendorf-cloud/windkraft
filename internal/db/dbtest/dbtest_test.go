// SPDX-License-Identifier: Elastic-2.0

package dbtest

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestChooseSource(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		env       map[string]string
		installed string
		want      source
		compose   []string
	}{
		{"the variable wins over Compose", map[string]string{urlVariable: "postgres://h/db"}, "podman", sourceOutside, []string{"podman", "compose"}},
		{"Compose with the default engine", nil, "podman", sourceCompose, []string{"podman", "compose"}},
		{"Compose with the engine of COMPOSE", map[string]string{"COMPOSE": "docker compose"}, "docker", sourceCompose, []string{"docker", "compose"}},
		{"private without an engine", nil, "", sourcePrivate, []string{"podman", "compose"}},
		{"private although COMPOSE is set", map[string]string{"COMPOSE": "podman compose"}, "", sourcePrivate, []string{"podman", "compose"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lookPath := func(name string) (string, error) {
				if name == tt.installed {
					return "/usr/bin/" + name, nil
				}
				return "", errors.New("not found")
			}
			got, compose := chooseSource(func(k string) string { return tt.env[k] }, lookPath)
			if got != tt.want {
				t.Errorf("source = %d, want %d", got, tt.want)
			}
			if diff := cmp.Diff(tt.compose, compose); diff != "" {
				t.Errorf("compose command (-want +got):\n%s", diff)
			}
		})
	}
}

func TestInstanceURL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, admin, want string
	}{
		{
			"TCP with a password and a query",
			"postgres://user:p%40ss@db.example:6543/admin?sslmode=require&application_name=x",
			"postgres://user:p%40ss@db.example:6543/t_1?sslmode=require&application_name=x",
		},
		{
			"socket directory",
			"postgres://windkraft@/postgres?host=%2Ftmp%2Fpg&port=5432&sslmode=disable",
			"postgres://windkraft@/t_1?host=%2Ftmp%2Fpg&port=5432&sslmode=disable",
		},
		{
			"database named in the query",
			"postgresql://user@db.example?dbname=admin&sslmode=disable",
			"postgresql://user@db.example/t_1?sslmode=disable",
		},
		{
			"other parameters stay as written",
			"postgres://db.example/admin?application_name=a+b%20c&database=admin",
			"postgres://db.example/t_1?application_name=a+b%20c",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			admin, err := url.Parse(tt.admin)
			if err != nil {
				t.Fatal(err)
			}
			inst := &instance{admin: admin}
			if diff := cmp.Diff(tt.want, inst.url("t_1")); diff != "" {
				t.Errorf("url (-want +got):\n%s", diff)
			}
		})
	}
}

func TestStartOutsideRejects(t *testing.T) {
	t.Parallel()
	const secret = "s3cret"
	tests := []struct{ name, url string }{
		{"another scheme", "mysql://user:" + secret + "@db/x"},
		{"keyword form", "host=db password=" + secret},
		{"URL that does not parse", "postgres://user:" + secret + "@db:port/x"},
		{"setting pgx refuses", "postgres://user:" + secret + "@db/x?sslmode=sometimes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := startOutside(tt.url)
			if err == nil {
				t.Fatal("no error")
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("the error holds the password: %v", err)
			}
		})
	}
}
