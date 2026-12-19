// SPDX-License-Identifier: Elastic-2.0

// Package cli holds what the command windkraft needs besides its commands: the
// settings, a client of the API and the errors it reports. The token comes
// from the environment or from a file, never from an argument, so it does not
// land in the history of the shell or in the list of processes.
package cli

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"runtime"
	"strings"
)

// Names of the environment variables.
const (
	EnvServer    = "WINDKRAFT_SERVER"
	EnvToken     = "WINDKRAFT_TOKEN"
	EnvTokenFile = "WINDKRAFT_TOKEN_FILE"
)

// Lookup reads an environment variable, like os.LookupEnv.
type Lookup func(string) (string, bool)

// Sources are the values of the flags. An empty value falls back to the
// environment.
type Sources struct {
	Server    string
	TokenFile string
}

// Config is what the client needs.
type Config struct {
	// Server is the base URL of the server, for example https://api.example.com.
	Server string
	// Token is the API token. It never appears in an error or in output.
	Token Secret
}

// Secret is a string that prints as a placeholder, so a log line or a %v of
// the settings never shows it.
type Secret string

// String hides the value.
func (Secret) String() string { return "[redacted]" }

// GoString hides the value.
func (Secret) GoString() string { return `"[redacted]"` }

// Resolve reads the settings. A flag wins over the environment. The token
// comes from WINDKRAFT_TOKEN, or from the file of the flag --token-file or of
// WINDKRAFT_TOKEN_FILE. The flag wins over the variable for the file.
func Resolve(flags Sources, lookup Lookup) (Config, error) {
	env := func(name string) string {
		v, _ := lookup(name)
		return strings.TrimSpace(v)
	}
	cfg := Config{Server: strings.TrimRight(pick(flags.Server, env(EnvServer)), "/")}

	var errs []error
	switch {
	case cfg.Server == "":
		errs = append(errs, errors.New("the server is required: --server or "+EnvServer))
	default:
		if err := validateServerURL(cfg.Server); err != nil {
			errs = append(errs, err)
		}
	}

	token, err := loadToken(flags.TokenFile, env)
	if err != nil {
		errs = append(errs, err)
	}
	cfg.Token = token
	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return cfg, nil
}

func pick(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// loadToken reads the token. A token file wins over the variable WINDKRAFT_TOKEN,
// because a file is the safer place and the person who names one means it.
func loadToken(flagFile string, env func(string) string) (Secret, error) {
	file := pick(flagFile, env(EnvTokenFile))
	var token string
	if file != "" {
		data, err := readTokenFile(file)
		if err != nil {
			return "", err
		}
		token = data
	} else {
		token = env(EnvToken)
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return "", errors.New("the token is required: " + EnvToken + ", or a file with --token-file or " + EnvTokenFile)
	}
	if strings.ContainsAny(token, "\r\n\x00 \t") {
		return "", errors.New("the token holds white space or control characters")
	}
	return Secret(token), nil
}

// maxTokenFile bounds what the client reads of a token file.
const maxTokenFile = 4096

// readTokenFile reads the token file. On a system with Unix permissions it
// refuses a file that group or others can read, like ssh does for a key.
func readTokenFile(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // The path is the token file the person named.
	if err != nil {
		return "", fmt.Errorf("read the token file: %w", err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("read the token file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("the token file %s is not a regular file", path)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("the token file %s can be read by others (mode %04o): run chmod 600 on it", path, info.Mode().Perm())
	}
	data, err := io.ReadAll(io.LimitReader(f, maxTokenFile+1))
	if err != nil {
		return "", fmt.Errorf("read the token file: %w", err)
	}
	if len(data) > maxTokenFile {
		return "", fmt.Errorf("the token file %s is too large", path)
	}
	return string(data), nil
}

// validateServerURL accepts https, and http for the loopback address only,
// because the token would travel in clear text otherwise.
func validateServerURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("the server URL is not a valid URL")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("the server URL must have no user info, query or fragment")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
		return errors.New("the server URL must use https: the token would travel in clear text")
	default:
		return fmt.Errorf("the server URL scheme %q is not https", u.Scheme)
	}
}
