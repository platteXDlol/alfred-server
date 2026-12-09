// Package api embeds the pinned alfred-protocol contract.
// Update it with `make contract VERSION=x.y.z`; never edit openapi.yaml by hand.
package api

import _ "embed"

// OpenAPI is alfred-protocol's openapi.yaml at the pinned version.
//
//go:embed openapi.yaml
var OpenAPI []byte
