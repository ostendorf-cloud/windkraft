// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

const (
	// MaxMessageChars is the longest message.
	MaxMessageChars = 100000
	// listedChars is how much of a message a list shows.
	listedChars = 4000
	// quietDays is how far back the days are counted while there is no message.
	quietDays = 7
)

func checkMessage(field, body string) error {
	switch {
	case strings.TrimSpace(body) == "":
		return problem.Invalid(problem.Field(field, gen.Required))
	case !utf8.ValidString(body):
		return problem.Invalid(problem.Field(field, gen.InvalidFormat))
	case utf8.RuneCountInString(body) > MaxMessageChars:
		return problem.Invalid(problem.Field(field, gen.TooLong))
	}
	return nil
}

// PostOrchestratorMessage stores what a person writes and wakes a turn.
func (h *Handlers) PostOrchestratorMessage(ctx context.Context, req gen.PostOrchestratorMessageRequestObject) (gen.PostOrchestratorMessageResponseObject, error) {
	u, ok := auth.UserFrom(ctx)
	if !ok {
		return nil, problem.ErrSessionRequired
	}
	body := *req.Body
	if err := checkMessage("body", body.Body); err != nil {
		return nil, err
	}
	var out gen.OrchestratorMessage
	err := h.gate.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		o, err := q.GetOrchestratorForShare(ctx)
		if err != nil && !db.IsNoRows(err) {
			return fmt.Errorf("read the orchestrator: %w", err)
		}
		if err != nil || o.Mode == string(gen.ModeOff) {
			return problem.Conflict("The orchestrator is off: nobody reads the conversation.")
		}
		if body.CorrectsId != nil {
			if _, err := q.GetOrchestratorMessage(ctx, *body.CorrectsId); db.IsNoRows(err) {
				return problem.Invalid(problem.Field("corrects_id", gen.InvalidFormat))
			} else if err != nil {
				return fmt.Errorf("read the corrected message: %w", err)
			}
		}
		id, err := q.InsertOrchestratorMessage(ctx, sqlcgen.InsertOrchestratorMessageParams{
			Author: string(gen.AuthorPerson), UserID: &u.ID, Body: body.Body, CorrectsID: body.CorrectsId,
		})
		if err != nil {
			return fmt.Errorf("store the message: %w", err)
		}
		if body.FileIds != nil && len(*body.FileIds) > 0 {
			n, err := q.AttachOrchestratorFiles(ctx, sqlcgen.AttachOrchestratorFilesParams{MessageID: &id, Ids: *body.FileIds, UserID: u.ID})
			if err != nil {
				return fmt.Errorf("attach the files: %w", err)
			}
			// A file of another person, a sent or a removed one stores nothing.
			if n != int64(len(*body.FileIds)) {
				return problem.Invalid(problem.Field("file_ids", gen.InvalidFormat))
			}
		}
		tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: id})
		if err := tx.WakeOrchestrator(ctx, engine.WakeEvent{Kind: engine.WakeMessage, MessageID: &id}); err != nil {
			return err
		}
		out, err = h.message(ctx, q, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.PostOrchestratorMessage201JSONResponse(out), nil
}

// GetOrchestratorMessage returns one message with its whole text.
func (h *Handlers) GetOrchestratorMessage(ctx context.Context, req gen.GetOrchestratorMessageRequestObject) (gen.GetOrchestratorMessageResponseObject, error) {
	out, err := h.message(ctx, sqlcgen.New(h.gate.svc.Pool()), req.MessageId)
	if err != nil {
		return nil, err
	}
	return gen.GetOrchestratorMessage200JSONResponse(out), nil
}

