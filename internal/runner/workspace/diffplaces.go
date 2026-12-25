// SPDX-License-Identifier: Elastic-2.0

package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// git patch-id alone does not say what a diff changes. It drops line numbers, so
// a hunk can move between two places with the same lines around it. It drops the
// name of a file that follows a binary one, adds up the files and ignores a line
// after a NUL byte. fileEntries ties each change of a file to its path, its
// content and its place.

// modeSubmodule is the mode of a submodule, whose blob id is a commit.
const modeSubmodule = "160000"

// fileEntries returns the entries of the diff of one file. For a binary file it
// names the old and the new blob. For each hunk of a text it names the lines of
// the hunk and which of the places with its old lines it changes. A hunk that
// only shifts keeps its entry. oldContent reads the file before the change.
//
// own are the entries of the change alone: the blobs of a binary file and the
// added and removed lines of a text, with their "no newline" markers.
func fileEntries(c change, diff string, oldContent func() (string, error)) (out, own []string, err error) {
	var old, changed []string
	lines := strings.Split(diff, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if line == "GIT binary patch" || strings.HasPrefix(line, "Binary files ") {
			entry := join("binary", c.path, c.oldBlob, c.newBlob)
			out, own = append(out, entry), append(own, entry)
			continue
		}
		if !strings.HasPrefix(line, "@@ ") {
			continue
		}
		start, oldCount, newCount, err := parseHunkHeader(line)
		if err != nil {
			return nil, nil, err
		}
		var body, before []string
		last := byte(0)
		for i+1 < len(lines) {
			next := lines[i+1]
			marker := strings.HasPrefix(next, `\`) // No newline at the end of the file.
			if oldCount <= 0 && newCount <= 0 && !marker {
				break
			}
			i++
			body = append(body, next)
			if marker {
				if last == '+' || last == '-' {
					changed = append(changed, next)
				}
				if last != '+' && len(before) > 0 {
					before[len(before)-1] = strings.TrimSuffix(before[len(before)-1], "\n")
				}
				continue
			}
			if next == "" {
				return nil, nil, errors.New("git diff: a hunk line without a prefix")
			}
			last = next[0]
			if last == '+' || last == '-' {
				changed = append(changed, next)
			}
			if last != '+' {
				before = append(before, next[1:]+"\n")
				oldCount--
			}
			if last != '-' {
				newCount--
			}
		}
		place, places := 0, 1
		if len(before) > 0 && c.oldMode != modeSubmodule {
			if old == nil {
				content, err := oldContent()
				if err != nil {
					return nil, nil, err
				}
				old = strings.SplitAfter(content, "\n")
			}
			if place, places, err = placeOf(old, before, start-1); err != nil {
				return nil, nil, err
			}
		}
		sum := sha256.Sum256([]byte(strings.Join(body, "\n")))
		out = append(out, join("hunk", c.path, strconv.Itoa(place), strconv.Itoa(places), hex.EncodeToString(sum[:])))
	}
	if len(changed) > 0 {
		// No line holds a line break, so the joined lines say where each ends.
		sum := sha256.Sum256([]byte(strings.Join(changed, "\n")))
		own = append(own, join("lines", c.path, hex.EncodeToString(sum[:])))
	}
	return out, own, nil
}

// join builds an entry. No part holds a NUL byte.
func join(parts ...string) string { return strings.Join(parts, "\x00") }

// placeOf counts the places of the file at which the lines of part stand, and
// says which of them begins at the line with the index at.
func placeOf(file, part []string, at int) (place, places int, err error) {
	found := false
	for i := 0; i+len(part) <= len(file); i++ {
		if !slices.Equal(file[i:i+len(part)], part) {
			continue
		}
		if i == at {
			place, found = places, true
		}
		places++
	}
	if !found {
		return 0, 0, errors.New("the old lines of a hunk do not stand where git diff says")
	}
	return place, places, nil
}

// parseHunkHeader reads "@@ -start,count +start,count @@". A count of one is
// left out.
func parseHunkHeader(line string) (start, oldCount, newCount int, err error) {
	fields := strings.Fields(line)
	bad := errors.New("git diff: unexpected hunk header")
	if len(fields) < 4 || !strings.HasPrefix(fields[1], "-") || !strings.HasPrefix(fields[2], "+") {
		return 0, 0, 0, bad
	}
	read := func(field string) (int, int, error) {
		at, count, ok := strings.Cut(field[1:], ",")
		if !ok {
			count = "1"
		}
		a, errAt := strconv.Atoi(at)
		n, errCount := strconv.Atoi(count)
		if errAt != nil || errCount != nil {
			return 0, 0, bad
		}
		return a, n, nil
	}
	if start, oldCount, err = read(fields[1]); err != nil {
		return 0, 0, 0, err
	}
	if _, newCount, err = read(fields[2]); err != nil {
		return 0, 0, 0, err
	}
	return start, oldCount, newCount, nil
}
