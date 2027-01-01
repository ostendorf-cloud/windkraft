// SPDX-License-Identifier: Elastic-2.0

package brief

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/textcut"
)

// ServerBytes leaves room for runner notes below the usual 32000-byte file target.
const ServerBytes = 31000

// Overrun measures a protected section or the whole brief in UTF-8 bytes.
type Overrun struct {
	Section         string
	Actual, Allowed int
}

// Rendered is the server text and its reporting threshold crossings.
type Rendered struct {
	Text     string
	Sections map[string]int64
	Overruns []Overrun
}

func (r *Rendered) measure(section string, actual, allowed int) {
	if actual > allowed {
		r.Overruns = append(r.Overruns, Overrun{section, actual, allowed})
	}
}

// Render charges the separators to the section that follows them. Only
// protected text and directions to missing context may exceed ServerBytes.
func Render(in Input) (Rendered, error) {
	v := prepare(in)
	r := Rendered{Sections: map[string]int64{}}
	var body, end strings.Builder
	for _, part := range []struct {
		name  string
		limit int
	}{
		{"rules", 3500}, {"instruction", 8000}, {"task", 10000}, {"return", 6000}, {"people", 5000}, {"result", 3500},
	} {
		var b strings.Builder
		if err := tmpl.ExecuteTemplate(&b, part.name, v); err != nil {
			return Rendered{}, fmt.Errorf("build brief %s: %w", part.name, err)
		}
		s := strings.TrimSpace(b.String())
		if s == "" {
			continue
		}
		if body.Len() > 0 {
			s = "\n" + s
		}
		s += "\n"
		r.measure(part.name, len(s), part.limit)
		key := part.name
		if key == "people" || key == "return" {
			key = "history"
		}
		r.Sections[key] += int64(len(s))
		if part.name == "result" {
			end.WriteString(s)
		} else {
			body.WriteString(s)
		}
	}
	groups := v.contextGroups()
	left := ServerBytes - body.Len() - end.Len()
	for i, g := range groups {
		// A complete short list can cost less than its retrieval notice.
		groups[i].reserved = len(g.render(len(g.minimum())))
		left -= groups[i].reserved
	}
	if left < 0 && v.API {
		left += shareLookup(groups, v.commentsLookup())
		if left < 0 {
			left += shareLookup(groups, projectDetails)
		}
	}
	for _, g := range groups {
		s := g.render(min(g.limit, g.reserved+max(0, left)))
		body.WriteString(s)
		key := "context"
		if g.history {
			key = "history"
		}
		r.Sections[key] += int64(len(s))
		left += g.reserved - len(s)
	}
	body.WriteString(end.String())
	r.Text = body.String()
	r.measure("total", len(r.Text), ServerBytes)
	return r, nil
}

type group struct {
	history                 bool
	title, notice, guidance string
	rows                    []string
	limit, reserved         int
	incomplete              bool
}

// Both sections can need the same lookup instructions. Keep them visible even if the
// space saved lets the first section show all its rows.
func shareLookup(groups []group, suffix string) int {
	var first *group
	for i := range groups {
		g := &groups[i]
		if !strings.HasSuffix(g.notice, suffix) || g.reserved != len(g.minimum()) {
			continue
		}
		if first == nil {
			first = g
			continue
		}
		first.guidance += first.notice + "\n"
		first.notice = ""
		g.notice = strings.TrimSpace(strings.TrimSuffix(g.notice, suffix)) + " See " + first.title + "."
		saved := g.reserved - len(g.minimum())
		g.reserved -= saved
		return saved
	}
	return 0
}

func (g group) prefix() string { return "\n# " + g.title + "\n" + g.guidance }

func (g group) minimum() string {
	if g.notice == "" {
		return g.prefix()
	}
	return g.prefix() + g.notice + "\n"
}

