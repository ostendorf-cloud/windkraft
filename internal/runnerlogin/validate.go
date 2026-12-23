// SPDX-License-Identifier: Elastic-2.0

package runnerlogin

import (
	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runnerlogin/form"
)

// The bounds of a login and of the plugins, as in form.
const (
	MaxShort   = form.MaxShort
	MaxKey     = form.MaxKey
	MaxToken   = form.MaxToken
	MaxPlugins = form.MaxPlugins
)

// HasControl is form.HasControl.
func HasControl(s string) bool { return form.HasControl(s) }

// CheckLine is form.CheckLine.
func CheckLine(v string, limit int) (gen.FieldErrorCode, bool) { return form.CheckLine(v, limit) }

// SigningKeyError is form.SigningKeyError.
func SigningKeyError(field, key string) *gen.FieldError { return form.SigningKeyError(field, key) }

// PluginErrors is form.PluginErrors.
func PluginErrors(field string, list []gen.HostSetupPlugin) []gen.FieldError {
	return form.PluginErrors(field, list)
}
