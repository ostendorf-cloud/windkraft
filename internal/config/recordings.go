// SPDX-License-Identifier: Elastic-2.0

package config

import (
	"errors"
	"strings"
	"time"
)

// DefaultRecordingRetention is how long a terminal recording is kept.
const DefaultRecordingRetention = 30 * 24 * time.Hour

// Recordings holds the settings of the terminal recordings.
type Recordings struct {
	// DataDir is the directory the server writes recordings to.
	DataDir string
	// Retention is how long a recording is kept after its last output.
	Retention time.Duration
}

func loadRecordings(r *reader) Recordings {
	rec := Recordings{DataDir: r.value("DATA_DIR", "")}
	if strings.ContainsRune(rec.DataDir, 0) {
		r.fail("DATA_DIR", errors.New("is not a valid path"))
	}
	rec.Retention = DefaultRecordingRetention
	d, err := time.ParseDuration(r.value("RECORDING_RETENTION", DefaultRecordingRetention.String()))
	if err != nil || d < time.Hour || d > 10*maxSessionLifetime {
		r.fail("RECORDING_RETENTION", errors.New("must be a duration like 720h between 1h and 87600h"))
	} else {
		rec.Retention = d
	}
	return rec
}
