package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"unistore/internal/cleanup"
)

type scanEnvelope struct {
	OK   bool               `json:"ok"`
	Data cleanup.ScanResult `json:"data"`
}

type execEnvelope struct {
	OK   bool                    `json:"ok"`
	Data cleanup.ExecutionResult `json:"data"`
}

func runCLI(t *testing.T, args ...string) (int, []byte) {
	t.Helper()
	app := New()
	var out bytes.Buffer
	code := app.Run(args, &out)
	return code, out.Bytes()
}

func TestCLI_CleanupScanAndExecute(t *testing.T) {
	t.Setenv("UNISTORE_DATA_DIR", t.TempDir())
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Cargo.toml"), []byte("[package]"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "target")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "blob.bin"), bytes.Repeat([]byte("x"), 1024), 0o644); err != nil {
		t.Fatal(err)
	}

	code, raw := runCLI(t, "cleanup-scan", "--category", "build", "--root", root, "--min-age-days", "0")
	if code != 0 {
		t.Fatalf("scan exit %d: %s", code, raw)
	}
	var scan scanEnvelope
	if err := json.Unmarshal(raw, &scan); err != nil {
		t.Fatalf("scan json: %v\n%s", err, raw)
	}
	if !scan.OK || scan.Data.TotalItems != 1 {
		t.Fatalf("unexpected scan: %+v", scan)
	}
	if scan.Data.Items[0].SizeBytes < 1024 {
		t.Fatalf("size not measured: %+v", scan.Data.Items[0])
	}

	code, raw = runCLI(t, "cleanup-execute", "--scan", scan.Data.ScanID, "--item", scan.Data.Items[0].ID, "--mode", "permanent")
	if code != 0 {
		t.Fatalf("execute exit %d: %s", code, raw)
	}
	var exec execEnvelope
	if err := json.Unmarshal(raw, &exec); err != nil {
		t.Fatalf("exec json: %v\n%s", err, raw)
	}
	if !exec.OK || exec.Data.Succeeded != 1 || exec.Data.Failed != 0 {
		t.Fatalf("unexpected execution: %+v", exec)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("target should be deleted: %v", err)
	}
}

func TestCLI_CleanupRulesAndErrors(t *testing.T) {
	t.Setenv("UNISTORE_DATA_DIR", t.TempDir())
	root := t.TempDir()
	code, raw := runCLI(t, "cleanup-rules", "add", "--name", "logs", "--pattern", filepath.Join(root, "*.log"))
	if code != 0 {
		t.Fatalf("rule add exit %d: %s", code, raw)
	}
	var added struct {
		OK   bool `json:"ok"`
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &added); err != nil || !added.OK || added.Data.ID == "" {
		t.Fatalf("rule add output: %v %s", err, raw)
	}
	code, raw = runCLI(t, "cleanup-rules", "list")
	if code != 0 || !bytes.Contains(raw, []byte("logs")) {
		t.Fatalf("rule list exit %d: %s", code, raw)
	}
	code, _ = runCLI(t, "cleanup-rules", "remove", "--id", added.Data.ID)
	if code != 0 {
		t.Fatalf("rule remove exit %d", code)
	}

	code, raw = runCLI(t, "cleanup-scan", "--category", "nope")
	if code != 2 {
		t.Fatalf("invalid category should exit 2, got %d: %s", code, raw)
	}
	code, _ = runCLI(t, "unknown-command")
	if code != 2 {
		t.Fatalf("unknown command should exit 2, got %d", code)
	}
}

func TestCLI_DiskUsageAndHelp(t *testing.T) {
	t.Setenv("UNISTORE_DATA_DIR", t.TempDir())
	code, raw := runCLI(t, "disk-usage", "--root", t.TempDir(), "--limit", "3")
	if code != 0 || !bytes.Contains(raw, []byte(`"ok": true`)) {
		t.Fatalf("disk usage exit %d: %s", code, raw)
	}
	code, raw = runCLI(t, "help")
	if code != 0 || !bytes.Contains(raw, []byte("cleanup-execute")) {
		t.Fatalf("help exit %d: %s", code, raw)
	}
}
