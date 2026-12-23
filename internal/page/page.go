// SPDX-License-Identifier: Elastic-2.0

// Package page implements the cursor pagination of the contract: `limit` and
// `cursor` in, `items` and `next_cursor` out, in a stable order.
package page

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// DefaultLimit is the page size when the request names none.
const DefaultLimit = 50

// Cursor is the position after the last item of a page. Lists order by a name
// and the ID, so the pair is unique and the order is stable.
type Cursor struct {
	Name string    `json:"n"`
	ID   uuid.UUID `json:"i"`
}

// Decode reads the cursor of a request. No cursor is the start of the list.
func Decode(raw *string) (Cursor, error) {
	if raw == nil || *raw == "" {
		return Cursor{}, nil
	}
	data, err := base64.RawURLEncoding.DecodeString(*raw)
	if err != nil {
		return Cursor{}, invalidCursor()
	}
	// PostgreSQL refuses invalid UTF-8 in text. json.Unmarshal replaces it with
	// U+FFFD, a valid character, so it is caught in the bytes before.
	if !utf8.Valid(data) {
		return Cursor{}, invalidCursor()
	}
	var c Cursor
	if err := json.Unmarshal(data, &c); err != nil {
		return Cursor{}, invalidCursor()
	}
	// PostgreSQL refuses a NUL byte in text too.
	if strings.ContainsRune(c.Name, 0) {
		return Cursor{}, invalidCursor()
	}
	return c, nil
}

func invalidCursor() error {
	return problem.Invalid(problem.Field("cursor", gen.InvalidFormat))
}

// Encode makes the opaque string a client sends back.
func Encode(c Cursor) string {
	// A struct of a string and a UUID always encodes.
	data, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(data)
}

// MaxLimit is the largest page the contract allows.
const MaxLimit = 200

// Fetch is the number of rows a list query asks for: one more than the page,
// to learn whether another page follows.
func Fetch(size int) int32 {
	return int32(min(max(size, 1), MaxLimit) + 1) //nolint:gosec // Bounded by MaxLimit.
}

// Size returns the page size of a request.
func Size(limit *int) int {
	if limit == nil {
		return DefaultLimit
	}
	return *limit
}

// Cut turns the rows of a query that asked for one more than the page size
// into the page and the cursor of the next one, or nil on the last page.
func Cut[T any](rows []T, size int, cursorOf func(T) Cursor) ([]T, *string) {
	if len(rows) <= size {
		return rows, nil
	}
	rows = rows[:size]
	next := Encode(cursorOf(rows[size-1]))
	return rows, &next
}

// After returns the values the SQL of a list compares against.
func (c Cursor) After() (string, uuid.UUID) { return c.Name, c.ID }
