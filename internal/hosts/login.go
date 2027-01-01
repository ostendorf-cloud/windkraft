// SPDX-License-Identifier: Elastic-2.0

package hosts

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hostwire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runnerlogin"
)

// LoginStore is the stored login. The handlers of runnerlogin are one.
type LoginStore interface {
	Load(ctx context.Context) (runnerlogin.Login, error)
}

// SetLoginStore sets the store of the login. Call it before the handlers serve.
func (h *Handlers) SetLoginStore(s LoginStore) { h.logins = s }

// loginOf is the stored login for the host of a row. Without a store it is empty.
func (h *Handlers) loginOf(ctx context.Context, row sqlcgen.GetHostRow) (HostLogin, error) {
	out := HostLogin{Version: row.LoginVersion}
	if err := json.Unmarshal(row.LoginPlugins, &out.Installed); err != nil {
		return HostLogin{}, fmt.Errorf("read the plugins of the host: %w", err)
	}
	if h.logins == nil {
		return out, nil
	}
	login, err := h.logins.Load(ctx)
	if err != nil {
		return HostLogin{}, err
	}
	out.Login = login
	return out, nil
}

// Changed starts the operation logins on every host that is out of date. A host that is busy or
// cannot be reached stays out of date: a person sends the login again. Nothing repeats by itself.
func (h *Handlers) Changed(ctx context.Context) {
	if h.masterKey == nil || h.setup == nil {
		return
	}
	// The change is committed: a request that ends now must not leave hosts behind.
	ctx = context.WithoutCancel(ctx)
	ids, err := sqlcgen.New(h.pool).ListOutdatedHosts(ctx)
	if err != nil {
		h.logger.Error("list the hosts with an old login", slog.Any("error", err))
		return
	}
	for _, id := range ids {
		h.bus.Publish(events.Event{Kind: events.KindHost, ID: id})
		if _, err := h.start(ctx, id, gen.HostOperationKindLogins, nil, false); err != nil {
			h.logger.Warn("send the login to a host", slog.String("host_id", id.String()), slog.Any("error", err))
		}
	}
}

// bookkeeping writes one fact about the login of a host and tells the pages.
func (r registrar) bookkeeping(hostID uuid.UUID, what string, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	r.h.bus.Publish(events.Event{Kind: events.KindHost, ID: hostID})
	return nil
}

// LoginStarting notes that the host gets login files, before the first one is written.
func (r registrar) LoginStarting(ctx context.Context, hostID uuid.UUID) error {
	return r.bookkeeping(hostID, "note the login of the host", sqlcgen.New(r.h.pool).StartHostLogin(ctx, hostID))
}

// LoginSent notes that the host has the version of the store an operation read at its start.
func (r registrar) LoginSent(ctx context.Context, hostID uuid.UUID, version int64) error {
	return r.bookkeeping(hostID, "note the login of the host",
		sqlcgen.New(r.h.pool).SetHostLoginVersion(ctx, sqlcgen.SetHostLoginVersionParams{ID: hostID, Version: version}))
}

// SetLoginPlugins keeps the plugins that were installed on the host from the list.
func (r registrar) SetLoginPlugins(ctx context.Context, hostID uuid.UUID, plugins []string) error {
	if plugins == nil {
		plugins = []string{}
	}
	data, err := json.Marshal(plugins)
	if err != nil {
		return fmt.Errorf("encode the plugins of the host: %w", err)
	}
	return r.bookkeeping(hostID, "note the plugins of the host",
		sqlcgen.New(r.h.pool).SetHostLoginPlugins(ctx, sqlcgen.SetHostLoginPluginsParams{ID: hostID, LoginPlugins: data}))
}

// SetHasLogin keeps whether the runner user of the host has a complete login.
func (r registrar) SetHasLogin(ctx context.Context, hostID uuid.UUID, has bool) error {
	return r.bookkeeping(hostID, "note the login of the host",
		sqlcgen.New(r.h.pool).SetHostHasLogin(ctx, sqlcgen.SetHostHasLoginParams{ID: hostID, HasLogin: has}))
}

// LoginRemoved notes that a remove took the logins with the runner user.
func (r registrar) LoginRemoved(ctx context.Context, hostID uuid.UUID) error {
	return r.bookkeeping(hostID, "forget the login of the host", sqlcgen.New(r.h.pool).ForgetHostLogin(ctx, hostID))
}

func pluginPlan(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.GetHostRow, login HostLogin, kind gen.HostOperationKind) (*hostwire.PluginPlan, error) {
	plan := &hostwire.PluginPlan{}
	if kind == gen.HostOperationKindUpdate {
		plan.Entries, plan.Installed = login.Login.Plugins, login.Installed
	} else {
		for _, p := range login.Login.Plugins {
			plan.Required = append(plan.Required, p.Plugin)
		}
	}
	if row.RunnerID != nil {
		rows, err := q.ListFurtherAccounts(ctx, *row.RunnerID)
		if err != nil {
			return nil, fmt.Errorf("read assigned accounts: %w", err)
		}
		for _, r := range rows {
			plan.Accounts = append(plan.Accounts, wire.AccountRef{AgentType: gen.AgentType(r.AgentType), Login: r.Login})
		}
	}
	return plan, nil
}
