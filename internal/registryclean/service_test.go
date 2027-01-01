package registryclean

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"

	"unistore/internal/audit"
	"unistore/internal/config"
)

func testService(t *testing.T, startupPath, uninstallPath string) *Service {
	t.Helper()
	paths := config.Paths{
		Root:               t.TempDir(),
		ConfigFile:         filepath.Join(t.TempDir(), "config.json"),
		AuditFile:          filepath.Join(t.TempDir(), "audit.jsonl"),
		ScansDir:           filepath.Join(t.TempDir(), "scans"),
		ResultsDir:         filepath.Join(t.TempDir(), "results"),
		RegistryScansDir:   filepath.Join(t.TempDir(), "registry-scans"),
		RegistryBackupsDir: filepath.Join(t.TempDir(), "registry-backups"),
	}
	if err := paths.EnsureCreated(); err != nil {
		t.Fatal(err)
	}
	var startups []StartupKey
	if startupPath != "" {
		startups = []StartupKey{{Hive: "HKCU", Path: startupPath, Architecture: "64"}}
	}
	var uninstalls []UninstallRoot
	if uninstallPath != "" {
		uninstalls = []UninstallRoot{{Hive: "HKCU", Path: uninstallPath, Architecture: "64", RequiresElevation: false}}
	}
	return NewService(ServiceOptions{
		Paths:          paths,
		Audit:          audit.New(paths.AuditFile),
		Now:            func() time.Time { return time.Now().UTC() },
		IsElevated:     func() bool { return false },
		StartupKeys:    startups,
		UninstallRoots: uninstalls,
	})
}