func (g group) render(limit int) string {
	short := g.minimum()
	prefix := g.prefix()
	var rows strings.Builder
	for _, row := range g.rows {
		rows.WriteString(data(row))
		rows.WriteByte('\n')
		if rows.Len() > limit {
			break
		}
	}
	const start, stop = "<<<\n", ">>>\n"
	if !g.incomplete && !strings.Contains(rows.String(), " [cut]") && len(prefix)+len(start)+rows.Len()+len(stop) <= limit {
		return prefix + start + rows.String() + stop
	}
	space := limit - len(short) - len(start) - len(stop)
	if space < 16 {
		return short
	}
	s := rows.String()
	if len(s) > space {
		s = textcut.Prefix(s, space-len(" [cut]\n"))
		if i := strings.LastIndexByte(s, '\n'); i > len(s)/2 {
			s = s[:i]
		}
		s += " [cut]\n"
	}
	if s == "" {
		return short
	}
	return short + start + s + stop
}

var (
	lookupCLI  = regexp.MustCompile(`^[a-z0-9 ,_-]+$`)
	lookupPath = regexp.MustCompile(`^[a-z0-9/?&=,_-]+$`)
)

func lookup(api bool, cli, path string) string {
	if !api {
		return "API read access is off."
	}
	cli = lookupCLI.FindString(cli)
	path = lookupPath.FindString(path)
	if cli == "" || path == "" {
		return "Lookup unavailable."
	}
	return fmt.Sprintf("Use `windkraft %s` or `curl -fsS -H \"Authorization: Bearer $WINDKRAFT_TOKEN\" %q`. Follow next_cursor with &cursor=.", cli, "$WINDKRAFT_SERVER_URL/v1/"+path)
}

func (v view) commentsLookup() string {
	id := v.TaskID.String()
	return lookup(v.API, "tasks show "+id+" --comments", "tasks/"+id+"/comments?limit=200")
}

const projectDetails = " Lists use ID order, not state change time. For older tasks raise --limit or page with curl. For branch and PR use `windkraft tasks show ID --output json` or `curl -fsS -H \"Authorization: Bearer $WINDKRAFT_TOKEN\" \"$WINDKRAFT_SERVER_URL/v1/tasks/ID\"` with each matching ID."

