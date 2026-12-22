// SPDX-License-Identifier: Elastic-2.0

package httpserver

import (
	"context"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// GetInstance returns the label of this installation and its color, both null
// without a label.
func (s Server) GetInstance(context.Context, gen.GetInstanceRequestObject) (gen.GetInstanceResponseObject, error) {
	var out gen.GetInstance200JSONResponse
	if s.Instance.Label != "" {
		color := gen.InstanceColor(s.Instance.Color)
		out.Label, out.Color = &s.Instance.Label, &color
	}
	return out, nil
}
