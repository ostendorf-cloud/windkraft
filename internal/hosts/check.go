// SPDX-License-Identifier: Elastic-2.0

package hosts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// Target is how a check reaches a host.
type Target struct {
	Dial DialConfig
	// Store pins or remembers the host key.
	Store HostKeyStore
}

// HostKeyStore saves the key a host showed while none was pinned.
type HostKeyStore interface {
	// Offer saves the key as the one waiting for a confirmation.
	Offer(ctx context.Context, authorizedKey string) error
}

// CheckSteps are the steps of the system check.
func CheckSteps(t Target) []Step { return ops.CheckSteps(t.Ops()) }

// Ops is the target for the steps: they connect over SSH.
func (t Target) Ops() ops.Target {
	out := ops.Target{
		Connect: []Step{{Key: "connect", Check: func(ctx context.Context, s *Session) (bool, string, error) { return connect(ctx, s, t) }}},
		Prove:   func(ctx context.Context, timeout time.Duration) error { return proveSSH(ctx, t.Dial, timeout) },
	}
	if t.Dial.Signer != nil {
		out.OwnKey = t.Dial.Signer.PublicKey().Marshal()
	}
	return out
}

// proveSSH opens a second connection and runs a command over it.
func proveSSH(ctx context.Context, target DialConfig, timeout time.Duration) error {
	target.Timeout = timeout
	r, err := Dial(ctx, target)
	if err != nil {
		return fmt.Errorf("a new SSH connection to the host does not work after the change: %w", err)
	}
	defer func() { _ = r.Close() }()
	res, err := r.Run(ctx, "true", nil)
	if err != nil {
		return fmt.Errorf("a new SSH connection to the host does not work after the change: %w", err)
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("a new SSH connection to the host cannot run a command (exit %d)", res.ExitCode)
	}
	return nil
}

func connect(ctx context.Context, s *Session, t Target) (bool, string, error) {
	r, err := Dial(ctx, t.Dial)
	var hk *HostKeyError
	switch {
	case err == nil:
		s.Remote = r
		return true, fmt.Sprintf("Connected to %s:%d as %s. The host key matches the pinned one.", t.Dial.Address, t.Dial.Port, t.Dial.User), nil
	case errors.As(err, &hk) && !hk.Changed():
		if err := t.Store.Offer(ctx, AuthorizedKey(hk.Offered)); err != nil {
			return false, "", fmt.Errorf("save the host key: %w", err)
		}
		return false, fmt.Sprintf("The host shows the key %s. Compare it with the key on the host, then confirm it. Then run the check again.", ssh.FingerprintSHA256(hk.Offered)), nil
	case errors.As(err, &hk):
		return false, fmt.Sprintf("The host key changed. Pinned: %s. Now: %s. Nothing was sent to the host. If the change is expected, forget the host key and confirm the new one.", ssh.FingerprintSHA256(hk.Pinned), ssh.FingerprintSHA256(hk.Offered)), nil
	case errors.Is(err, ErrLogin):
		return false, fmt.Sprintf("The host refused the key. Add the public key of this host entry to ~/.ssh/authorized_keys of the user %s.", t.Dial.User), nil
	// A dial timeout also matches context.DeadlineExceeded, so only the
	// context says whether the run ended.
	case ctx.Err() != nil:
		return false, "", err
	}
	return false, fmt.Sprintf("Cannot connect to %s:%d. Check the address, the port and the firewall. (%v)", t.Dial.Address, t.Dial.Port, err), nil
}
