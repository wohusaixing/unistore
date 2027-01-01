package gui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"unistore/internal/privileged"
)

func TestFindServiceScriptInLayouts(t *testing.T) {
	root := t.TempDir()
	scriptName := "install-service.ps1"

	// Release zip layout: <root>\unistore.exe + <root>\scripts\install-service.ps1
	releaseScripts := filepath.Join(root, "scripts")
	if err := os.MkdirAll(releaseScripts, 0o755); err != nil {
		t.Fatal(err)
	}
	releaseScript := filepath.Join(releaseScripts, scriptName)
	if err := os.WriteFile(releaseScript, []byte("# script"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := findServiceScriptIn(root, t.TempDir(), scriptName)
	if err != nil {
		t.Fatalf("release layout lookup: %v", err)
	}
	if st, _ := os.Stat(got); st == nil {
		t.Fatalf("release script not found: %s", got)
	}

	// Dev layout: <root>\bin\unistore.exe + <root>\scripts\install-service.ps1
	binDir := filepath.Join(root, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err = findServiceScriptIn(binDir, t.TempDir(), scriptName)
	if err != nil {
		t.Fatalf("dev layout lookup: %v", err)
	}
	if !strings.HasSuffix(strings.ToLower(got), `scripts\install-service.ps1`) {
		t.Fatalf("dev script path=%q", got)
	}

	if _, err := findServiceScriptIn(t.TempDir(), t.TempDir(), "missing-service.ps1"); err == nil {
		t.Fatal("missing service script should return an error")
	}
}

func TestFormatServiceStatus(t *testing.T) {
	running := formatServiceStatus(privileged.ServiceStatus{Running: true, Elevated: true, User: "SYSTEM", Version: "0.1.1"})
	for _, want := range []string{"运行中", "管理员权限=是", "SYSTEM", "0.1.1"} {
		if !strings.Contains(running, want) {
			t.Errorf("running status %q missing %q", running, want)
		}
	}
	stopped := formatServiceStatus(privileged.ServiceStatus{Running: false, Message: "pipe missing"})
	for _, want := range []string{"未运行", "可选", "普通用户级功能不受影响"} {
		if !strings.Contains(stopped, want) {
			t.Errorf("stopped status %q missing %q", stopped, want)
		}
	}
}

func TestCompactSettingsText(t *testing.T) {
	if got := compactSettingsText(" a\n b\tc ", 20); got != "a b c" {
		t.Fatalf("compact=%q", got)
	}
	if got := compactSettingsText(strings.Repeat("x", 10), 4); got != "xxxx…" {
		t.Fatalf("compact trunc=%q", got)
	}
}
