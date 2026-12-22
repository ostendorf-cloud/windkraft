// SPDX-License-Identifier: Elastic-2.0

// Package gen holds the code of the API: generated from api/openapi.yaml, and
// GetSpec for the document itself.
package gen

import (
	"fmt"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/ostendorf-cloud/windkraft/api"
)

// GetSpec returns the OpenAPI document of the server. Every call parses and
// returns its own document, so a caller may change the one it gets.
func GetSpec() (*openapi3.T, error) {
	spec, err := openapi3.NewLoader().LoadFromData(api.Document)
	if err != nil {
		return nil, fmt.Errorf("load the API document: %w", err)
	}
	return spec, nil
}
