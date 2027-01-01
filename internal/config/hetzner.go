// SPDX-License-Identifier: Elastic-2.0

package config

import (
	"errors"
	"strings"
)

// Hetzner holds the access to the Hetzner project in which people rent servers.
type Hetzner struct {
	// Token reads, writes and deletes in that project. Rentals are off without it.
	Token Secret
}

func loadHetzner(r *reader) Hetzner {
	raw := r.secret("HCLOUD_TOKEN")
	if strings.ContainsFunc(raw, func(c rune) bool { return c <= ' ' || c > '~' }) {
		r.fail("HCLOUD_TOKEN", errors.New("must be one API token of a Hetzner Cloud project, without spaces"))
		return Hetzner{}
	}
	return Hetzner{Token: Secret(raw)}
}
