// SPDX-License-Identifier: Elastic-2.0

package config

import (
	"errors"
	"net/url"
	"time"
)

// Alert wait threshold bounds.
const (
	// DefaultAlertWaitThreshold is how long a task may wait for a runner
	// before it raises an alarm.
	DefaultAlertWaitThreshold = 15 * time.Minute
	minAlertWaitThreshold     = time.Minute
	maxAlertWaitThreshold     = 168 * time.Hour
)

// Alert holds the settings of the alarm webhook.
type Alert struct {
	// WebhookURL receives the alarms. Empty means no alarms are sent. A secret:
	// it can carry a token.
	WebhookURL Secret
	// WebhookSecret signs the body with HMAC-SHA256 when set. A secret.
	WebhookSecret Secret
	// WaitThreshold is how long a task may wait for a runner before it raises
	// an alarm.
	WaitThreshold time.Duration
}

func loadAlert(r *reader) Alert {
	a := Alert{
		WebhookURL:    Secret(r.secret("ALERT_WEBHOOK_URL")),
		WebhookSecret: Secret(r.secret("ALERT_WEBHOOK_SECRET")),
		WaitThreshold: DefaultAlertWaitThreshold,
	}
	if raw := a.WebhookURL.Reveal(); raw != "" {
		// The error of the parser is dropped: it quotes the URL.
		if u, err := url.Parse(raw); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			r.fail("ALERT_WEBHOOK_URL", errors.New("must be an absolute http:// or https:// URL"))
		}
	} else if a.WebhookSecret.Reveal() != "" {
		r.fail("ALERT_WEBHOOK_SECRET", errors.New("is only allowed together with ALERT_WEBHOOK_URL"))
	}
	d, err := time.ParseDuration(r.value("ALERT_WAIT_THRESHOLD", DefaultAlertWaitThreshold.String()))
	if err != nil || d < minAlertWaitThreshold || d > maxAlertWaitThreshold {
		r.fail("ALERT_WAIT_THRESHOLD", errors.New("must be a duration like 15m between 1m and 168h"))
	} else {
		a.WaitThreshold = d
	}
	return a
}
