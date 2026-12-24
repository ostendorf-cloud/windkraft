// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// maxRecording is the most bytes the client reads of a recording. The server
// keeps at most 50 MiB per run.
const maxRecording = 50<<20 + 1<<20

// SessionFilter narrows ListSessions.
type SessionFilter struct {
	// TaskID is only the sessions of this task.
	TaskID *uuid.UUID
	// RunnerID is only the sessions of this runner.
	RunnerID *uuid.UUID
	// ProjectID is only the sessions that belong to this project.
	ProjectID *uuid.UUID
	// Running is only the sessions with a run in state starting or running.
	Running bool
}

func (f SessionFilter) query(limit int, cursor string) url.Values {
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if f.TaskID != nil {
		q.Set("task_id", f.TaskID.String())
	}
	if f.RunnerID != nil {
		q.Set("runner_id", f.RunnerID.String())
	}
	if f.ProjectID != nil {
		q.Set("project_id", f.ProjectID.String())
	}
	if f.Running {
		q.Set("running", "true")
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	return q
}

// ListSessions returns at most limit sessions with their runs, most recently
// active first.
func (c *Client) ListSessions(ctx context.Context, f SessionFilter, limit int) ([]gen.Session, error) {
	var out []gen.Session
	cursor := ""
	for len(out) < limit {
		var page gen.SessionList
		if err := c.do(ctx, http.MethodGet, "/sessions", f.query(min(limit-len(out), pageSize), cursor), nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			break
		}
		cursor = *page.NextCursor
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// GetSession returns one session with its runs.
func (c *Client) GetSession(ctx context.Context, id uuid.UUID) (gen.Session, error) {
	var out gen.Session
	err := c.do(ctx, http.MethodGet, "/sessions/"+id.String(), nil, nil, &out)
	return out, err
}

// FindRun returns a run and its session. The API has no lookup of a run, so
// the client walks the sessions, most recently active first, until it finds
// the run.
func (c *Client) FindRun(ctx context.Context, id uuid.UUID) (gen.Session, gen.Run, error) {
	cursor := ""
	for {
		var page gen.SessionList
		if err := c.do(ctx, http.MethodGet, "/sessions", SessionFilter{}.query(pageSize, cursor), nil, &page); err != nil {
			return gen.Session{}, gen.Run{}, err
		}
		for _, s := range page.Items {
			for _, r := range s.Runs {
				if r.Id == id {
					return s, r, nil
				}
			}
		}
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			break
		}
		if *page.NextCursor == cursor {
			return gen.Session{}, gen.Run{}, errSamePage
		}
		cursor = *page.NextCursor
	}
	return gen.Session{}, gen.Run{}, fmt.Errorf("no run with the ID %s", id)
}

// ParseRunID reads the ID of a run. Runs have no number.
func ParseRunID(ref string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(ref))
	if err != nil {
		return uuid.Nil, fmt.Errorf("%q is not a run ID", ref)
	}
	return id, nil
}

// GetRunRecording returns the raw terminal bytes of a run from the offset on,
// and the number of bytes the server holds.
func (c *Client) GetRunRecording(ctx context.Context, id uuid.UUID, offset int64) ([]byte, int64, error) {
	q := url.Values{}
	if offset > 0 {
		q.Set("offset", strconv.FormatInt(offset, 10))
	}
	data, header, err := c.send(ctx, http.MethodGet, "/runs/"+id.String()+"/recording", q, nil, maxRecording)
	if err != nil {
		return nil, 0, err
	}
	size, perr := strconv.ParseInt(header.Get("X-Recording-Size"), 10, 64)
	if perr != nil || size < offset+int64(len(data)) {
		size = offset + int64(len(data))
	}
	return data, size, nil
}

// StopRun stops the agent process of a running run.
func (c *Client) StopRun(ctx context.Context, id uuid.UUID) (gen.Run, error) {
	var out gen.Run
	err := c.do(ctx, http.MethodPost, "/runs/"+id.String()+"/stop", nil, nil, &out)
	return out, err
}

// RunActive tells whether the run still writes: it starts or runs.
func RunActive(r gen.Run) bool {
	return r.State == gen.RunStateStarting || r.State == gen.RunStateRunning
}

// PlainText turns terminal bytes into text a person or a model can read. It
// removes escape sequences (colors, cursor moves, window titles) and control
// characters except the line break and the tab. A carriage return moves to the
// start of the line, so a progress line keeps its last state.
func PlainText(b []byte) string {
	s, _ := plain(b, true)
	return s
}

// PlainPrefix is PlainText for a recording that is still written. It leaves an
// escape sequence or a character that is cut at the end of b unread and
// returns how many bytes it read.
func PlainPrefix(b []byte) (string, int) { return plain(b, false) }

func plain(b []byte, final bool) (string, int) {
	var (
		out   strings.Builder
		line  []rune
		col   int
		i     int
		flush = func() {
			out.WriteString(string(line))
			line, col = line[:0], 0
		}
	)
	for i < len(b) {
		c := b[i]
		switch {
		case c == 0x1b:
			n, ok := escapeLength(b[i:])
			if !ok {
				if final {
					i = len(b)
				}
				return finish(&out, line, i)
			}
			i += n
		case c == '\n':
			flush()
			out.WriteByte('\n')
			i++
		case c == '\r':
			col = 0
			i++
		case c == '\b':
			col = max(col-1, 0)
			i++
		case c == '\t':
			line, col = put(line, col, '\t')
			i++
		case c < 0x20 || c == 0x7f:
			i++
		default:
			r, n := utf8.DecodeRune(b[i:])
			if r == utf8.RuneError && n <= 1 {
				if !final && !utf8.FullRune(b[i:]) {
					return finish(&out, line, i)
				}
				i++
				continue
			}
			i += n
			if r >= 0x80 && r < 0xa0 {
				continue
			}
			line, col = put(line, col, r)
		}
	}
	return finish(&out, line, i)
}

func finish(out *strings.Builder, line []rune, read int) (string, int) {
	out.WriteString(string(line))
	return out.String(), read
}

// put writes a character at the cursor of the line, over what is there.
func put(line []rune, col int, r rune) ([]rune, int) {
	if col < len(line) {
		line[col] = r
	} else {
		line = append(line, r)
	}
	return line, col + 1
}

// escapeLength returns the length of the escape sequence at the start of b,
// which starts with ESC. ok is false when b ends inside the sequence.
func escapeLength(b []byte) (n int, ok bool) {
	if len(b) < 2 {
		return 0, false
	}
	switch c := b[1]; {
	case c == '[':
		// CSI: parameters 0x30-0x3f, intermediates 0x20-0x2f, one final byte 0x40-0x7e.
		for i := 2; i < len(b); i++ {
			if b[i] >= 0x40 && b[i] <= 0x7e {
				return i + 1, true
			}
			if b[i] < 0x20 || b[i] > 0x3f {
				return i, true
			}
		}
		return 0, false
	case c == ']' || c == 'P' || c == 'X' || c == '^' || c == '_':
		// OSC, DCS, SOS, PM, APC: a string that ends with BEL or ESC \.
		for i := 2; i < len(b); i++ {
			switch b[i] {
			case 0x07:
				return i + 1, true
			case 0x1b:
				if i+1 >= len(b) {
					return 0, false
				}
				if b[i+1] == '\\' {
					return i + 2, true
				}
				return i, true
			}
		}
		return 0, false
	case c >= 0x20 && c <= 0x2f:
		// Intermediates and a final byte, for example ESC ( B.
		for i := 2; i < len(b); i++ {
			if b[i] < 0x20 || b[i] > 0x2f {
				return i + 1, true
			}
		}
		return 0, false
	default:
		return 2, true
	}
}

// TailLines returns the last n lines of s. n of 0 or less returns all of s.
func TailLines(s string, n int) string {
	if n <= 0 {
		return s
	}
	body := strings.TrimSuffix(s, "\n")
	lines := strings.Count(body, "\n") + 1
	if lines <= n {
		return s
	}
	cut := len(body)
	for range n {
		cut = strings.LastIndexByte(body[:cut], '\n')
	}
	return body[cut+1:] + s[len(body):]
}
