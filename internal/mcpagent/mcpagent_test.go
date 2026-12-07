// SPDX-License-Identifier: MPL-2.0

package mcpagent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServe(t *testing.T) {
	var completed map[string]any
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gmn_test" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/api/v1/agent/jobs/claim":
			w.WriteHeader(http.StatusNoContent)
		case "/api/v1/agent/jobs/j1/complete":
			_ = json.NewDecoder(r.Body).Decode(&completed)
			w.WriteHeader(422)
			_, _ = io.WriteString(w, `{"title":"Validation failed","remainingCorrections":2}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer api.Close()

	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"claim_job","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"complete_job","arguments":{"jobId":"j1","leaseToken":"gml_x","result":{"recipes":[]}}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"rm_rf","arguments":{}}}`,
		`not json`,
	}, "\n")
	var out bytes.Buffer
	s := &Server{BaseURL: api.URL + "/", Token: "gmn_test", Version: "test"}
	if err := s.Serve(context.Background(), strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	var res []map[string]any
	dec := json.NewDecoder(&out)
	for dec.More() {
		var m map[string]any
		if err := dec.Decode(&m); err != nil {
			t.Fatal(err)
		}
		res = append(res, m)
	}
	if len(res) != 6 {
		t.Fatalf("%d answers (notifications get none): %v", len(res), res)
	}
	if v := res[0]["result"].(map[string]any)["protocolVersion"]; v != "2025-03-26" {
		t.Errorf("negotiated %v", v)
	}
	if n := len(res[1]["result"].(map[string]any)["tools"].([]any)); n != 5 {
		t.Errorf("%d tools", n)
	}
	text := func(i int) (string, bool) {
		r := res[i]["result"].(map[string]any)
		return r["content"].([]any)[0].(map[string]any)["text"].(string), r["isError"].(bool)
	}
	if s, isErr := text(2); isErr || s != "No job is waiting." {
		t.Errorf("claim: %q %v", s, isErr)
	}
	if s, isErr := text(3); !isErr || !strings.Contains(s, "remainingCorrections") || completed["leaseToken"] != "gml_x" {
		t.Errorf("complete: %q %v %v", s, isErr, completed)
	}
	if res[4]["error"] == nil || res[5]["error"].(map[string]any)["code"].(float64) != -32700 {
		t.Errorf("errors: %v %v", res[4], res[5])
	}
}
