// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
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

// Decode fields by exact name. Decoding straight into a map silently
// replaces duplicate fields, while Codex refuses to load them.
type fields map[string]json.RawMessage

func object(data []byte) fields {
	if !utf8.Valid(data) || !json.Valid(data) {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if first, err := d.Token(); err != nil || first != json.Delim('{') {
		return nil
	}
	out := fields{}
	for d.More() {
		name, err := d.Token()
		key, ok := name.(string)
		var raw json.RawMessage
		if err != nil || !ok || out[key] != nil || d.Decode(&raw) != nil {
			return nil
		}
		out[key] = raw
	}
	return out
}

func (f fields) present(key string) bool {
	return f[key] != nil && string(f[key]) != "null"
}

func (f fields) strings(keys ...string) bool {
	for _, key := range keys {
		if f.present(key) && f[key][0] != '"' {
			return false
		}
	}
	return f != nil
}

func (f fields) text(key string) string {
	var s string
	if json.Unmarshal(f[key], &s) != nil {
		return ""
	}
	return s
}

func parseCredential(data []byte) (string, [sha256.Size]byte) {
	var invalid [sha256.Size]byte
	if len(data) > MaxLoginFile {
		return "", invalid
	}
	auth := object(data)
	var refreshed time.Time
	if !auth.strings("auth_mode", "OPENAI_API_KEY") ||
		auth.present("last_refresh") && json.Unmarshal(auth["last_refresh"], &refreshed) != nil {
		return "", invalid
	}
	var access string
	if auth.present("tokens") {
		tokens := object(auth["tokens"])
		if !tokens.strings("access_token", "refresh_token", "account_id", "login_owner_id") ||
			!tokens.present("access_token") || !tokens.present("refresh_token") || !validIDToken(tokens.text("id_token")) {
			return "", invalid
		}
		if tokens.present("oauth_provenance") {
			p := object(tokens["oauth_provenance"])
			if !p.strings("issuer", "client_id") || !p.present("issuer") || !p.present("client_id") {
				return "", invalid
			}
		}
		access = strings.TrimSpace(tokens.text("access_token"))
	}
	mode := auth.text("auth_mode")
	if !auth.present("auth_mode") {
		mode = "chatgpt"
		if auth.present("OPENAI_API_KEY") {
			mode = "apikey"
		}
	}
	if key := strings.TrimSpace(auth.text("OPENAI_API_KEY")); mode == "apikey" && key != "" {
		return KindAPIKey, sha256.Sum256([]byte(key))
	}
	if (mode == "chatgpt" || mode == "chatgptAuthTokens") && access != "" {
		return KindSubscription, sha256.Sum256([]byte(access))
	}
	return "", invalid
}

// Codex decodes the claims when loading a file. The provider verifies the signature.
func validIDToken(id string) bool {
	parts := strings.Split(id, ".")
	if len(parts) != 3 || parts[0] == "" || parts[2] == "" || strings.ContainsAny(parts[1], "\r\n") {
		return false
	}
	payload, err := base64.RawURLEncoding.Strict().DecodeString(parts[1])
	claims := object(payload)
	if err != nil || !claims.strings("email") {
		return false
	}
	const profile = "https://api.openai.com/profile"
	if claims.present(profile) && !object(claims[profile]).strings("email") {
		return false
	}
	const auth = "https://api.openai.com/auth"
	if !claims.present(auth) {
		return true
	}
	a := object(claims[auth])
	flag := string(a["chatgpt_account_is_fedramp"])
	return a.strings("chatgpt_plan_type", "chatgpt_user_id", "user_id", "chatgpt_account_id") &&
		(flag == "" || flag == "true" || flag == "false")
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

// CodexKeyring reports whether Codex uses only the system keyring.
// Codex uses the canonical home as the keyring account identifier.
func CodexKeyring(dir string) bool {
	if dir == "" {
		return false
	}
	data, err := os.ReadFile(filepath.Join(dir, "config.toml")) //nolint:gosec // the configuration of this login
	var cfg struct {
		Store string `toml:"cli_auth_credentials_store"`
	}
	return err == nil && toml.Unmarshal(data, &cfg) == nil && cfg.Store == "keyring"
}

func storedCodexKind(dir string) (string, bool) {
	if dir == "" || CodexKeyring(dir) {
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
