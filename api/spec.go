// SPDX-License-Identifier: MPL-2.0

// Package api embeds the OpenAPI document, the binding API contract.
package api

import _ "embed"

// Spec is the OpenAPI 3.1 document in YAML.
//
//go:embed openapi.yaml
var Spec []byte
