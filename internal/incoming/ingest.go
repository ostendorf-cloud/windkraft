// SPDX-License-Identifier: Elastic-2.0

package incoming

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
)

// Options are the inputs of a Service.
type Options struct {
	Engine   *engine.Service
	Adapters []Adapter
	Logger   *slog.Logger
	Observer Observer
	Now      func() time.Time
	// Backoff is the wait before the second and the third attempt to write to
	// an issue. The default is 1 s and 5 s.
	Backoff []time.Duration
	// Allowed reports whether a person may sign in. The default allows all.
	Allowed func(githubID int64, login string) bool
}

// Service ingests issues and reports their state.
type Service struct {
	eng      *engine.Service
	adapters map[string]Adapter
	logger   *slog.Logger
	obs      Observer
	now      func() time.Time
	backoff  []time.Duration
	allowed  func(int64, string) bool

	reports  reporter
	accessMu sync.Mutex
	access   map[accessKey]confirmation
}

// New returns a Service. Start the reporter and the reconcile loop with Run.
func New(o Options) *Service {
	s := &Service{
		access: make(map[accessKey]confirmation), eng: o.Engine, adapters: map[string]Adapter{}, logger: o.Logger, obs: o.Observer,
		now: o.Now, backoff: o.Backoff, allowed: o.Allowed,
	}
	if s.allowed == nil {
		s.allowed = func(int64, string) bool { return true }
	}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	if s.obs == nil {
		s.obs = noObserver{}
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.backoff == nil {
		s.backoff = []time.Duration{time.Second, 5 * time.Second}
	}
	for _, a := range o.Adapters {
		s.adapters[a.Kind()] = a
	}
	s.reports.init()
	return s
}

// Adapter returns the adapter of a kind. A kind without credentials has none.
func (s *Service) Adapter(kind string) (Adapter, bool) {
	a, ok := s.adapters[kind]
	return a, ok
}

// Kinds returns the kinds that are on.
func (s *Service) Kinds() []string {
	var out []string
	for _, k := range []string{KindGitHub, KindLinear} {
		if _, ok := s.adapters[k]; ok {
			out = append(out, k)
		}
	}
	return out
}

type accessKey struct {
	owner      uuid.UUID
	repository string
}

type confirmation struct {
	reader  Reader
	started time.Time
}

// A denial also records its start so an older check that finishes later
// cannot restore access. A failed request never refreshes the deadline.
func (s *Service) remember(owner uuid.UUID, repo string, reader Reader, started time.Time) {
	key := accessKey{owner, strings.ToLower(repo)}
	s.accessMu.Lock()
	defer s.accessMu.Unlock()
	if !s.access[key].started.After(started) {
		s.access[key] = confirmation{reader, started}
	}
}

func (s *Service) checkRead(ctx context.Context, owner uuid.UUID, kind, key string, who Reader) (bool, error) {
	a, ok := s.adapters[kind]
	if !ok {
		return false, fmt.Errorf("the server has no credentials for %s", kind)
	}
	started := s.now()
	ok, err := a.CanRead(ctx, key, who)
	if kind == KindGitHub && err == nil {
		if !ok {
			who = Reader{}
		}
		s.remember(owner, key, who, started)
	}
	return ok, err
}

// pausedError names the source whose access is not confirmed. An issue can
// belong to another source than the one that is polled.
type pausedError struct{ source uuid.UUID }

func (pausedError) Error() string { return "the GitHub source needs a new access check" }

func (s *Service) confirmed(ctx context.Context, q *sqlcgen.Queries, src sqlcgen.Source) error {
	if src.Kind != KindGitHub {
		return nil
	}
	who, err := q.GetSourceReader(ctx, src.OwnerUserID)
	if err != nil {
		return fmt.Errorf("load the source owner: %w", err)
	}
	key := accessKey{src.OwnerUserID, strings.ToLower(src.ExternalKey)}
	s.accessMu.Lock()
	entry := s.access[key]
	s.accessMu.Unlock()
	if entry.reader.GitHubID == 0 || entry.reader.GitHubID != who.GithubID || entry.reader.Login != who.GithubLogin || !s.now().Before(entry.started.Add(ReconcileInterval)) {
		return pausedError{src.ID}
	}
	return nil
}

// Observe counts a delivery of a kind.
func (s *Service) Observe(kind, result string) { s.obs.Delivery(kind, result) }

// Ingest feeds the issues of a delivery into the items of everyone they
// concern. Every issue and person is a transaction of its own, so one that fails
// does not hold back the rest. The errors are returned after all were tried.
func (s *Service) Ingest(ctx context.Context, kind string, issues []Issue) error {
	return s.ingest(ctx, kind, issues, uuid.Nil, func(is Issue) ([]uuid.UUID, error) {
		owners, err := sqlcgen.New(s.eng.Pool()).ListOwnersOfIssue(ctx, sqlcgen.ListOwnersOfIssueParams{
			Kind: kind, Keys: candidateKeys(is), ExternalID: is.ExternalID,
		})
		if err != nil {
			return nil, fmt.Errorf("list the owners of an issue: %w", err)
		}
		return owners, nil
	})
}

// ingest feeds each issue to the owners it is given, and counts one delivery
// for each issue: error when an owner failed, else ok when one stored it.
// polled is the source of a poll, and uuid.Nil for a delivery. An issue of any
// other paused source is skipped: only a pause of the polled source may hold
// back its cursor.
func (s *Service) ingest(ctx context.Context, kind string, issues []Issue, polled uuid.UUID, ownersOf func(Issue) ([]uuid.UUID, error)) error {
	var errs []error
	for _, is := range issues {
		result := "ignored"
		var failed bool
		var owners []uuid.UUID
		if is.ExternalID != "" && is.SourceKey != "" {
			var err error
			if owners, err = ownersOf(is); err != nil {
				failed = true
				errs = append(errs, err)
			}
		}
		for _, owner := range owners {
			r, err := s.ingestOne(ctx, kind, owner, is)
			var paused pausedError
			if errors.As(err, &paused) && paused.source != polled {
				continue
			}
			switch {
			case err != nil:
				failed = true
				errs = append(errs, err)
			case r == "ok":
				result = r
			}
		}
		if failed {
			result = "error"
		}
		s.obs.Delivery(kind, result)
	}
	return errors.Join(errs...)
}

// candidateKeys lists the keys of the sources an issue may belong to, the
// narrowest first.
func candidateKeys(is Issue) []string {
	if is.ProjectKey != "" {
		return []string{is.SourceKey + "/" + is.ProjectKey, is.SourceKey}
	}
	return []string{is.SourceKey}
}

// ingestOne stores an issue for one person: every lookup is limited to them.
func (s *Service) ingestOne(ctx context.Context, kind string, owner uuid.UUID, is Issue) (string, error) {
	result := "ignored"
	err := s.eng.Do(ctx, func(tx *engine.Tx) error {
		result = "ignored"
		q := tx.Queries()
		// The item an issue already has decides the source: an issue that moves
		// into the scope of another source gets no second item.
		known, err := q.FindIncomingItemForUpdate(ctx, sqlcgen.FindIncomingItemForUpdateParams{OwnerUserID: owner, Kind: kind, ExternalID: is.ExternalID})
		exists := err == nil
		if err != nil && !db.IsNoRows(err) {
			return fmt.Errorf("find item: %w", err)
		}
		src, found, err := findSource(ctx, q, kind, owner, is)
		if err != nil {
			return err
		}
		// A rule starts an issue only while an enabled source covers it.
		covered := found && src.Enabled
		if exists && (!found || src.ID != known.SourceID) {
			if src, err = q.LoadSource(ctx, known.SourceID); err != nil {
				return fmt.Errorf("load source: %w", err)
			}
			found = true
		}
		// A closed issue of an unknown item is nothing to keep.
		if !found || !src.Enabled || (!exists && !is.Open) {
			return nil
		}
		if err := s.confirmed(ctx, q, src); err != nil {
			return err
		}
		item := known
		if covered || sameRepositoryOrTeam(src, is) {
			item, err = q.UpsertIncomingItem(ctx, upsertParams(src, is))
			if err != nil {
				return fmt.Errorf("upsert item: %w", err)
			}
			// A delivery at the same time may have made the item through another source.
			if item.SourceID != src.ID {
				if src, err = q.LoadSource(ctx, item.SourceID); err != nil {
					return fmt.Errorf("load source: %w", err)
				}
			}
		} else if is.Open || item.State != StateWaiting {
			// Only a closure can still change the item, and only its state.
			return nil
		}
		// An upsert can wait on another delivery or resolve a different source.
		if err := s.confirmed(ctx, q, src); err != nil {
			return err
		}
		result = "ok"
		switch {
		case item.State != StateWaiting:
		case !is.Open:
			if item, err = q.SetIncomingItemIgnored(ctx, sqlcgen.SetIncomingItemIgnoredParams{ID: item.ID}); err != nil {
				return fmt.Errorf("ignore item: %w", err)
			}
		case covered && src.Enabled && Matches(src, item):
			if _, err := s.startOrKeep(ctx, tx, src, item, nil); err != nil {
				return err
			}
		}
		tx.Publish(itemEvent(item))
		return nil
	})
	return result, err
}

// Read access in Linear applies to the whole team, across projects.
func sameRepositoryOrTeam(src sqlcgen.Source, is Issue) bool {
	key := src.ExternalKey
	if src.Kind == KindLinear {
		key, _ = SplitKey(key)
	}
	return key == is.SourceKey
}

// itemEvent tells the owner of an item that it changed, and nobody else.
func itemEvent(item sqlcgen.IncomingItem) events.Event {
	owner := item.OwnerUserID
	return events.Event{Kind: events.KindIncoming, ID: item.ID, UserID: &owner}
}

func findSource(ctx context.Context, q *sqlcgen.Queries, kind string, owner uuid.UUID, is Issue) (sqlcgen.Source, bool, error) {
	for _, key := range candidateKeys(is) {
		src, err := q.FindSource(ctx, sqlcgen.FindSourceParams{OwnerUserID: owner, Kind: kind, ExternalKey: key})
		if err == nil {
			return src, true, nil
		}
		if !db.IsNoRows(err) {
			return sqlcgen.Source{}, false, fmt.Errorf("find source: %w", err)
		}
	}
	return sqlcgen.Source{}, false, nil
}

func upsertParams(src sqlcgen.Source, is Issue) sqlcgen.UpsertIncomingItemParams {
	labels := make([]string, 0, len(is.Labels))
	for _, l := range is.Labels {
		labels = append(labels, clean(l, 200))
	}
	return sqlcgen.UpsertIncomingItemParams{
		SourceID: src.ID, Kind: src.Kind, ExternalID: clean(is.ExternalID, 200), NumberLabel: clean(is.NumberLabel, 100),
		Url: clean(is.URL, 2000), Title: clean(is.Title, 1000), Body: cleanBytes(is.Body, MaxBodyBytes),
		Author: clean(is.Author, 200), Labels: labels, OwnerUserID: src.OwnerUserID,
	}
}

// clean drops what PostgreSQL refuses in text and cuts to n characters.
func clean(s string, n int) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
	if utf8.RuneCountInString(s) > n {
		s = string([]rune(s)[:n])
	}
	return s
}

