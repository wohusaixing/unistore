package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"unistore/internal/cli"
)

func TestMCP_InitializeToolsListAndCleanup(t *testing.T) {
	t.Setenv("UNISTORE_DATA_DIR", t.TempDir())
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Cargo.toml"), []byte("[package]"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "target"), 0o755); err != nil {
		t.Fatal(err)
	}
	requests := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"cleanup_categories","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"cleanup_scan","arguments":{"categories":["build"],"roots":[` + quote(root) + `],"min_age_days":0}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"cleanup_rules_list","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"unknown_tool","arguments":{}}}`,
	}
	var out bytes.Buffer
	srv := New(cli.New(), strings.NewReader(strings.Join(requests, "\n")), &out)
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatalf("serve: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != len(requests) {
		t.Fatalf("responses: %d\n%s", len(lines), out.String())
	}
	responses := map[int]map[string]any{}
	for _, line := range lines {
		var resp map[string]any
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("response json: %v\n%s", err, line)
		}
		id := int(resp["id"].(float64))
		responses[id] = resp
	}
	if _, ok := responses[2]["result"].(map[string]any)["tools"]; !ok {
		t.Fatalf("tools/list missing tools: %v", responses[2])
	}
	tools := responses[2]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 38 {
		t.Fatalf("expected 38 tools, got %d", len(tools))
	}
	if responses[3]["error"] != nil {
		t.Fatalf("cleanup_categories error: %v", responses[3])
	}
	scanResult := responses[4]["result"].(map[string]any)
	if scanResult["isError"] == true {
		t.Fatalf("cleanup_scan failed: %v", scanResult)
	}
	structured := scanResult["structuredContent"].(map[string]any)
	if structured["totalItems"].(float64) != 1 {
		t.Fatalf("scan result: %v", structured)
	}
	fail := responses[6]["result"].(map[string]any)
	if fail["isError"] != true {
		t.Fatalf("unknown tool should be an error: %v", fail)
	}
}

func quote(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}
