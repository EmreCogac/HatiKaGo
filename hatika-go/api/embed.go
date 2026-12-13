// Package api embeds the hand-written OpenAPI spec, the source of truth for the API.
package api

import _ "embed"

//go:embed openapi.yaml
var Spec []byte
