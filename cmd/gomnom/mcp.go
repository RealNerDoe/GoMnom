// SPDX-License-Identifier: MPL-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/RealNerDoe/GoMnom/internal/buildinfo"
	"github.com/RealNerDoe/GoMnom/internal/mcpagent"
)

// cmdMCP runs the MCP adapter for agents. It never opens the database:
// everything goes through the API with the agent's token.
func cmdMCP(args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	base := fs.String("url", os.Getenv("GOMNOM_MCP_URL"), "base URL of the GoMnom instance")
	tokenFile := fs.String("token-file", "", "file with the service account token (default: GOMNOM_MCP_TOKEN)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	u, err := url.Parse(*base)
	if *base == "" || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("--url must be the http(s) base URL of the instance, e.g. https://meals.example.org")
	}
	token := os.Getenv("GOMNOM_MCP_TOKEN")
	if *tokenFile != "" {
		b, err := os.ReadFile(*tokenFile)
		if err != nil {
			return err
		}
		token = string(b)
	}
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, "gmn_") {
		return errors.New("set GOMNOM_MCP_TOKEN or --token-file to a service account token (gmn_…) with jobs:claim and jobs:complete")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s := &mcpagent.Server{BaseURL: *base, Token: token, Version: buildinfo.Version}
	return s.Serve(ctx, stdin, stdout)
}
