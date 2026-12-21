// SPDX-License-Identifier: Elastic-2.0

package config

import (
	"encoding/base64"
	"errors"
)

// HostsSecretLen is the length of the master key of the hosts in bytes.
const HostsSecretLen = 32

// Hosts holds the settings of the hosts the server sets up over SSH.
type Hosts struct {
	// Secret is the master key that encrypts the SSH keys of the hosts: 32
	// random bytes. The hosts feature is off without it.
	Secret Secret
}

// Enabled reports whether the hosts feature is configured.
func (h Hosts) Enabled() bool { return h.Key() != nil }

// Key returns a copy of the master key, or nil when the feature is off.
func (h Hosts) Key() []byte {
	key, err := base64.StdEncoding.DecodeString(h.Secret.Reveal())
	if err != nil || len(key) != HostsSecretLen {
		return nil
	}
	return key
}

func loadHosts(r *reader) Hosts {
	raw := r.secret("HOSTS_SECRET")
	if raw == "" {
		return Hosts{}
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(key) != HostsSecretLen {
		r.fail("HOSTS_SECRET", errors.New("must be 32 random bytes in base64, for example from `openssl rand -base64 32`"))
		return Hosts{}
	}
	return Hosts{Secret: Secret(raw)}
}
