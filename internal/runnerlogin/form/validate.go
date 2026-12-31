// SPDX-License-Identifier: Elastic-2.0

package form

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"unicode/utf8"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/seal"
)

// The bounds of a login and of the plugins. The form of a setup has the same ones.
const (
	MaxShort      = 200
	MaxKey        = 16384
	MaxToken      = 1000
	MaxPlugins    = 20
	maxRepository = 140
)

var (
	marketplaceID = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	pluginID      = regexp.MustCompile(`^[A-Za-z0-9_.-]+@[A-Za-z0-9_.-]+$`)
)

// HasControl reports whether a value holds a control character such as a newline.
func HasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// CheckLine checks a value that must stay on one line, within its length in characters, as the
// contract and the database count it.
func CheckLine(v string, limit int) (gen.FieldErrorCode, bool) {
	switch {
	case utf8.RuneCountInString(v) > limit:
		return gen.TooLong, false
	case HasControl(v):
		return gen.InvalidFormat, false
	}
	return "", true
}

// SigningKeyError checks a signing key. Its error names the field and never holds the key.
func SigningKeyError(field, key string) *gen.FieldError {
	if len(key) > MaxKey {
		f := problem.Field(field, gen.TooLong)
		return &f
	}
	_, _, err := seal.ParseKey(key)
	switch {
	case errors.Is(err, seal.ErrPassphrase):
		f := problem.FieldWithDetail(field, gen.InvalidFormat, err.Error())
		return &f
	case err != nil:
		f := problem.Field(field, gen.InvalidFormat)
		return &f
	}
	return nil
}

// ValidPluginID checks a stored plugin name without a repository or ref.
func ValidPluginID(id string) bool { return len(id) <= maxRepository && pluginID.MatchString(id) }

// PluginErrors checks a list of plugins. field is the name of the list.
func PluginErrors(field string, list []gen.HostSetupPlugin) []gen.FieldError {
	var out []gen.FieldError
	bad := func(name string, code gen.FieldErrorCode) { out = append(out, problem.Field(name, code)) }
	if len(list) > MaxPlugins {
		bad(field, gen.TooLong)
	}
	for i, p := range list {
		if len(p.Marketplace) > maxRepository || !marketplaceID.MatchString(p.Marketplace) || !fs.ValidPath(p.Marketplace) {
			bad(fmt.Sprintf("%s[%d].marketplace", field, i), gen.InvalidFormat)
		}
		// A pin is a tag or a full commit. Without one the plugin follows the default branch.
		if p.Ref != nil && (len(*p.Ref) > 100 || !wire.ValidPinnedRef(*p.Ref)) {
			bad(fmt.Sprintf("%s[%d].ref", field, i), gen.InvalidRef)
		}
		if !ValidPluginID(p.Plugin) {
			bad(fmt.Sprintf("%s[%d].plugin", field, i), gen.InvalidFormat)
		}
	}
	return out
}
