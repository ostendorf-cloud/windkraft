// SPDX-License-Identifier: Elastic-2.0

package brief

import (
	"bytes"
	_ "embed" // The template is embedded.
	"fmt"
	"strings"
	"text/template"
)

//go:embed sort.tmpl
var sortSource string

var sortTmpl = template.Must(template.New("sort").Funcs(template.FuncMap{"data": data}).Parse(sortSource))

// The hard cuts of the sections of a sorting, in bytes. The cut of the message
// holds the largest message of the API: 4000 characters of 4 bytes each. The sum
// of the cuts and of the fixed text stays below MaxSortBytes.
const (
	MaxSortMessageBytes  = 16000
	MaxSortProjectsBytes = 8000
	MaxSortChatsBytes    = 20000
	MaxSortBytes         = 50000
	maxSortProjects      = 50
	maxSortChats         = 50
	maxSortIdeaBytes     = 300
)

// sortLimit is MaxSortBytes. A test lowers it to reach the refusal.
var sortLimit = MaxSortBytes

// SortProject is a project of the installation.
type SortProject struct {
	ID            string
	Name          string
	RepositoryURL string
}

// SortChat is an open chat.
type SortChat struct {
	Number int64
	Title  string
	State  string
	Idea   string
}

// SortInput is what the sorting of a message is built from.
type SortInput struct {
	Message  string
	Projects []SortProject
	Chats    []SortChat
}

type sortView struct {
	Message  string
	Projects string
	Chats    string
}

// BuildSort writes the brief of the sorting of a message. Every section has its
// own cut, marked "[cut]", and is cut after its markers are escaped. It returns ErrOverBound when the whole text still
// exceeds MaxSortBytes.
func BuildSort(in SortInput) (string, error) {
	v := sortView{
		Message:  cutBytes(data(in.Message), MaxSortMessageBytes),
		Projects: cutBytes(data(sortProjects(in.Projects)), MaxSortProjectsBytes),
		Chats:    cutBytes(data(sortChats(in.Chats)), MaxSortChatsBytes),
	}
	var b bytes.Buffer
	if err := sortTmpl.Execute(&b, v); err != nil {
		return "", fmt.Errorf("build sort brief: %w", err)
	}
	out := strings.TrimSpace(b.String()) + "\n"
	if len(out) > sortLimit {
		return "", ErrOverBound
	}
	return out, nil
}

func sortProjects(ps []SortProject) string {
	if len(ps) == 0 {
		return "- none"
	}
	var b strings.Builder
	for i, p := range ps {
		if i >= maxSortProjects {
			break
		}
		fmt.Fprintf(&b, "- %s %s %s\n", oneLine(p.ID), oneLine(p.Name), oneLine(p.RepositoryURL))
	}
	return strings.TrimSpace(b.String())
}

func sortChats(cs []SortChat) string {
	if len(cs) == 0 {
		return "- none"
	}
	var b strings.Builder
	for i, c := range cs {
		if i >= maxSortChats {
			break
		}
		fmt.Fprintf(&b, "- #%d %s (%s): %s\n", c.Number, oneLine(c.Title), oneLine(c.State), cutBytes(oneLine(c.Idea), maxSortIdeaBytes))
	}
	return strings.TrimSpace(b.String())
}