func (h *Handlers) message(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (gen.OrchestratorMessage, error) {
	row, err := q.GetOrchestratorMessage(ctx, id)
	if db.IsNoRows(err) {
		return gen.OrchestratorMessage{}, problem.ErrNotFound
	}
	if err != nil {
		return gen.OrchestratorMessage{}, fmt.Errorf("read the message: %w", err)
	}
	out, err := h.messages(ctx, q, []sqlcgen.ListOrchestratorMessagesRow{sqlcgen.ListOrchestratorMessagesRow(row)}, MaxMessageChars)
	if err != nil {
		return gen.OrchestratorMessage{}, err
	}
	return out[0], nil
}

// messages adds to the rows what came of them, and their questions.
func (h *Handlers) messages(ctx context.Context, q *sqlcgen.Queries, rows []sqlcgen.ListOrchestratorMessagesRow, chars int) ([]gen.OrchestratorMessage, error) {
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	actions, err := h.messageActions(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	asked, err := q.ListQuestionsOfMessages(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list the questions: %w", err)
	}
	questions, err := questionsToAPI(ctx, q, asked)
	if err != nil {
		return nil, err
	}
	files, err := filesOfMessages(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	out := make([]gen.OrchestratorMessage, len(rows))
	for i, r := range rows {
		m := gen.OrchestratorMessage{
			Id: r.ID, Author: gen.OrchestratorMessageAuthor(r.Author), TurnId: r.TurnID, Body: r.Body,
			Length: utf8.RuneCountInString(r.Body), CorrectsId: r.CorrectsID, CreatedAt: r.CreatedAt,
			Actions: []gen.OrchestratorMessageAction{}, Questions: []gen.OrchestratorQuestion{},
			Files: []gen.OrchestratorFile{},
		}
		for _, f := range files[r.ID] {
			m.Files = append(m.Files, fileToAPI(f))
		}
		if m.Length > chars {
			m.Body, m.Truncated = string([]rune(r.Body)[:chars]), true
		}
		if r.UserID != nil && r.GithubLogin != nil {
			user := gen.User{Id: *r.UserID, GithubLogin: *r.GithubLogin, Name: r.UserName}
			if r.AvatarUrl != nil {
				user.AvatarUrl = *r.AvatarUrl
			}
			m.User = &user
		}
		m.Actions = append(m.Actions, actions[r.ID]...)
		for _, question := range questions {
			if question.MessageId == r.ID {
				m.Questions = append(m.Questions, question)
			}
		}
		out[i] = m
	}
	return out, nil
}

// actionState is the state of an action, with what a person did since.
func actionState(stored string, entry *string) gen.OrchestratorActionState {
	if entry != nil {
		switch gen.OrchestratorEntryState(*entry) {
		case gen.EntryDone:
			return gen.ActionDone
		case gen.EntryDeclined:
			return gen.ActionDeclined
		case gen.EntryTakenBack:
			return gen.ActionTakenBack
		case gen.EntryProposed:
			return gen.ActionProposed
		case gen.EntryRefused:
			return gen.ActionRefused
		case gen.EntryFailed:
			return gen.ActionFailed
		}
	}
	return gen.OrchestratorActionState(stored)
}

func (h *Handlers) messageActions(ctx context.Context, q *sqlcgen.Queries, ids []uuid.UUID) (map[uuid.UUID][]gen.OrchestratorMessageAction, error) {
	rows, err := q.ListActionsOfMessages(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list the actions: %w", err)
	}
	out := map[uuid.UUID][]gen.OrchestratorMessageAction{}
	for _, r := range rows {
		var a gen.OrchestratorTurnAction
		if err := json.Unmarshal(r.Action, &a); err != nil {
			return nil, fmt.Errorf("read a stored action: %w", err)
		}
		item := gen.OrchestratorMessageAction{
			TurnId: r.TurnID, Position: int(r.Position), Operation: a.Operation, Reason: a.Reason,
			State: actionState(r.State, r.EntryState), Detail: r.Detail,
		}
		if r.RoundState != nil {
			state := gen.OpinionRoundState(*r.RoundState)
			item.Round = &state
		}
		if r.TaskID != nil && r.TaskNumber != nil && r.TaskTitle != nil && r.TaskProjectID != nil {
			item.Task = &gen.OrchestratorTaskRef{Id: *r.TaskID, Number: int(*r.TaskNumber), Title: *r.TaskTitle, ProjectId: *r.TaskProjectID}
		}
		if r.EntryID != nil {
			entry, err := h.gate.read(ctx, q, *r.EntryID)
			if err != nil {
				return nil, err
			}
			item.Entry = &entry
		}
		if r.MessageID != nil {
			out[*r.MessageID] = append(out[*r.MessageID], item)
		}
	}
	return out, nil
}

// messageCursor is the position of the list: the order of the oldest message of
// the page and its time, which the days of the next page end at.
func messageCursor(r sqlcgen.ListOrchestratorMessagesRow) page.Cursor {
	return page.Cursor{Name: strconv.FormatInt(r.WriteOrder, 10) + " " + r.CreatedAt.UTC().Format(time.RFC3339Nano), ID: r.ID}
}

func readMessageCursor(raw *string) (order int64, at time.Time, found bool, err error) {
	c, err := page.Decode(raw)
	if err != nil || c.Name == "" {
		return 0, at, false, err
	}
	number, stamp, _ := strings.Cut(c.Name, " ")
	order, err = strconv.ParseInt(number, 10, 64)
	if err == nil {
		at, err = time.Parse(time.RFC3339Nano, stamp)
	}
	if err != nil {
		return 0, at, false, problem.Invalid(problem.Field("cursor", gen.InvalidFormat))
	}
	return order, at, true, nil
}

var likeEscape = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// ListOrchestratorMessages lists the conversation, newest first.
func (h *Handlers) ListOrchestratorMessages(ctx context.Context, req gen.ListOrchestratorMessagesRequestObject) (gen.ListOrchestratorMessagesResponseObject, error) {
	p := req.Params
	order, before, paged, err := readMessageCursor(p.Cursor)
	if err != nil {
		return nil, err
	}
	zone := time.UTC
	if p.TimeZone != nil && *p.TimeZone != "" {
		if zone, err = time.LoadLocation(*p.TimeZone); err != nil || *p.TimeZone == "Local" {
			return nil, problem.Invalid(problem.Field("time_zone", gen.InvalidFormat))
		}
	}
	words := []string{}
	if p.Q != nil {
		if !utf8.ValidString(*p.Q) {
			return nil, problem.Invalid(problem.Field("q", gen.InvalidFormat))
		}
		for _, w := range strings.Fields(strings.ToLower(*p.Q)) {
			words = append(words, "%"+likeEscape.Replace(w)+"%")
		}
	}
	size := page.Size(p.Limit)
	q := sqlcgen.New(h.gate.svc.Pool())
	rows, err := q.ListOrchestratorMessages(ctx, sqlcgen.ListOrchestratorMessagesParams{
		HasCursor: paged, BeforeOrder: order, Words: words, FromTime: p.From, ToTime: p.To, PageSize: page.Fetch(size),
	})
	if err != nil {
		return nil, fmt.Errorf("list the messages: %w", err)
	}
	rows, next := page.Cut(rows, size, messageCursor)
	out := gen.ListOrchestratorMessages200JSONResponse{NextCursor: next, Days: []gen.OrchestratorDay{}}
	if out.Items, err = h.messages(ctx, q, rows, listedChars); err != nil {
		return nil, err
	}
	// A search shows messages only.
	if len(words) > 0 || p.From != nil || p.To != nil {
		return out, nil
	}
	from, to := h.gate.svc.Now(), h.gate.svc.Now().Add(time.Minute)
	switch {
	case len(rows) > 0:
		from = rows[len(rows)-1].CreatedAt
	case !paged:
		from = from.AddDate(0, 0, -quietDays)
	default:
		return out, nil
	}
	if paged {
		to = before.In(zone)
		to = time.Date(to.Year(), to.Month(), to.Day()+1, 0, 0, 0, 0, zone)
	}
	from = from.In(zone)
	from = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, zone)
	if out.Days, err = days(ctx, q, zone, from, to); err != nil {
		return nil, err
	}
	return out, nil
}

// days counts what the log holds per day, for the folded line of a day.
func days(ctx context.Context, q *sqlcgen.Queries, zone *time.Location, from, to time.Time) ([]gen.OrchestratorDay, error) {
	rows, err := q.CountLogByDay(ctx, sqlcgen.CountLogByDayParams{TimeZone: zone.String(), FromTime: from, ToTime: to})
	if err != nil {
		return nil, fmt.Errorf("count the log: %w", err)
	}
	byDay := map[string][]sqlcgen.CountLogByDayRow{}
	var order []string
	for _, r := range rows {
		date := r.Day.Time.Format(time.DateOnly)
		if _, ok := byDay[date]; !ok {
			order = append(order, date)
		}
		byDay[date] = append(byDay[date], r)
	}
	out := make([]gen.OrchestratorDay, 0, len(order))
	for _, date := range order {
		// Built from JSON: the contract declares the counts in place.
		counts := make([]map[string]any, 0, len(byDay[date]))
		for _, r := range byDay[date] {
			counts = append(counts, map[string]any{"key": r.Key, "operation": r.Operation, "outcome": r.Outcome, "count": r.Actions})
		}
		var day gen.OrchestratorDay
		if err := remarshal(map[string]any{"date": date, "counts": counts}, &day); err != nil {
			return nil, err
		}
		out = append(out, day)
	}
	return out, nil
}

// remarshal fills a type of the contract whose parts have no names.
func remarshal(from, to any) error {
	raw, err := json.Marshal(from)
	if err != nil {
		return fmt.Errorf("encode: %w", err)
	}
	if err := json.Unmarshal(raw, to); err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	return nil
}
