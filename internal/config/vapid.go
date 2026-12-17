// SPDX-License-Identifier: Elastic-2.0

package config

import (
	"errors"
	"strings"
)

// VAPID is the key pair and the sender of web push.
type VAPID struct {
	// PublicKey is the public key in base64url. The browser needs it to subscribe.
	PublicKey string
	// PrivateKey signs the messages. A secret.
	PrivateKey Secret
	// Subject names the sender: a mailto: or https: address.
	Subject string
}

// Enabled reports whether push is configured.
func (v VAPID) Enabled() bool { return v.PublicKey != "" && v.PrivateKey.Reveal() != "" }

func loadVAPID(r *reader) VAPID {
	v := VAPID{
		PublicKey:  r.value("VAPID_PUBLIC_KEY", ""),
		PrivateKey: Secret(r.secret("VAPID_PRIVATE_KEY", "")),
		Subject:    r.value("VAPID_SUBJECT", ""),
	}
	hasPublic, hasPrivate := v.PublicKey != "", v.PrivateKey.Reveal() != ""
	switch {
	case hasPublic != hasPrivate:
		r.fail("VAPID_PRIVATE_KEY", errors.New("set both VAPID_PUBLIC_KEY and VAPID_PRIVATE_KEY, or neither"))
	case hasPublic && !strings.HasPrefix(v.Subject, "mailto:") && !strings.HasPrefix(v.Subject, "https://"):
		r.fail("VAPID_SUBJECT", errors.New("must be a mailto: or https:// address when push is on"))
	}
	return v
}
