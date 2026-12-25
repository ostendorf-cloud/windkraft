// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// turnLevels is a conversation with items that take a level.
type turnLevels struct {
	*conversationEnv
	items *levels
}

func newTurnLevels(t *testing.T) *turnLevels {
	t.Helper()
	e := newConversationEnv(t)
	return &turnLevels{conversationEnv: e, items: &levels{env: e.env, project: e.project}}
}

// item is a task with a fault that waits for the audience, with the level normal.
func (l *turnLevels) item(audience string) uuid.UUID {
	l.t.Helper()
	id := l.items.open()
	l.exec(`UPDATE tasks SET state = 'needs_attention', step_key = 'plan', step_status = NULL, attention_reason = 'run_failed',
		attention_audience = $2, attention_level = 'normal' WHERE id = $1`, id, audience)
	return id
}

// act lets a turn of the strong model return the actions and performs them.
func (l *turnLevels) act(actions ...any) {
	l.t.Helper()
	_, start := l.decide("Look at what waits.")
	l.finish(start, done(map[string]any{"actions": actions}))
}

// waits checks that the item of a task is with a person, with the level.
func (l *turnLevels) waits(task uuid.UUID, level gen.NotificationLevel) {
	l.t.Helper()
	got := l.getTask(task)
	if got.AttentionAudience == nil || *got.AttentionAudience != gen.AttentionAudiencePerson {
		l.t.Errorf("attention_audience = %v, want person", got.AttentionAudience)
	}
	l.level(task, level)
}

func setLevel(task uuid.UUID, level string) map[string]any {
	return map[string]any{"operation": "setTaskLevel", "task_id": task, "reason": "Work stands still.", "body": map[string]any{"level": level}}
}

func passOnAt(task uuid.UUID, level string) map[string]any {
	return map[string]any{"operation": "passOnTask", "task_id": task, "reason": "A person decides.", "body": map[string]any{"reason": "Decide.", "level": level}}
}

func TestATurnSetsTheLevelOfAnItem(t *testing.T) {
	t.Parallel()
	l := newTurnLevels(t)
	item := l.item("person")
	l.act(setLevel(item, "important"))
	l.waits(item, gen.NotificationLevelImportant)

	got := l.entries("")
	if len(got) != 1 || got[0].Source != gen.SourceBuiltIn || got[0].Operation != "setTaskLevel" || got[0].Reason != "Work stands still." {
		t.Fatalf("log = %+v", got)
	}
	if got[0].Before == nil || (*got[0].Before)["level"] != "normal" || got[0].Result == nil || (*got[0].Result)["level"] != "important" {
		t.Errorf("before = %v, result = %v", got[0].Before, got[0].Result)
	}
}

func TestARefusedUrgentOfATurnChangesNothingAndTheNextTurnKnows(t *testing.T) {
	t.Parallel()
	l := newTurnLevels(t)
	item := l.item("person")
	before := l.taskCount()
	l.act(l.create("Before"), setLevel(item, "urgent"), l.create("After"))

	l.waits(item, gen.NotificationLevelNormal)
	if got := l.taskCount() - before; got != 2 {
		t.Errorf("%d tasks were created, want both", got)
	}
	for _, entry := range l.entries("") {
		if entry.Operation == "setTaskLevel" {
			t.Errorf("the refused level is in the log: %+v", entry)
		}
	}
	_, next := l.decide("And now?")
	number := l.getTask(item).Number
	for _, want := range []string{
		fmt.Sprintf("refused: setTaskLevel #%d with level urgent was failed: The action is not valid in the current state: urgent is not allowed for this item", number),
		"Use important",
	} {
		if !strings.Contains(next.Brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, next.Brief)
		}
	}
}

func TestATurnPassesAnItemOnWithALevel(t *testing.T) {
	t.Parallel()
	l := newTurnLevels(t)
	item := l.item("orchestrator")
	l.act(passOnAt(item, "important"))
	l.waits(item, gen.NotificationLevelImportant)
}

func TestATurnPassesAnItemOnAndThenSetsUrgent(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		blocked int
		want    gen.NotificationLevel
	}{
		"allowed": {blocked: 3, want: gen.NotificationLevelUrgent},
		"refused": {blocked: 0, want: gen.NotificationLevelImportant},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newTurnLevels(t)
			item := l.item("orchestrator")
			for range c.blocked {
				l.items.blocks(item, "backlog")
			}
			l.act(passOnAt(item, "important"), setLevel(item, "urgent"))
			l.waits(item, c.want)
		})
	}
}

func TestTheBriefShowsTheLevelOfWhatWaitsForAPerson(t *testing.T) {
	t.Parallel()
	l := newTurnLevels(t)
	levelOfTask := map[string]uuid.UUID{}
	for _, level := range []string{"normal", "important", "urgent"} {
		id := l.item("person")
		l.exec("UPDATE tasks SET attention_level = $2 WHERE id = $1", id, level)
		levelOfTask[level] = id
	}
	own := l.item("orchestrator")

	_, start := l.decide("What waits?")
	line := func(id uuid.UUID) string {
		_, rest, _ := strings.Cut(start.Brief, fmt.Sprintf("\n- #%d ", l.getTask(id).Number))
		out, _, _ := strings.Cut(rest, "\n")
		return out
	}
	for level, id := range levelOfTask {
		if got := line(id); !strings.Contains(got, "waits for person, level "+level+":") {
			t.Errorf("line of the %s item = %q", level, got)
		}
	}
	if got := line(own); got == "" || strings.Contains(got, "level") {
		t.Errorf("line of the item of the orchestrator = %q", got)
	}
}

func TestTheSmallModelSetsNoLevel(t *testing.T) {
	t.Parallel()
	for name, action := range map[string]func(uuid.UUID) map[string]any{
		"set the level":        func(id uuid.UUID) map[string]any { return setLevel(id, "important") },
		"pass on with a level": func(id uuid.UUID) map[string]any { return passOnAt(id, "important") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newTurnLevels(t)
			item := l.item("orchestrator")
			l.say("Look at what waits.")
			raw, err := json.Marshal(map[string]any{"outcome": "done", "comment": "Set.", "actions": []any{action(item)}})
			if err != nil {
				t.Fatal(err)
			}
			l.finishRun(l.turn().RunID, string(raw))
			l.tick()
			l.level(item, gen.NotificationLevelNormal)
			if got := l.getTask(item); got.AttentionAudience == nil || *got.AttentionAudience != gen.AttentionAudienceOrchestrator || len(l.entries("")) != 0 {
				t.Errorf("task = %+v, entries = %d", got, len(l.entries("")))
			}
			repeat := l.starts()[len(l.starts())-1]
			if !strings.Contains(repeat.Brief, "The first stage only creates tasks and comments") {
				t.Errorf("the result was not refused:\n%s", repeat.Brief)
			}
		})
	}
}
