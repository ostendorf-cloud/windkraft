// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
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
	var auth map[string]json.RawMessage
	var invalid [sha256.Size]byte
	if len(data) > MaxLoginFile || json.Unmarshal(data, &auth) != nil {
		return "", invalid
	}
	var mode, key string
	var refreshed time.Time
	for name, target := range map[string]any{"auth_mode": &mode, "OPENAI_API_KEY": &key, "last_refresh": &refreshed} {
		if raw, ok := auth[name]; ok && json.Unmarshal(raw, target) != nil {
			return "", invalid
		}
	}
	var access string
	if raw, ok := auth["tokens"]; ok && string(raw) != "null" {
		var tokens map[string]json.RawMessage
		var id string
		var refresh, account *string
		if json.Unmarshal(raw, &tokens) != nil || json.Unmarshal(tokens["access_token"], &access) != nil || string(tokens["access_token"]) == "null" ||
			json.Unmarshal(tokens["refresh_token"], &refresh) != nil || refresh == nil ||
			json.Unmarshal(tokens["id_token"], &id) != nil || !validIDToken(id) {
			return "", invalid
		}
		if raw, ok := tokens["account_id"]; ok && json.Unmarshal(raw, &account) != nil {
			return "", invalid
		}
	}
	key, access = strings.TrimSpace(key), strings.TrimSpace(access)
	if (mode == "apikey" || mode == "") && key != "" {
		return KindAPIKey, sha256.Sum256([]byte(key))
	}
	if (mode == "" || mode == "chatgpt" || mode == "chatgptAuthTokens") && access != "" {
		return KindSubscription, sha256.Sum256([]byte(access))
	}
	return "", invalid
}

// Codex decodes the claims when loading a file. The provider verifies the signature.
func validIDToken(id string) bool {
	parts := strings.Split(id, ".")
	if len(parts) != 3 || parts[0] == "" || parts[2] == "" {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	var claims map[string]json.RawMessage
	return err == nil && json.Unmarshal(payload, &claims) == nil && claims != nil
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
