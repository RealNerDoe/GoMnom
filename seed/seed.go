// SPDX-License-Identifier: MPL-2.0

// Package seed embeds the built-in data that ships with GoMnom: the
// ingredient catalog and the starter recipes. All of it is CC0-1.0.
package seed

import _ "embed"

// Catalog is the built-in ingredient catalog (JSON, see catalog.json).
//
//go:embed catalog.json
var Catalog []byte

// Recipes are the vegetarian starter recipes (JSON, see recipes.json).
//
//go:embed recipes.json
var Recipes []byte
