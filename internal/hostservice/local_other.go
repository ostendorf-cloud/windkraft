// SPDX-License-Identifier: Elastic-2.0

//go:build !linux

package hostservice

import (
	"context"
	"errors"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// local is only there on Linux: the service manages Linux machines.
type local struct{}

var errNotLinux = errors.New("the service of a host runs on Linux only")

func (local) Root() bool   { return true }
func (local) Close() error { return nil }

func (local) Run(context.Context, string, []byte) (ops.Result, error) {
	return ops.Result{}, errNotLinux
}

func (local) Sudo(context.Context, string, []byte) (ops.Result, error) {
	return ops.Result{}, errNotLinux
}