func testKeyPath(t *testing.T, name string) string {
	t.Helper()
	safe := strings.NewReplacer("/", "_", "\\", "_", " ", "_").Replace(name)
	return `Software\BC-UniStore\Tests\` + safe + "-" + newID("k")[2:]
}

func cleanupKey(t *testing.T, path string) {
	t.Helper()
	_ = deleteKeyTree(registry.CURRENT_USER, path)
}

func TestExtractExecutable(t *testing.T) {
	cases := map[string]string{
		`"C:\Program Files\App\uninst.exe" /S`: `C:\Program Files\App\uninst.exe`,
		`C:\Program Files\App\uninst.exe /S`:   `C:\Program Files\App\uninst.exe`,
		`MsiExec.exe /X{1234}`:                 `MsiExec.exe`,
		`  "C:\Tools\a.exe"  `:                 `C:\Tools\a.exe`,
		``:                                     ``,
	}
	for in, want := range cases {
		if got := extractExecutable(in); got != want {
			t.Fatalf("extractExecutable(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExecutableExists(t *testing.T) {
	if executableExists(`C:\Windows\System32\cmd.exe`) != true {
		t.Fatal("cmd.exe should exist")
	}
	if executableExists(filepath.Join(t.TempDir(), "missing.exe")) {
		t.Fatal("missing exe must not exist")
	}
}

func TestElevationBlocksCandidate(t *testing.T) {
	svc := testService(t, "", "")
	c := svc.candidate(Candidate{Kind: KindStartupValue, Hive: "HKLM", RequiresElevation: true})
	if c.Selectable || c.BlockedReason == "" {
		t.Fatalf("HKLM candidate must be unselectable without elevation: %+v", c)
	}
	if c.DefaultSelected {
		t.Fatal("registry candidates must not be default selected")
	}
}

func TestStartupValueScanExecuteBackupRestore(t *testing.T) {
	startupPath := testKeyPath(t, t.Name())
	defer cleanupKey(t, startupPath)
	key, _, err := registry.CreateKey(registry.CURRENT_USER, startupPath, registry.READ|registry.WRITE)
	if err != nil {
		t.Fatalf("create test key: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "missing-app.exe")
	if err := key.SetStringValue("DeadApp", `"`+missing+`" --arg`); err != nil {
		t.Fatalf("set value: %v", err)
	}
	key.Close()

	svc := testService(t, startupPath, "")
	scan, err := svc.Scan(ScanRequest{Categories: []string{"startup"}})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(scan.Candidates) != 1 {
		t.Fatalf("expected 1 candidate, got %+v", scan.Candidates)
	}
	c := scan.Candidates[0]
	if c.Kind != KindStartupValue || c.ValueName != "DeadApp" || !c.Selectable || c.DefaultSelected {
		t.Fatalf("unexpected candidate: %+v", c)
	}

	exec, err := svc.Execute(scan.ScanID, []string{c.ID})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if exec.Succeeded != 1 || exec.Failed != 0 || exec.Items[0].Backup == "" {
		t.Fatalf("unexpected execution: %+v", exec)
	}
	key, err = registry.OpenKey(registry.CURRENT_USER, startupPath, registry.READ)
	if err != nil {
		t.Fatalf("open key after delete: %v", err)
	}
	_, _, verr := key.GetStringValue("DeadApp")
	key.Close()
	if verr == nil {
		t.Fatal("startup value should be deleted")
	}

	backups, err := svc.ListBackups()
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups: %v %v", backups, err)
	}
	if _, err := svc.Restore(backups[0].ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	key, err = registry.OpenKey(registry.CURRENT_USER, startupPath, registry.READ)
	if err != nil {
		t.Fatalf("open key after restore: %v", err)
	}
	value, _, verr := key.GetStringValue("DeadApp")
	key.Close()
	if verr != nil || value != `"`+missing+`" --arg` {
		t.Fatalf("restored value mismatch: %q %v", value, verr)
	}
	if _, err := svc.Restore(backups[0].ID); err == nil {
		t.Fatal("restore must refuse to overwrite an existing value")
	}
}

func TestOrphanUninstallScanExecuteRestore(t *testing.T) {
	rootPath := testKeyPath(t, t.Name())
	defer cleanupKey(t, rootPath)
	appPath := rootPath + `\TestApp`
	key, _, err := registry.CreateKey(registry.CURRENT_USER, appPath, registry.READ|registry.WRITE)
	if err != nil {
		t.Fatalf("create app key: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "missing-uninstall.exe")
	_ = key.SetStringValue("DisplayName", "Test App 1.0")
	_ = key.SetStringValue("UninstallString", `"`+missing+`" /S`)
	_ = key.SetStringValue("InstallLocation", filepath.Join(t.TempDir(), "missing-install"))
	key.Close()

	svc := testService(t, "", rootPath)
	scan, err := svc.Scan(ScanRequest{Categories: []string{"uninstall"}})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(scan.Candidates) != 1 {
		t.Fatalf("expected 1 candidate, got %+v", scan.Candidates)
	}
	c := scan.Candidates[0]
	if c.Kind != KindOrphanUninstall || c.Name != "Test App 1.0" || !c.Selectable {
		t.Fatalf("unexpected candidate: %+v", c)
	}
	exec, err := svc.Execute(scan.ScanID, []string{c.ID})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if exec.Succeeded != 1 {
		t.Fatalf("unexpected execution: %+v", exec)
	}
	if _, err := registry.OpenKey(registry.CURRENT_USER, appPath, registry.READ); err == nil {
		t.Fatal("orphan uninstall key should be deleted")
	}
	backups, _ := svc.ListBackups()
	if len(backups) != 1 {
		t.Fatalf("backups: %+v", backups)
	}
	if _, err := svc.Restore(backups[0].ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	key, err = registry.OpenKey(registry.CURRENT_USER, appPath, registry.READ)
	if err != nil {
		t.Fatalf("open restored key: %v", err)
	}
	name, _, _ := key.GetStringValue("DisplayName")
	key.Close()
	if name != "Test App 1.0" {
		t.Fatalf("restored DisplayName = %q", name)
	}
}

func TestScanRejectsUnknownCategory(t *testing.T) {
	svc := testService(t, "", "")
	if _, err := svc.Scan(ScanRequest{Categories: []string{"bogus"}}); err == nil {
		t.Fatal("unknown category must be rejected")
	}
}

func TestRestoreRejectsInvalidID(t *testing.T) {
	svc := testService(t, "", "")
	if _, err := svc.Restore("../evil"); err == nil {
		t.Fatal("invalid backup id must be rejected")
	}
}

func TestExecutableExistsExpandsEnvironment(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "tool.exe")
	if err := os.WriteFile(exe, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("UNISTORE_TEST_DIR", dir)
	if !executableExists(`%UNISTORE_TEST_DIR%\tool.exe`) {
		t.Fatal("environment-expanded executable should exist")
	}
}
