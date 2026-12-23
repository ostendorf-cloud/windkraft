// SPDX-License-Identifier: Elastic-2.0

package token

import "crypto/rand"

// EnrollPrefix marks the token in the command that adds a host. It is used once.
const EnrollPrefix = "wke_"

// HostPrefix marks the lasting token of the service on a host.
const HostPrefix = "wkh_"

// GenerateEnroll makes the token of a command with the system random source.
func GenerateEnroll() (token string, hash []byte, err error) {
	return NewWithPrefix(rand.Reader, EnrollPrefix)
}

// GenerateHost makes the token of the service on a host with the system random source.
func GenerateHost() (token string, hash []byte, err error) {
	return NewWithPrefix(rand.Reader, HostPrefix)
}
