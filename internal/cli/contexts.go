// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Names of the environment variables of the contexts.
const (
	EnvContext = "WINDKRAFT_CONTEXT"
	// EnvNoConfig makes the command ignore the config directory. The runner sets
	// it, so a run never uses a context of the person who runs the host.
	EnvNoConfig = "WINDKRAFT_NO_CONFIG"
)

// The names inside the config directory.
const (
	configName  = "config.yaml"
	tokensDir   = "tokens"
	legacyToken = "token"
)

// File is the config file: named contexts, one of them the current one. It
// never holds a token.
type File struct {
	Current  string             `yaml:"current,omitempty"`
	Contexts map[string]Context `yaml:"contexts,omitempty"`
}

// Context is a server and the file with the token for it.
type Context struct {
	Server    string `yaml:"server,omitempty"`
	TokenFile string `yaml:"token_file,omitempty"`
}

// ConfigDir is the directory of the config file and the token files. goos is
// runtime.GOOS. It reads the environment through lookup only.
func ConfigDir(lookup Lookup, goos string) (string, error) {
	env := func(name string) string {
		v, _ := lookup(name)
		return v
	}
	if dir := env("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "windkraft"), nil
	}
	name, below := "HOME", []string{".config", "windkraft"}
	if goos == "windows" {
		name, below = "AppData", []string{"windkraft"}
	}
	base := env(name)
	if base == "" {
		return "", fmt.Errorf("the config directory is unknown: set XDG_CONFIG_HOME to an absolute path, or %s", name)
	}
	dir, err := filepath.Abs(filepath.Join(append([]string{base}, below...)...))
	if err != nil {
		return "", fmt.Errorf("the config directory: %w", err)
	}
	return dir, nil
}

// ConfigPath is the config file inside the config directory.
func ConfigPath(dir string) string { return filepath.Join(dir, configName) }

var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// ValidName checks the name of a context. The name becomes a file name.
func ValidName(name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("the context name %q is not valid: use 1 to 63 letters, digits, dots, hyphens or underscores, starting with a letter or a digit", name)
	}
	return nil
}

// CheckServer checks a server address and drops its trailing slashes.
func CheckServer(raw string) (string, error) {
	server := strings.TrimRight(strings.TrimSpace(raw), "/")
	if err := validateServerURL(server); err != nil {
		return "", err
	}
	return server, nil
}

var quoted = regexp.MustCompile("`[^`]*`")

// LoadFile reads the config file of dir. A missing file holds no contexts. An
// unknown field is an error, so a token written into the file is refused.
func LoadFile(dir string) (File, error) {
	path := ConfigPath(dir)
	data, err := os.ReadFile(path) //nolint:gosec // The config file of the person who runs the command.
	if errors.Is(err, fs.ErrNotExist) {
		return File{}, nil
	}
	if err != nil {
		return File{}, fmt.Errorf("read the config file: %w", err)
	}
	var f File
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		// The decoder quotes the value it cannot use, which can be a token put there by mistake.
		return File{}, fmt.Errorf("the config file %s holds current and contexts with server and token_file, and never a token: %s", path, quoted.ReplaceAllString(err.Error(), "a value"))
	}
	for name, c := range f.Contexts {
		if err := ValidName(name); err != nil {
			return File{}, fmt.Errorf("the config file %s: %w", path, err)
		}
		if c.Server == "" {
			continue
		}
		server, err := CheckServer(c.Server)
		if err != nil {
			return File{}, fmt.Errorf("the config file %s, context %s: %w", path, name, err)
		}
		c.Server = server
		f.Contexts[name] = c
	}
	return f, nil
}

// Save writes the config file of dir, readable by its owner only.
func (f File) Save(dir string) error {
	data, err := yaml.Marshal(f)
	if err != nil {
		return fmt.Errorf("write the config file: %w", err)
	}
	if err := writePrivate(ConfigPath(dir), data); err != nil {
		return fmt.Errorf("write the config file: %w", err)
	}
	return nil
}

// OwnTokenPath is the token file that WriteToken writes for a context.
func OwnTokenPath(dir, name string) string { return filepath.Join(dir, tokensDir, name) }

// TokenPath is the token file of a context: the one the config names, else the
// file of the context below tokens, else the file token of the directory. It
// is empty when there is none.
func (f File) TokenPath(dir, name string) string {
	if path := f.Contexts[name].TokenFile; path != "" {
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		return path
	}
	for _, path := range []string{OwnTokenPath(dir, name), filepath.Join(dir, legacyToken)} {
		// A file that cannot be looked at counts, so that reading it says why.
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			return path
		}
	}
	return ""
}

// CheckTokenFile reads a token file of a context with every check of a token
// file and of a token. The error never holds the token.
func CheckTokenFile(path string) (Secret, error) {
	if path == "" {
		return "", errors.New("there is no token file")
	}
	data, err := readTokenFile(path)
	if err != nil {
		return "", err
	}
	token, err := CheckToken(data)
	if err != nil {
		return "", fmt.Errorf("the token file %s: %w", path, err)
	}
	return token, nil
}

// CheckToken trims a token and checks that it can travel in a header.
func CheckToken(token string) (Secret, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return "", errors.New("the token is empty")
	}
	if strings.ContainsAny(token, "\r\n\x00 \t") {
		return "", errors.New("the token holds white space or control characters")
	}
	return Secret(token), nil
}

// WriteToken writes the token of a context, readable by its owner only, and
// returns the path of the file.
func WriteToken(dir, name string, token Secret) (string, error) {
	if err := ValidName(name); err != nil {
		return "", err
	}
	// The file has to stay readable: readTokenFile reads no more than this.
	if len(token) >= maxTokenFile {
		return "", errors.New("the token is too long")
	}
	path := OwnTokenPath(dir, name)
	if err := writePrivate(path, []byte(string(token)+"\n")); err != nil {
		return "", fmt.Errorf("write the token file: %w", err)
	}
	return path, nil
}

// writePrivate writes a file with mode 0600 through a temporary file of the
// same directory and a rename, so a reader never sees half of it. Directories
// it creates have mode 0700.
func writePrivate(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// CreateTemp creates the file with mode 0600.
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
