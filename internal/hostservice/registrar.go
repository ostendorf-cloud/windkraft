// SPDX-License-Identifier: Elastic-2.0

package hostservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/hostwire"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// registrar asks the server, over the connection of one operation. The server takes the host
// from the connection, so the host ID of a call is never sent.
type registrar struct {
	send func(any) error
	op   uuid.UUID

	mu      sync.Mutex
	next    int
	waiting map[int]chan *hostwire.HostReply
}

var _ ops.Registrar = (*registrar)(nil)

// reply hands the answer of the server to the call that waits for it.
func (r *registrar) reply(f *hostwire.HostReply) {
	r.mu.Lock()
	ch := r.waiting[f.Call]
	delete(r.waiting, f.Call)
	r.mu.Unlock()
	if ch != nil {
		ch <- f
	}
}

func (r *registrar) call(ctx context.Context, method string, params, out any) error {
	var raw json.RawMessage
	if params != nil {
		data, err := json.Marshal(params)
		if err != nil {
			return fmt.Errorf("encode the call: %w", err)
		}
		raw = data
	}
	ch := make(chan *hostwire.HostReply, 1)
	r.mu.Lock()
	r.next++
	id := r.next
	if r.waiting == nil {
		r.waiting = map[int]chan *hostwire.HostReply{}
	}
	r.waiting[id] = ch
	r.mu.Unlock()
	if err := r.send(hostwire.HostCall{Type: hostwire.TypeHostCall, ID: r.op, Call: id, Method: method, Params: raw}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case f := <-ch:
		if f.Error != "" {
			return errors.New(f.Error)
		}
		if out == nil || len(f.Result) == 0 {
			return nil
		}
		return json.Unmarshal(f.Result, out)
	}
}

type (
	registerParams struct {
		Register ops.RegisterParams `json:"register"`
	}
	boolParams struct {
		Enabled bool `json:"enabled"`
	}
	hashParams struct {
		Hash []byte `json:"hash"`
	}
	idParams struct {
		IDs []uuid.UUID `json:"ids"`
	}
	versionParams struct {
		Version int64 `json:"version"`
	}
	pluginParams struct {
		Plugins []string `json:"plugins"`
	}
	hasParams struct {
		Has bool `json:"has"`
	}
)

func (r *registrar) HasRunner(ctx context.Context, _ uuid.UUID) (out bool, err error) {
	err = r.call(ctx, hostwire.CallHasRunner, nil, &out)
	return out, err
}

func (r *registrar) Register(ctx context.Context, _ uuid.UUID, p ops.RegisterParams) (out ops.Registration, err error) {
	err = r.call(ctx, hostwire.CallRegister, registerParams{p}, &out)
	return out, err
}

func (r *registrar) Enabled(ctx context.Context, _ uuid.UUID) (out bool, err error) {
	err = r.call(ctx, hostwire.CallEnabled, nil, &out)
	return out, err
}

func (r *registrar) SetEnabled(ctx context.Context, _ uuid.UUID, enabled bool) (was bool, err error) {
	err = r.call(ctx, hostwire.CallSetEnabled, boolParams{enabled}, &was)
	return was, err
}

func (r *registrar) Connection(ctx context.Context, _ uuid.UUID) (out ops.RunnerConnection, err error) {
	err = r.call(ctx, hostwire.CallConnection, nil, &out)
	return out, err
}

func (r *registrar) LiveRuns(ctx context.Context, _ uuid.UUID) (out int, err error) {
	err = r.call(ctx, hostwire.CallLiveRuns, nil, &out)
	return out, err
}

func (r *registrar) CutOff(ctx context.Context, _ uuid.UUID) error {
	return r.call(ctx, hostwire.CallCutOff, nil, nil)
}

func (r *registrar) RunnerOwnsToken(ctx context.Context, _ uuid.UUID, hash []byte) (out bool, err error) {
	err = r.call(ctx, hostwire.CallRunnerOwnsToken, hashParams{hash}, &out)
	return out, err
}

func (r *registrar) TaskNumbers(ctx context.Context, ids []uuid.UUID) (out map[uuid.UUID]int64, err error) {
	err = r.call(ctx, hostwire.CallTaskNumbers, idParams{ids}, &out)
	return out, err
}

func (r *registrar) LoginStarting(ctx context.Context, _ uuid.UUID) error {
	return r.call(ctx, hostwire.CallLoginStarting, nil, nil)
}

func (r *registrar) LoginSent(ctx context.Context, _ uuid.UUID, version int64) error {
	return r.call(ctx, hostwire.CallLoginSent, versionParams{version}, nil)
}

func (r *registrar) SetLoginPlugins(ctx context.Context, _ uuid.UUID, plugins []string) error {
	return r.call(ctx, hostwire.CallSetLoginPlugins, pluginParams{plugins}, nil)
}

func (r *registrar) SetHasLogin(ctx context.Context, _ uuid.UUID, has bool) error {
	return r.call(ctx, hostwire.CallSetHasLogin, hasParams{has}, nil)
}

func (r *registrar) LoginRemoved(ctx context.Context, _ uuid.UUID) error {
	return r.call(ctx, hostwire.CallLoginRemoved, nil, nil)
}
