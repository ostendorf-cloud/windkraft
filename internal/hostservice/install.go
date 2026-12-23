// SPDX-License-Identifier: Elastic-2.0

package hostservice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

// The places of the service. They are apart from the ones of the runner, so the removal of the
// runner keeps the service.
const (
	OptDir    = "/opt/windkraft-host"
	ConfigDir = "/etc/windkraft-host"
	UnitName  = "windkraft-host.service"
	UnitPath  = "/etc/systemd/system/" + UnitName
)

// ExitDeleted is the exit code of a service whose host was deleted. systemd does not restart it.
const ExitDeleted = 3

// Unit is the unit of the service.
const Unit = `[Unit]
Description=windkraft host service
Documentation=https://github.com/ostendorf-cloud/windkraft
Wants=network-online.target
After=network-online.target

[Service]
ExecStart=/opt/windkraft-host/current/windkraft-runner host-service run
Environment=HOME=/root
Restart=always
RestartSec=5
RestartPreventExitStatus=3

[Install]
WantedBy=multi-user.target
`

// Install is what enroll and uninstall change on the machine.
type Install struct {
	// Root is where the file system starts. Only a test sets another one.
	Root string
	// Systemctl runs systemctl.
	Systemctl func(ctx context.Context, args ...string) error
}

func (in Install) path(p string) string { return filepath.Join(in.Root, p) }

// Config is what the service reads at its start.
type Config struct{ Server, Token string }

// Load reads the configuration of the service.
func (in Install) Load() (Config, error) {
	var c Config
	for file, into := range map[string]*string{"server": &c.Server, "token": &c.Token} {
		data, err := os.ReadFile(in.path(ConfigDir + "/" + file)) //nolint:gosec // A file of the service.
		if err != nil {
			return Config{}, fmt.Errorf("read the configuration of the service: %w", err)
		}
		*into = strings.TrimSpace(string(data))
	}
	return c, nil
}

// Enroll makes the machine a host of the server: it keeps a token that still counts, else it
// exchanges the token of the command for one, and it writes and starts the unit.
func (in Install) Enroll(ctx context.Context, server, commandToken string) error {
	server = strings.TrimRight(server, "/")
	if err := config.ValidateServerURL(server); err != nil {
		return err
	}
	have, err := in.Load()
	keep := false
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case have.Server == server:
		if keep, err = counts(ctx, server, have.Token); err != nil {
			return err
		}
	}
	if !keep {
		if !token.Shape(commandToken, token.EnrollPrefix) {
			return errors.New("the token of the command is missing or has another form: copy the whole command from windkraft")
		}
		lasting, err := exchange(ctx, server, commandToken)
		if err != nil {
			return err
		}
		if err := in.write(ConfigDir, "server", server+"\n", 0o600); err != nil {
			return err
		}
		if err := in.write(ConfigDir, "token", lasting+"\n", 0o600); err != nil {
			return err
		}
	}
	if err := in.write(filepath.Dir(UnitPath), UnitName, Unit, 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", UnitName}, {"restart", UnitName}} {
		if err := in.Systemctl(ctx, args...); err != nil {
			return fmt.Errorf("systemctl %s: %w", strings.Join(args, " "), err)
		}
	}
	return nil
}

// write writes a file in place of the one there. The configuration folder is for root alone.
func (in Install) write(dir, name, content string, mode os.FileMode) error {
	full := in.path(dir)
	dirMode := os.FileMode(0o755)
	if dir == ConfigDir {
		dirMode = 0o700
	}
	if err := os.MkdirAll(full, dirMode); err != nil {
		return err
	}
	if dir == ConfigDir {
		if err := os.Chmod(full, dirMode); err != nil {
			return err
		}
	}
	path := filepath.Join(full, name)
	if have, err := os.ReadFile(path); err == nil && string(have) == content { //nolint:gosec // A file of the service.
		return os.Chmod(path, mode)
	}
	next := path + ".new"
	if err := os.WriteFile(next, []byte(content), mode); err != nil {
		return err
	}
	if err := os.Chmod(next, mode); err != nil {
		return err
	}
	return os.Rename(next, path)
}

// Uninstall removes the service and its files. The runner of the machine stays.
func (in Install) Uninstall(ctx context.Context) error {
	if _, err := os.Stat(in.path(UnitPath)); err == nil {
		if err := in.Systemctl(ctx, "disable", "--now", UnitName); err != nil {
			return fmt.Errorf("stop the service: %w", err)
		}
	}
	for _, p := range []string{UnitPath, ConfigDir, OptDir} {
		if err := os.RemoveAll(in.path(p)); err != nil {
			return fmt.Errorf("remove %s: %w", p, err)
		}
	}
	return in.Systemctl(ctx, "daemon-reload")
}

var client = &http.Client{Timeout: 30 * time.Second, CheckRedirect: noRedirect.CheckRedirect}

// counts reports whether the server still takes the token. A plain request to the endpoint of
// the connection is refused for its form when the token counts, and with 401 when it does not.
func counts(ctx context.Context, server, lasting string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/v1/runner/connect", nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+lasting)
	resp, err := client.Do(req)
	if err != nil {
		return false, fmt.Errorf("reach the server: %w", err)
	}
	_ = resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return false, nil
	case resp.StatusCode >= http.StatusInternalServerError, resp.StatusCode == http.StatusTooManyRequests:
		return false, fmt.Errorf("the server answered with the status %d: try again later", resp.StatusCode)
	}
	return true, nil
}

// exchange gives the server the token of the command and takes the lasting one.
func exchange(ctx context.Context, server, commandToken string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/v1/host-enrollments", bytes.NewReader(nil))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+commandToken)
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("reach the server: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return "", errors.New("the command is used or ended: make a new one in windkraft")
	}
	if resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("the server answered with the status %d", resp.StatusCode)
	}
	var out gen.HostEnrollment
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&out); err != nil {
		return "", fmt.Errorf("read the answer of the server: %w", err)
	}
	if !token.Shape(out.Token, token.HostPrefix) {
		return "", errors.New("the server sent no token of a host")
	}
	return out.Token, nil
}
