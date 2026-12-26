// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// A sessionReader reads the requests of one agent program from its session
// files. files names the files of a session, and read returns the requests of
// the complete lines of one file from an offset on, with the offset after them.
// The format belongs to the program and can change with any release of it.
type sessionReader interface {
	files(main string) ([]string, error)
	read(path string, offset int64) ([]gen.ExternalUsageRequest, int64, error)
}

// claudeSessions reads the session files of Claude Code: one JSON object a
// line, and the files of the subagents below the folder of the session.
type claudeSessions struct{}

// files also looks into the folders below subagents, where the agents of a
// workflow can be.
func (claudeSessions) files(main string) ([]string, error) {
	sub := filepath.Join(strings.TrimSuffix(main, filepath.Ext(main)), "subagents")
	out := []string{main}
	err := filepath.WalkDir(sub, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !e.IsDir() && filepath.Ext(path) == ".jsonl" {
			out = append(out, path)
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return out, err
}

// claudeLine holds the fields of a line that are read. Everything else of a
// line, the content above all, is never decoded.
type claudeLine struct {
	Type      string `json:"type"`
	RequestID string `json:"requestId"`
	SessionID string `json:"sessionId"`
	Timestamp string `json:"timestamp"`
	Message   *struct {
		Model string `json:"model"`
		Usage *struct {
			Input      int64 `json:"input_tokens"`
			Output     int64 `json:"output_tokens"`
			CacheRead  int64 `json:"cache_read_input_tokens"`
			CacheWrite int64 `json:"cache_creation_input_tokens"`
			ByLifetime *struct {
				Short int64 `json:"ephemeral_5m_input_tokens"`
				Long  int64 `json:"ephemeral_1h_input_tokens"`
			} `json:"cache_creation"`
		} `json:"usage"`
	} `json:"message"`
}

// syntheticModel marks a message the program wrote itself: no request.
const syntheticModel = "<synthetic>"

func hashID(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

// request is the request a line holds. A line the server would refuse is left
// out, so that it cannot hold up the lines after it.
func (l claudeLine) request(session string) (gen.ExternalUsageRequest, bool) {
	var out gen.ExternalUsageRequest
	if l.Type != "assistant" || l.RequestID == "" || l.Message == nil || l.Message.Usage == nil {
		return out, false
	}
	model, u := l.Message.Model, l.Message.Usage
	if model == "" || model == syntheticModel || utf8.RuneCountInString(model) > 200 || strings.ContainsFunc(model, unicode.IsControl) {
		return out, false
	}
	at, err := time.Parse(time.RFC3339Nano, l.Timestamp)
	if err != nil {
		return out, false
	}
	// Without the split of the cache writes all of them are short ones.
	short, long := u.CacheWrite, int64(0)
	if s := u.ByLifetime; s != nil && s.Short+s.Long > 0 {
		short, long = s.Short, s.Long
	}
	if min(u.Input, u.Output, u.CacheRead, short, long) < 0 {
		return out, false
	}
	if l.SessionID != "" {
		session = l.SessionID
	}
	return gen.ExternalUsageRequest{
		RequestHash: hashID(l.RequestID), SessionHash: hashID(session), Model: model, OccurredAt: at.UTC(),
		InputTokens: u.Input, OutputTokens: u.Output, CacheReadTokens: u.CacheRead,
		CacheWriteShortTokens: short, CacheWriteLongTokens: long,
	}, true
}

// read takes each request once, with the counts of its last line. A file that
// is shorter than the offset was written anew and is read from its start.
func (claudeSessions) read(path string, offset int64) ([]gen.ExternalUsageRequest, int64, error) {
	f, err := os.Open(path) //nolint:gosec // A session file Claude Code named to the hook.
	if err != nil {
		return nil, offset, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, offset, err
	}
	if info.Size() < offset {
		offset = 0
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, offset, err
	}
	// The name of the file is the ID of the session where a line has none.
	session := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	var out []gen.ExternalUsageRequest
	at := map[string]int{}
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			// A line that is still being written is read the next time.
			return out, offset, nil
		}
		if err != nil {
			return nil, offset, err
		}
		offset += int64(len(line))
		var l claudeLine
		if json.Unmarshal(line, &l) != nil {
			continue
		}
		req, ok := l.request(session)
		if !ok {
			continue
		}
		if i, seen := at[req.RequestHash]; seen {
			out[i] = req
			continue
		}
		at[req.RequestHash] = len(out)
		out = append(out, req)
	}
}
