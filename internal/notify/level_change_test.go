// SPDX-License-Identifier: Elastic-2.0

package notify_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/notify"
)

// stored keeps the engine from starting the worker: the tests run the passes
// themselves, and a worker would send in between.
type stored struct{ *notify.Service }

func (stored) Wake() {}

// changeWorld sets levels through the engine, as the gate does, on a task that
// waits for a person as normal.
type changeWorld struct {
	*levelWorld
	engine *engine.Service
	item   uuid.UUID
}

func newChangeWorld(t *testing.T) *changeWorld {
	t.Helper()
	w := newLevelWorld(t)
	w.webhook(w.person(), true)
	id := w.waiting()
	w.exec(`UPDATE tasks SET attention_level = 'normal' WHERE id = $1`, id)
	return &changeWorld{levelWorld: w, item: id, engine: engine.NewService(engine.Options{Pool: w.pool, Notify: stored{w.service}, Now: w.clock.now})}
}

func (w *changeWorld) set(level engine.Level) {
	w.t.Helper()
	// Two notifications of one instant have no order.
	w.clock.advance(time.Millisecond)
	if _, err := w.engine.Apply(w.t.Context(), w.item, engine.Command{Kind: engine.CmdSetLevel, Level: level}); err != nil {
		w.t.Fatalf("set the level: %v", err)
	}
}

func TestARaisedLevelIsPushedWithItsTiming(t *testing.T) {
	t.Parallel()
	w := newChangeWorld(t)
	w.set(engine.LevelImportant)
	if n := len(w.after(time.Minute)); n != 0 {
		t.Fatalf("pushes after one minute = %d", n)
	}
	w.set(engine.LevelImportant) // The same level starts no new wait.
	if n := len(w.after(time.Minute)); n != 1 {
		t.Errorf("pushes after two minutes = %d, want 1", n)
	}
}

func TestAnItemRaisedToUrgentIsPushedOnce(t *testing.T) {
	t.Parallel()
	w := newChangeWorld(t)
	w.set(engine.LevelImportant)
	w.after(time.Second)
	w.set(engine.LevelUrgent)
	if got := w.after(0); len(got) != 1 || got[0].Level != engine.LevelUrgent {
		t.Fatalf("pushes = %+v", got)
	}
	if n := len(w.after(3 * time.Minute)); n != 0 {
		t.Errorf("the older push went out as well")
	}
	if n := w.status(`status = 'skipped'`); n != 1 {
		t.Errorf("skipped pushes = %d, want 1", n)
	}
	if n := w.hook.count(); n != 2 {
		t.Errorf("webhook messages = %d, want 2", n)
	}
}

func TestALoweredLevelIsNotPushed(t *testing.T) {
	t.Parallel()
	w := newChangeWorld(t)
	w.set(engine.LevelImportant)
	w.after(time.Second)
	w.set(engine.LevelNormal)
	if n := len(w.after(3 * time.Minute)); n != 0 {
		t.Errorf("pushes = %d, want none", n)
	}
}

func TestAnUrgentLevelLoweredBeforeItWasExpandedIsNotPushed(t *testing.T) {
	t.Parallel()
	w := newChangeWorld(t)
	w.set(engine.LevelUrgent)
	w.set(engine.LevelNormal)
	if n := len(w.after(time.Second)); n != 0 {
		t.Errorf("pushes = %d, want none", n)
	}
}

// A released push is tried again without another look, so a new level has to
// end it. The push of a caught secret of the task goes on.
func TestAFailedUrgentPushStopsWhenTheLevelIsLowered(t *testing.T) {
	t.Parallel()
	w := newChangeWorld(t)
	w.push.results = []notify.Result{{Retry: true}}
	w.set(engine.LevelUrgent)
	w.store(engine.Notification{
		Kind: engine.NotifyNeedsPerson, Reason: engine.ReasonSecretCaught, Level: engine.LevelUrgent, Audience: "person",
		TaskID: w.item, ProjectID: w.project, TaskNumber: 7, Title: "A secret", OccurredAt: w.clock.now(),
		Secret: &engine.CaughtSecret{Source: "pattern", Name: "npm token", Runner: "build-01"},
	})
	if n := len(w.after(time.Second)); n != 2 {
		t.Fatalf("first tries = %d, want 2", n)
	}
	w.set(engine.LevelNormal)
	got := w.after(13 * time.Hour)
	if len(got) != 1 || got[0].Reason != engine.ReasonSecretCaught {
		t.Errorf("tries after the level was lowered = %+v", got)
	}
}
