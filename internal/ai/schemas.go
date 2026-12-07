// SPDX-License-Identifier: MPL-2.0

package ai

import (
	"embed"
	"encoding/json"
)

//go:embed schemas/*.json
var schemaFiles embed.FS

// Schema returns the JSON Schema of a job kind's result.
func Schema(kind string) (json.RawMessage, bool) {
	b, err := schemaFiles.ReadFile("schemas/" + kind + ".json")
	if err != nil {
		return nil, false
	}
	return b, true
}