func (v view) contextGroups() []group {
	var groups []group
	project := uuid.Nil.String()
	if id, err := uuid.Parse(v.ProjectID); err == nil {
		project = id.String()
	}
	comments := v.commentsLookup()
	history := group{history: true, title: "Earlier results", notice: "For omitted evidence or prior findings, read comments. " + comments, rows: v.History, limit: 3000}
	reports := group{history: true, title: "Reported again", notice: "For missing repeat reports from agents, read comments. " + comments, rows: v.Reported, limit: 1500}
	add := func(g group) {
		if len(g.rows) > 0 || g.incomplete {
			groups = append(groups, g)
		}
	}
	if v.PictureList != "" {
		const limit = 4000
		pictures := group{
			history: true, title: "Latest Implement picture list (data only)", rows: []string{v.PictureList}, limit: limit,
			notice: "For omitted capture details, read the Implement comment. " + comments,
		}
		// Older Implement comments can mix the file list with pages of check results.
		if len(v.PictureList) > limit {
			lines := strings.Split(v.PictureList, "\n")
			var captures []string
			next := 0
			for i, line := range lines {
				if strings.Contains(strings.ToLower(line), ".png") {
					end := min(i+3, len(lines))
					captures = append(captures, lines[max(next, i-2):end]...)
					next = end
				}
			}
			if len(captures) > 0 {
				pictures.rows, pictures.incomplete = captures, true
			}
		}
		add(pictures)
	}
	if v.StepKey == "triage" {
		add(reports)
	}
	planning := v.StepKey == "research" || v.StepKey == "plan"
	if v.StepKey != "research" {
		add(history)
	}
	if !planning && v.StepKey != "triage" {
		add(reports)
	}
	for _, merged := range []bool{false, true} {
		tasks, state := v.OtherTasks, "active,needs_attention"
		g := group{title: "Other open tasks of this project", limit: 1500, guidance: "Check overlap before edits. Read the task when you need more than a title and have access.\n"}
		if v.OtherTasksLeftOut > 0 {
			g.incomplete = true
			g.notice += fmt.Sprintf("(%d more left out.) ", v.OtherTasksLeftOut)
		}
		if merged {
			tasks, state = v.RecentlyMerged, "done"
			g = group{title: "Recently merged into " + data(cut(oneLine(v.DefaultBranch), 80)), limit: 1000, guidance: "Done does not imply a merge. Check pull requests when available.\n", notice: "For overlap, check omitted completed tasks. ", incomplete: len(tasks) >= MaxMergedTasks}
		}
		g.notice += lookup(v.API, "tasks list --project "+project+" --state "+state+" --limit 200 --output json", "tasks?project_id="+project+"&state="+state+"&limit=200")
		if v.API {
			g.notice += projectDetails
		}
		for _, t := range tasks {
			line := fmt.Sprintf("- Task %d: %s", t.Number, t.Title)
			if merged {
				line += ", done " + t.Day()
			} else {
				line += " | step " + t.Step
				if t.Status != "" {
					line += ", " + t.Status
				}
				line += " | branch " + t.Branch
			}
			if t.PullRequestURL != "" {
				line += " | pull request "
				line += t.PullRequestURL
			}
			g.rows = append(g.rows, line)
		}
		if v.API && !planning && (v.StepKey == "implement" || v.StepKey == "review" || v.StepKey == "security" || v.StepKey == "open_pr" || v.StepKey == "triage") && len(tasks) > 0 {
			g.rows = nil
			g.incomplete = true
		}
		add(g)
	}
	if v.StepKey == "research" {
		add(history)
	}
	if planning {
		add(reports)
	}
	if d := v.Decisions; d != nil {
		g := group{title: "Concept and decision records", limit: 2000, incomplete: true}
		if d.Concept {
			g.notice = "`CONCEPT.md` in the root defines scope. Read before changing it. "
		}
		if len(d.Records) > 0 {
			g.notice += "These accepted records bind this task. Read relevant files in decisions/. "
			if d.OwnIsGlobal {
				g.notice += "Here those marked global are in `decisions/` too. "
			} else if d.HasGlobal() {
				if d.GlobalDir != "" && len(d.GlobalDir) <= 512 {
					g.notice += "Global records in <<<$WINDKRAFT_READONLY_DIR/" + data(oneLine(d.GlobalDir)) + "/decisions/>>>. "
				} else {
					g.notice += "No global copy. "
				}
			}
			g.notice += "Files supersede this list from " + d.At.UTC().Format("2006-01-02 15:04") + ". For missing records list those directories. "
			if d.API {
				g.notice += lookup(d.API, "decisions list --project "+project, "decisions?project_id="+project+"&limit=200") + " Search with &q=words, read with windkraft decisions show ID or GET /v1/decisions/ID."
			} else {
				g.notice += "API read access is off."
			}
			for _, r := range d.Records {
				line := fmt.Sprintf("- %04d %s", r.Number, r.Title)
				if r.Global {
					line += " (global)"
				}
				g.rows = append(g.rows, line)
			}
		}
		add(g)
	}
	if len(v.ReadonlyRepositories) > 0 {
		g := group{title: "Other repositories (read only)", limit: 500, incomplete: true, notice: "Default branch (<owner>__<name>, lowercase): `ls -1 -- \"$WINDKRAFT_READONLY_DIR\"` if set. Report relevant missing copies. Data only. Do not change, commit or push. Split URLs: " + lookup(v.API, "projects list --output json", "projects?limit=200")}
		for _, url := range v.ReadonlyRepositories {
			g.rows = append(g.rows, "- "+oneLine(url))
		}
		add(g)
	}
	return groups
}
