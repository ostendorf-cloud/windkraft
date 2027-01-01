// SPDX-License-Identifier: Elastic-2.0

// Package hostwire holds the frames between the server and the service on a host.
//
// The protocol between the server and the service on a host. It shares the endpoint of the runner.
// A connection is one of a runner or one of a host, decided by its token, and neither can use a
// frame of the other.
//
// Stable part: hello, welcome, heartbeat and host_service_update never change their form, and a
// host is not refused for its protocol version. An old service could not update itself after an
// upgrade of the server otherwise. All other frames go only to a service of the version of the
// server.
package hostwire

import (
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runnerlogin/form"
)

// RoleHost is the role in the hello of the service on a host.
const RoleHost = "host"

// The stable frames, the welcome and the heartbeat, are the ones of the runner.
type (
	// Welcome is wire.Welcome.
	Welcome = wire.Welcome
	// Heartbeat is wire.Heartbeat.
	Heartbeat = wire.Heartbeat
)

// Types of the frames of a host.
const (
	TypeHostOperation     = "host_operation"
	TypeHostServiceUpdate = "host_service_update"
	TypeHostReply         = "host_reply"
	TypeHostSteps         = "host_steps"
	TypeHostFinished      = "host_finished"
	TypeHostCall          = "host_call"
)

// CloseDeleted tells the service that its host was deleted or its token withdrawn: it stops and
// does not come back.
const CloseDeleted = 4005

// HostHello is the first frame of the service.
type HostHello struct {
	AddAgent bool   `json:"add_agent,omitempty"`
	Type     string `json:"type"`
	Role     string `json:"role"`
	Version  string `json:"version"`
}

// HostOperation asks the service to run one operation. It is one of the fixed kinds: there is no
// frame for a command.
type HostOperation struct {
	Plugins *PluginPlan `json:"plugins,omitempty"`
	Type    string      `json:"type"`
	ID      uuid.UUID   `json:"id"`
	Kind    string      `json:"kind"`
	// Setup is the form of a setup. It holds logins: never log this frame.
	Setup *gen.HostSetup `json:"setup,omitempty"`
	// Login is the stored login for a setup, an update and a send of the login.
	Login *HostLogin `json:"login,omitempty"`
	// RequireSaved makes a remove refuse unless the work of every task is proved to be pushed.
	RequireSaved bool `json:"require_saved,omitempty"`
}

// PluginPlan is the credential-free snapshot for a managed runner.
// Only Update needs sources and the IDs previously installed by the store.
type PluginPlan struct {
	Entries   []gen.HostSetupPlugin `json:"entries,omitempty"`
	Installed []string              `json:"installed,omitempty"`
	Required  []string              `json:"required,omitempty"`
	Accounts  []wire.AccountRef     `json:"accounts,omitempty"`
}

// HostLogin is the stored login and what the host has of it.
type HostLogin struct {
	Login     form.Login `json:"login"`
	Version   *int64     `json:"version,omitempty"`
	Installed []string   `json:"installed,omitempty"`
}

// HostServiceUpdate tells the service to bring itself to a version.
type HostServiceUpdate struct {
	Type    string `json:"type"`
	Version string `json:"version"`
}

// HostReply answers a HostCall.
type HostReply struct {
	Type   string          `json:"type"`
	ID     uuid.UUID       `json:"id"`
	Call   int             `json:"call"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// HostSteps is the list of the steps of an operation after every change.
type HostSteps struct {
	Type  string         `json:"type"`
	ID    uuid.UUID      `json:"id"`
	Steps []gen.HostStep `json:"steps"`
}

// HostFinished ends an operation.
type HostFinished struct {
	Type string    `json:"type"`
	ID   uuid.UUID `json:"id"`
	OK   bool      `json:"ok"`
	// Error says why an operation was refused before its first step.
	Error string `json:"error,omitempty"`
}

// HostCall asks the server for something only it can do. It names no host: the server takes the
// host from the connection.
type HostCall struct {
	Type   string          `json:"type"`
	ID     uuid.UUID       `json:"id"`
	Call   int             `json:"call"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// The methods of a HostCall, the ones of the registrar.
const (
	CallHasRunner       = "has_runner"
	CallRegister        = "register"
	CallEnabled         = "enabled"
	CallSetEnabled      = "set_enabled"
	CallLiveRuns        = "live_runs"
	CallConnection      = "connection"
	CallCutOff          = "cut_off"
	CallRunnerOwnsToken = "runner_owns_token"
	CallTaskNumbers     = "task_numbers"
	CallLoginStarting   = "login_starting"
	CallLoginSent       = "login_sent"
	CallSetLoginPlugins = "set_login_plugins"
	CallSetHasLogin     = "set_has_login"
	CallLoginRemoved    = "login_removed"
)

// ParseHostFrame decodes a JSON frame of either side of a host connection into a pointer to its
// struct.
func ParseHostFrame(data []byte) (any, error) {
	if len(data) > wire.MaxTextFrame {
		return nil, fmt.Errorf("frame of %d bytes exceeds %d", len(data), wire.MaxTextFrame)
	}
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, fmt.Errorf("decode frame type: %w", err)
	}
	var target any
	switch head.Type {
	case wire.TypeHello:
		target = &HostHello{}
	case wire.TypeWelcome:
		target = &Welcome{}
	case wire.TypeHeartbeat:
		target = &Heartbeat{}
	case TypeHostOperation:
		target = &HostOperation{}
	case TypeHostServiceUpdate:
		target = &HostServiceUpdate{}
	case TypeHostReply:
		target = &HostReply{}
	case TypeHostSteps:
		target = &HostSteps{}
	case TypeHostFinished:
		target = &HostFinished{}
	case TypeHostCall:
		target = &HostCall{}
	default:
		return nil, fmt.Errorf("%w: %q", wire.ErrUnknownType, head.Type)
	}
	if err := json.Unmarshal(data, target); err != nil {
		return nil, fmt.Errorf("decode %s frame: %w", head.Type, err)
	}
	return target, nil
}
