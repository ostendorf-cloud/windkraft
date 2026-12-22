// SPDX-License-Identifier: Elastic-2.0

// Package api holds the OpenAPI document of the server.
package api

import _ "embed" // for go:embed

// Document is openapi.yaml as it was at build time. Nobody may change its bytes:
// every reader of the program gets the same ones.
//
//go:embed openapi.yaml
var Document []byte
