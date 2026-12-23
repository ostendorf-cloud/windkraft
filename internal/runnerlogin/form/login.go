// SPDX-License-Identifier: Elastic-2.0

// Package form holds the plain data of the stored login and the checks of its values. It links no
// database, so the program on a host can use it.
package form

import "github.com/ostendorf-cloud/windkraft/internal/api/gen"

// Field is one field of the login.
type Field struct {
	// Value is empty while the field has none.
	Value string
	// Version is the counter value of the last change, 0 while the field was never set.
	Version int64
}

// ClearedSince reports whether the field was cleared after the version a host has.
func (f Field) ClearedSince(host int64) bool { return f.Value == "" && f.Version > host }

// Login is the stored login, opened, for the code of the server.
type Login struct {
	// Version is the counter of the store.
	Version    int64
	GitName    Field
	GitEmail   Field
	GhToken    Field
	SigningKey Field
	Plugins    []gen.HostSetupPlugin
}
