// SPDX-License-Identifier: MPL-2.0

// Package buildinfo exposes version information injected at build time.
package buildinfo

// Version is set at build time via
// -ldflags "-X github.com/RealNerDoe/GoMnom/internal/buildinfo.Version=1.2.3".
var Version = "dev"
