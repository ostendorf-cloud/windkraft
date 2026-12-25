// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/notify"
)

// goneEnv has a runner that stays connected and one that lost its connection
// now, so no_runner_connected stays quiet.
func goneEnv(t *testing.T) (*alarmEnv, uuid.UUID) {
	t.Helper()
	e := newAlarmEnv(t, 0)
	e.runnerOf("other", "b", 1, true)
	runner := e.runnerOf("workstation", "a", 1, true)
	e.hub.disconnect(runner)
	e.seen(runner)
	return e, runner
}

// seen stores that the runner was seen now, as a heartbeat does.
func (e *alarmEnv) seen(runner uuid.UUID) {
	e.t.Helper()
	e.exec("UPDATE runners SET last_seen_at = $1 WHERE id = $2", e.clock.Now(), runner)
}

// after moves the clock and ticks.
func (e *alarmEnv) after(d time.Duration) {
	e.t.Helper()
	e.clock.Advance(d)
	e.tick()
}

// reports is how many messages say that a runner is not connected.
func (e *alarmEnv) reports() int {
	e.t.Helper()
	return e.count("SELECT count(*) FROM notifications WHERE kind = 'runner_disconnected'")
}

// states is how many runners are reported as not connected.
func (e *alarmEnv) states() int {
	e.t.Helper()
	return e.count("SELECT count(*) FROM runners WHERE disconnected_since IS NOT NULL")
}

func TestARunnerThatStaysDisconnectedIsReportedOnce(t *testing.T) {
	t.Parallel()
	e, runner := goneEnv(t)
	since := e.clock.Now()

	e.after(9 * time.Minute)
	e.expect()
	if n := e.reports(); n != 0 {
		t.Fatalf("notifications after 9 minutes = %d", n)
	}
	e.after(time.Minute)
	e.expect("runner_disconnected/firing")
	if n := e.count(`SELECT count(*) FROM notifications n JOIN runners r ON r.id = n.runner_id
		WHERE n.kind = 'runner_disconnected' AND n.runner_id = $1 AND n.title = 'workstation' AND n.reason IS NULL
		AND n.audience = 'person' AND n.since = r.last_seen_at`, runner); n != 1 || e.reports() != 1 {
		t.Errorf("notifications with name and since = %d of %d", n, e.reports())
	}
	if len(e.alerts.all()) != 1 {
		t.FailNow()
	}
	a := e.alerts.all()[0]
	want := "Runner workstation has not been connected since " + since.UTC().Format("2006-01-02 15:04 MST") + "."
	if a.Severity != engine.SeverityWarning || a.RunnerID == nil || *a.RunnerID != runner || a.Message != want {
		t.Errorf("alert = %+v, want the message %q", a, want)
	}
	for range 6 {
		e.after(10 * time.Minute)
	}
	e.expect("runner_disconnected/firing")
	if n := e.reports(); n != 1 {
		t.Errorf("notifications after an hour = %d", n)
	}
}

func TestARunnerThatIsBackResolvesAndASecondOutageReportsAgain(t *testing.T) {
	t.Parallel()
	e, runner := goneEnv(t)
	e.after(10 * time.Minute)

	e.clock.Advance(time.Minute)
	e.seen(runner)
	e.hub.connect(runner)
	e.tick()
	e.tick()
	e.expect("runner_disconnected/firing", "runner_disconnected/resolved")
	if a := e.alerts.all()[1]; a.Severity != engine.SeverityInfo || !strings.Contains(a.Message, "workstation is connected again") {
		t.Errorf("alert = %+v", a)
	}
	if n := e.states(); n != 0 {
		t.Errorf("reported runners = %d", n)
	}

	e.hub.disconnect(runner)
	e.seen(runner)
	e.after(10 * time.Minute)
	e.expect("runner_disconnected/firing", "runner_disconnected/resolved", "runner_disconnected/firing")
	if n := e.reports(); n != 2 {
		t.Errorf("notifications = %d, want 2", n)
	}
}

