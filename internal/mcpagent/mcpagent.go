// SPDX-License-Identifier: MPL-2.0

// Package mcpagent exposes the agent job API as a Model Context Protocol
// server on stdio, so MCP clients (Claude Code, Claude Desktop and others)
// can work on GoMnom jobs. It is a thin adapter: every call goes to the
// HTTP API with the agent's bearer token, nothing touches the database.
package mcpagent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ProtocolVersion is the newest MCP revision this server speaks.
const ProtocolVersion = "2025-06-18"

var supportedVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

// Server answers MCP requests by calling the GoMnom API.
type Server struct {
	BaseURL string // e.g. https://meals.example.org
	Token   string // gmn_… with jobs:claim and jobs:complete
	Version string // GoMnom build, reported as server version
	HTTP    *http.Client
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func object(props map[string]any, required ...string) map[string]any {
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

var (
	str      = map[string]any{"type": "string"}
	jobKinds = map[string]any{"type": "string", "enum": []string{"recipe.generate", "mealplan.suggest_order", "ingredient.suggest_mapping"}}
	tools    = []tool{
		{Name: "claim_job", Description: "Lease the oldest waiting GoMnom job of the household. Returns the job with its input and a " +
			"lease token, or says that none is waiting. The lease lasts five minutes; call heartbeat_job for longer work.",
			InputSchema: object(map[string]any{"kinds": map[string]any{"type": "array", "items": jobKinds}})},
		{Name: "get_result_schema", Description: "The JSON Schema the result of a job kind must match.",
			InputSchema: object(map[string]any{"kind": jobKinds}, "kind")},
		{Name: "heartbeat_job", Description: "Extend a job's lease by five minutes.",
			InputSchema: object(map[string]any{"jobId": str, "leaseToken": str}, "jobId", "leaseToken")},
		{Name: "complete_job", Description: "Deliver a job's result. GoMnom validates it; on rejection the answer lists the " +
			"problems and how many corrections remain, so fix them and call complete_job again with the same lease.",
			InputSchema: object(map[string]any{"jobId": str, "leaseToken": str, "result": map[string]any{"type": "object"}}, "jobId", "leaseToken", "result")},
		{Name: "fail_job", Description: "Give a job back with a reason, e.g. when no valid result is possible.",
			InputSchema: object(map[string]any{"jobId": str, "leaseToken": str, "reason": str}, "jobId", "leaseToken", "reason")},
	}
)

// Serve reads newline-delimited JSON-RPC messages from r and writes the
// answers to w until r ends or ctx is canceled.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 8<<20)
	enc := json.NewEncoder(w)
	for sc.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			if err := enc.Encode(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "parse error"}}); err != nil {
				return err
			}
			continue
		}
		if len(req.ID) == 0 {
			continue // notification, e.g. notifications/initialized
		}
		res, rerr := s.handle(ctx, req)
		if err := enc.Encode(rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: res, Error: rerr}); err != nil {
			return err
		}
	}
	return sc.Err()
}

func (s *Server) handle(ctx context.Context, req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := ProtocolVersion
		for _, v := range supportedVersions {
			if v == p.ProtocolVersion {
				version = v
			}
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "gomnom", "version": s.Version},
			"instructions": "Tools for GoMnom meal planning jobs. Claim a job, read its input, build a result that matches " +
				"the kind's schema (use only catalog ingredient ids, never relax diets, allergens or devices), then complete it.",
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": tools}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{-32602, "invalid params"}
		}
		text, err := s.call(ctx, p.Name, p.Arguments)
		if errors.Is(err, errUnknownTool) {
			return nil, &rpcError{-32602, err.Error()}
		}
		if err != nil {
			return toolResult(err.Error(), true), nil
		}
		return toolResult(text, false), nil
	}
	return nil, &rpcError{-32601, "method not found: " + req.Method}
}

func toolResult(text string, isError bool) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isError}
}

var errUnknownTool = errors.New("unknown tool")

func (s *Server) call(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	var a struct {
		Kinds      []string       `json:"kinds"`
		Kind       string         `json:"kind"`
		JobID      string         `json:"jobId"`
		LeaseToken string         `json:"leaseToken"`
		Result     map[string]any `json:"result"`
		Reason     string         `json:"reason"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", fmt.Errorf("invalid arguments: %w", err)
		}
	}
	job := "/agent/jobs/" + url.PathEscape(a.JobID)
	switch name {
	case "claim_job":
		body := map[string]any{}
		if len(a.Kinds) > 0 {
			body["kinds"] = a.Kinds
		}
		out, status, err := s.api(ctx, http.MethodPost, "/agent/jobs/claim", body)
		if status == http.StatusNoContent {
			return "No job is waiting.", err
		}
		return out, err
	case "get_result_schema":
		out, _, err := s.api(ctx, http.MethodGet, "/agent/schemas/"+url.PathEscape(a.Kind), nil)
		return out, err
	case "heartbeat_job":
		out, _, err := s.api(ctx, http.MethodPost, job+"/heartbeat", map[string]any{"leaseToken": a.LeaseToken})
		return out, err
	case "complete_job":
		out, _, err := s.api(ctx, http.MethodPost, job+"/complete", map[string]any{"leaseToken": a.LeaseToken, "result": a.Result})
		return out, err
	case "fail_job":
		out, _, err := s.api(ctx, http.MethodPost, job+"/fail", map[string]any{"leaseToken": a.LeaseToken, "reason": a.Reason})
		return out, err
	}
	return "", fmt.Errorf("%w %q", errUnknownTool, name)
}

// api calls the GoMnom API; problems come back as errors with the
// server's answer, so the model sees the validation details.
func (s *Server) api(ctx context.Context, method, path string, body any) (string, int, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return "", 0, err
		}
		rd = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(s.BaseURL, "/")+"/api/v1"+path, rd)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Authorization", "Bearer "+s.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := s.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("GoMnom is not reachable: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", resp.StatusCode, err
	}
	if resp.StatusCode >= 400 {
		return "", resp.StatusCode, fmt.Errorf("GoMnom answered %d: %s", resp.StatusCode, data)
	}
	return string(data), resp.StatusCode, nil
}
