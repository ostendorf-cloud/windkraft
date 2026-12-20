// SPDX-License-Identifier: Elastic-2.0

package config

import (
	"errors"
	"time"
)

// DefaultUsageRetention is how long the single requests of a run are kept.
const DefaultUsageRetention = 365 * 24 * time.Hour

// Usage holds the settings of the usage of agent runs.
type Usage struct {
	// Retention is how long the single requests of a run are kept. The sums at the run stay.
	Retention time.Duration
}

func loadUsage(r *reader) Usage {
	u := Usage{Retention: DefaultUsageRetention}
	d, err := time.ParseDuration(r.value("USAGE_RETENTION", DefaultUsageRetention.String()))
	if err != nil || d < time.Hour || d > 10*maxSessionLifetime {
		r.fail("USAGE_RETENTION", errors.New("must be a duration like 8760h between 1h and 87600h"))
	} else {
		u.Retention = d
	}
	return u
}
