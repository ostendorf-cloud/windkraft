// SPDX-License-Identifier: Elastic-2.0

// Package cli holds what the command windkraft needs besides its commands: the
// settings, a client of the API and the errors it reports. The settings come
// from flags, the environment or a context of the config file. The token comes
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
// environment and then to the context.
type Sources struct {
	Server    string
	TokenFile string
	Context   string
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

// Resolve reads the settings, the server and the token each on their own. A
// flag wins over the environment, and the environment over the context. The
// token comes from the file of --token-file or of WINDKRAFT_TOKEN_FILE, else
// from WINDKRAFT_TOKEN, else from the token file of the context. The config
// file is read only when one of the two is missing or a context is named.
func Resolve(flags Sources, lookup Lookup) (Config, error) {
	env := func(name string) string {
		v, _ := lookup(name)
		return strings.TrimSpace(v)
	}
	server := pick(flags.Server, env(EnvServer))
	tokenFile := pick(flags.TokenFile, env(EnvTokenFile))
	envToken := env(EnvToken)
	named := pick(flags.Context, env(EnvContext))
	noConfig := env(EnvNoConfig) != ""
	if noConfig && named != "" {
		return Config{}, fmt.Errorf("%s is set, so the context %q cannot be read", EnvNoConfig, named)
	}

	var selected selectedContext
	if !noConfig && (named != "" || server == "" || (tokenFile == "" && envToken == "")) {
		var err error
		if selected, err = selectContext(named, lookup); err != nil {
			return Config{}, err
		}
	}

	var errs []error
	cfg := Config{Server: strings.TrimRight(pick(server, selected.server), "/")}
	switch cfg.Server {
	case "":
		errs = append(errs, NotConfigured("server", noConfig))
	default:
		if err := validateServerURL(cfg.Server); err != nil {
			errs = append(errs, err)
		}
	}

	var token Secret
	var err error
	switch {
	case tokenFile != "" || envToken != "":
		token, err = loadToken(tokenFile, envToken, noConfig)
	case selected.tokenFile != "":
		token, err = CheckTokenFile(selected.tokenFile)
	case cfg.Server != "":
		// Without a server the first error already says how to set up both.
		err = NotConfigured("token", noConfig)
	}
	if err != nil {
		errs = append(errs, err)
	}
	cfg.Token = token
	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return cfg, nil
}

// NotConfigured says that a setting is missing and how to set it up. what
// names the setting. noConfig leaves out the context, which is not read then.
func NotConfigured(what string, noConfig bool) error {
	setEnv := "set " + EnvServer + " and " + EnvTokenFile
	if noConfig {
		return fmt.Errorf("no %s configured: %s (%s is set, so no context is read)", what, setEnv, EnvNoConfig)
	}
	return fmt.Errorf("no %s configured: run \"windkraft context create <name> --server <url>\", or %s", what, setEnv)
}

// selectedContext is what the context gives. Both are empty without one.
type selectedContext struct{ server, tokenFile string }

// selectContext reads the context named, or the current one for no name. A
// named context must exist.
func selectContext(named string, lookup Lookup) (selectedContext, error) {
	dir, err := ConfigDir(lookup, runtime.GOOS)
	if err != nil {
		if named != "" {
			return selectedContext{}, err
		}
		return selectedContext{}, nil
	}
	file, err := LoadFile(dir)
	if err != nil {
		return selectedContext{}, err
	}
	name := pick(named, file.Current)
	if name == "" {
		return selectedContext{}, nil
	}
	c, ok := file.Contexts[name]
	if !ok {
		return selectedContext{}, UnknownContext(name)
	}
	return selectedContext{server: c.Server, tokenFile: file.TokenPath(dir, name)}, nil
}

// UnknownContext says that no context has the name.
func UnknownContext(name string) error {
	return fmt.Errorf("there is no context %q: \"windkraft context list\" shows the contexts", name)
}

func pick(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// loadToken reads the token of a flag or of the environment. A token file wins
// over the variable WINDKRAFT_TOKEN, because a file is the safer place and the
// person who names one means it.
func loadToken(file, envToken string, noConfig bool) (Secret, error) {
	token := envToken
	if file != "" {
		data, err := readTokenFile(file)
		if err != nil {
			return "", err
		}
		token = data
	}
	if strings.TrimSpace(token) == "" {
		if file != "" {
			return "", fmt.Errorf("the token file %s is empty", file)
		}
		return "", NotConfigured("token", noConfig)
	}
	return CheckToken(token)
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