func TestOutagesThatSendNothing(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(e *alarmEnv, runner uuid.UUID){
		"a paused runner": func(e *alarmEnv, runner uuid.UUID) { e.switchRunner(runner, false) },
		"a restart of a few minutes": func(e *alarmEnv, runner uuid.UUID) {
			e.after(5 * time.Minute)
			e.seen(runner)
			e.hub.connect(runner)
		},
		"a runner that never connected": func(e *alarmEnv, runner uuid.UUID) {
			e.exec("UPDATE runners SET last_seen_at = NULL WHERE id = $1", runner)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, runner := goneEnv(t)
			prepare(e, runner)
			e.after(time.Hour)
			e.expect()
			if n := e.reports(); n != 0 {
				t.Errorf("notifications = %d", n)
			}
		})
	}
	// Another server process holds the connection: only last_seen_at shows it.
	t.Run("a runner of another process", func(t *testing.T) {
		t.Parallel()
		e, runner := goneEnv(t)
		for range 20 {
			e.clock.Advance(time.Minute)
			e.seen(runner)
			e.tick()
		}
		e.expect()
		if n := e.reports(); n != 0 {
			t.Errorf("notifications = %d", n)
		}
	})
}

// restarted is a second engine on the same database, as a server that just
// started is.
func (e *alarmEnv) restarted() (*engine.Service, *fakeAlerter) {
	e.t.Helper()
	alerts := &fakeAlerter{}
	notifier := notify.New(notify.Options{Pool: e.pool, Interval: time.Hour})
	e.t.Cleanup(func() { notifier.Close(e.t.Context()) })
	return engine.NewService(engine.Options{Pool: e.pool, Hub: e.hub, Now: e.clock.Now, Notify: notifier, Alert: alerts}), alerts
}

func TestAServerThatJustStartedWaits(t *testing.T) {
	t.Parallel()
	for name, reported := range map[string]bool{"not reported yet": false, "reported already": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, _ := goneEnv(t)
			if reported {
				e.after(10 * time.Minute)
			}
			e.clock.Advance(time.Hour)
			svc, alerts := e.restarted()
			tick := func(d time.Duration) {
				t.Helper()
				e.clock.Advance(d)
				if err := svc.Tick(t.Context()); err != nil {
					t.Fatalf("Tick: %v", err)
				}
			}
			tick(0)
			tick(9 * time.Minute)
			if got := alerts.events(); len(got) != 0 {
				t.Fatalf("alerts after 9 minutes = %v", got)
			}
			tick(time.Minute)
			tick(time.Hour)
			want := 1
			if reported {
				want = 0
			}
			if got := alerts.events(); len(got) != want {
				t.Errorf("alerts = %v, want %d", got, want)
			}
			if n := e.reports(); n != 1 {
				t.Errorf("notifications = %d, want 1", n)
			}
		})
	}
}

func TestTheWaitCountsFromTheResume(t *testing.T) {
	t.Parallel()
	e, runner := goneEnv(t)
	e.switchRunner(runner, false)
	e.after(time.Hour)
	e.resumeRunner(runner)
	// resumed_at has the clock of the database.
	e.exec("UPDATE runners SET resumed_at = $1 WHERE id = $2", e.clock.Now(), runner)
	e.after(9 * time.Minute)
	e.expect()
	e.after(time.Minute)
	e.expect("runner_disconnected/firing")
}

func TestPauseAndDeleteEndTheReportWithoutAMessage(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(e *alarmEnv, runner uuid.UUID){
		"paused": func(e *alarmEnv, runner uuid.UUID) { e.switchRunner(runner, false) },
		"deleted": func(e *alarmEnv, runner uuid.UUID) {
			e.switchRunner(runner, false)
			if rec := e.do(http.MethodDelete, "/runners/"+runner.String(), nil); rec.Code != http.StatusNoContent {
				e.t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, runner := goneEnv(t)
			e.after(10 * time.Minute)
			end(e, runner)
			e.after(time.Hour)
			e.expect("runner_disconnected/firing")
			if n := e.states(); n != 0 {
				t.Errorf("reported runners = %d", n)
			}
		})
	}
}

func TestADisconnectedRunnerIsReportedWhileTheSchedulerIsPaused(t *testing.T) {
	t.Parallel()
	e, _ := goneEnv(t)
	e.exec("UPDATE settings SET scheduler_paused = true")
	e.after(10 * time.Minute)
	e.expect("runner_disconnected/firing")
	if n := e.reports(); n != 1 {
		t.Errorf("notifications = %d", n)
	}
}
