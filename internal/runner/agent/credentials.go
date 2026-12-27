// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// MaxLoginFile bounds both status checks and renewal copies.
const MaxLoginFile = 1 << 20

// CodexCredential returns the kind of usable credential in a Codex file.
func CodexCredential(data []byte) string {
	kind, _ := parseCredential(data)
	return kind
}

// CodexCredentialID identifies changes to the effective secret without retaining it.
func CodexCredentialID(data []byte) [sha256.Size]byte {
	_, id := parseCredential(data)
	return id
}

func parseCredential(data []byte) (string, [sha256.Size]byte) {
	var auth struct {
		Mode   string `json:"auth_mode"`
		Key    string `json:"OPENAI_API_KEY"`
		Tokens struct {
			Access string `json:"access_token"`
		} `json:"tokens"`
	}
	if len(data) > MaxLoginFile || json.Unmarshal(data, &auth) != nil {
		return "", [sha256.Size]byte{}
	}
	if (auth.Mode == "" || auth.Mode == "apikey") && strings.TrimSpace(auth.Key) != "" {
		return KindAPIKey, sha256.Sum256([]byte(strings.TrimSpace(auth.Key)))
	}
	if (auth.Mode == "" || auth.Mode == "chatgpt" || auth.Mode == "chatgptAuthTokens") && strings.TrimSpace(auth.Tokens.Access) != "" {
		return KindSubscription, sha256.Sum256([]byte(strings.TrimSpace(auth.Tokens.Access)))
	}
	return "", [sha256.Size]byte{}
}

// CodexHome resolves the directory seen by a command with this environment.
func CodexHome(env []string) string {
	var home, dir string
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "HOME":
			home = v
		case "CODEX_HOME":
			dir = v
		}
	}
	if dir == "" && home != "" {
		dir = filepath.Join(home, ".codex")
	}
	return dir
}

func storedCodexKind(dir string) (string, bool) {
	if dir == "" {
		return "", false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", !os.IsNotExist(err)
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat("auth.json")
	if os.IsNotExist(err) {
		return "", false
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxLoginFile {
		return "", true
	}
	f, err := root.OpenFile("auth.json", os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", true
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || !os.SameFile(info, st) {
		return "", true
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxLoginFile+1))
	if err != nil {
		return "", true
	}
	return CodexCredential(data), true
}