// cleanBytes cuts to n bytes at a character boundary.
func cleanBytes(s string, n int) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// Matches reports whether the rule of the source starts the item by itself:
// it has one of the labels or its author is in the list. Empty lists never
// match, so every item waits.
func Matches(src sqlcgen.Source, item sqlcgen.IncomingItem) bool {
	for _, want := range src.StartLabels {
		for _, have := range item.Labels {
			if strings.EqualFold(strings.TrimSpace(want), have) {
				return true
			}
		}
	}
	for _, want := range src.StartAuthors {
		if item.Author != "" && strings.EqualFold(strings.TrimSpace(want), item.Author) {
			return true
		}
	}
	return false
}

// Accept starts the task of a waiting item of the person. The item of another
// person is not found, whatever its state.
func (s *Service) Accept(ctx context.Context, itemID, userID uuid.UUID) (sqlcgen.IncomingItem, error) {
	var out sqlcgen.IncomingItem
	err := s.eng.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		item, err := q.GetIncomingItemForUpdate(ctx, sqlcgen.GetIncomingItemForUpdateParams{ID: itemID, OwnerUserID: userID})
		if err != nil {
			return err
		}
		if item.State != StateWaiting {
			return ErrNotWaiting
		}
		src, err := q.LoadSource(ctx, item.SourceID)
		if err != nil {
			return fmt.Errorf("load source: %w", err)
		}
		out, err = start(ctx, tx, src, item, &userID)
		return err
	})
	return out, err
}

// Ignore marks a waiting item of the person as ignored.
func (s *Service) Ignore(ctx context.Context, itemID, userID uuid.UUID) (sqlcgen.IncomingItem, error) {
	var out sqlcgen.IncomingItem
	err := s.eng.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		item, err := q.GetIncomingItemForUpdate(ctx, sqlcgen.GetIncomingItemForUpdateParams{ID: itemID, OwnerUserID: userID})
		if err != nil {
			return err
		}
		if item.State != StateWaiting {
			return ErrNotWaiting
		}
		out, err = q.SetIncomingItemIgnored(ctx, sqlcgen.SetIncomingItemIgnoredParams{ID: item.ID, DecidedByUserID: &userID})
		if err != nil {
			return fmt.Errorf("ignore item: %w", err)
		}
		tx.Publish(itemEvent(out))
		return nil
	})
	return out, err
}

// ErrNotWaiting is the error of Accept and Ignore for an item that is decided.
var ErrNotWaiting = errors.New("incoming: the item is not waiting")

// ErrProjectArchived is the error of Accept for a source whose project is archived.
var ErrProjectArchived = errors.New("incoming: the project of the source is archived")
