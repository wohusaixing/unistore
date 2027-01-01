package residual

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"unistore/internal/cleanup"
	"unistore/internal/inventory"
)

func testScanner(root string) *Scanner {
	return &Scanner{
		Now:          func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) },
		AppData:      filepath.Join(root, "AppData", "Roaming"),
		LocalAppData: filepath.Join(root, "AppData", "Local"),
		ProgramData:  filepath.Join(root, "ProgramData"),
		UserProfile:  filepath.Join(root, "User"),
		Public:       filepath.Join(root, "Public"),
		WindowsDir:   filepath.Join(root, "Windows"),
		ProgramFiles: filepath.Join(root, "Program Files"),
		SkipRegistry: true,
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func byCategory(candidates []Candidate) map[string][]Candidate {
	out := map[string][]Candidate{}
	for _, c := range candidates {
		out[c.Category] = append(out[c.Category], c)
	}
	return out
}

func TestScannerFindsFileResiduals(t *testing.T) {
	root := t.TempDir()
	s := testScanner(root)
	install := filepath.Join(root, "Program Files", "TestApp")
	writeFile(t, filepath.Join(install, "testapp.exe"), "exe")
	writeFile(t, filepath.Join(install, "data.bin"), "data")
	writeFile(t, filepath.Join(s.AppData, "TestApp", "settings.json"), "{}")
	writeFile(t, filepath.Join(s.LocalAppData, "TestApp", "cache.dat"), "cache")
	writeFile(t, filepath.Join(s.LocalAppData, "Programs", "TestApp", "testapp.exe"), "exe")
	writeFile(t, filepath.Join(s.ProgramData, "TestApp", "config.ini"), "x")
	writeFile(t, filepath.Join(s.AppData, "Microsoft", "Windows", "Start Menu", "Programs", "TestApp", "TestApp.lnk"), "C:\\Program Files\\TestApp\\testapp.exe")
	writeFile(t, filepath.Join(s.UserProfile, "Desktop", "TestApp.lnk"), "C:\\Program Files\\TestApp\\testapp.exe")
	writeFile(t, filepath.Join(s.LocalAppData, "Temp", "TestApp", "log.txt"), "log")
	// An unrelated app's data must not be picked up.
	writeFile(t, filepath.Join(s.AppData, "OtherApp", "settings.json"), "{}")

	app := inventory.App{
		ID: "app-test", Name: "TestApp", Publisher: "Test Publisher",
		InstallLocation: install, Scope: "machine",
	}
	scan := s.Scan(app, nil)
	cats := byCategory(scan.Candidates)

	for _, want := range []string{"install_dir", "appdata", "localappdata", "programs", "programdata", "temp", "shortcut"} {
		if len(cats[want]) == 0 {
			t.Errorf("expected category %q, got categories %v", want, keys(cats))
		}
	}
	for _, c := range scan.Candidates {
		if c.Name == "" || c.ID == "" || len(c.Evidence) == 0 {
			t.Errorf("candidate missing identity/evidence: %+v", c)
		}
		if c.Category == "appdata" && strings.Contains(strings.ToLower(c.Path), "otherapp") {
			t.Errorf("unrelated app data was included: %+v", c)
		}
		if !c.DefaultSelected && !c.Blocked && c.Category == "install_dir" {
			t.Errorf("install_dir of uninstalled app should be default-selected when safe: %+v", c)
		}
	}
	if len(cats["install_dir"]) != 1 || cats["install_dir"][0].SizeBytes == 0 {
		t.Errorf("install_dir candidate missing or size not computed: %+v", cats["install_dir"])
	}
	if scan.ScannedUTC.IsZero() || scan.GroupID == "" {
		t.Errorf("scan metadata missing: %+v", scan)
	}
}

func TestScannerProtectsSharedPathAndSystemDirs(t *testing.T) {
	root := t.TempDir()
	s := testScanner(root)
	shared := filepath.Join(s.AppData, "TestApp")
	otherInstall := filepath.Join(shared, "OtherApp")
	writeFile(t, filepath.Join(otherInstall, "other.exe"), "exe")
	// A dangerous install location pointing at the Windows directory.
	writeFile(t, filepath.Join(s.WindowsDir, "testapp.exe"), "exe")

	app := inventory.App{ID: "app-test", Name: "TestApp", InstallLocation: s.WindowsDir}
	remaining := []inventory.App{{ID: "app-other", Name: "OtherApp", InstallLocation: otherInstall, Scope: "user"}}
	scan := s.Scan(app, remaining)
	cats := byCategory(scan.Candidates)

	if len(cats["install_dir"]) == 0 || !cats["install_dir"][0].Blocked || cats["install_dir"][0].DefaultSelected {
		t.Fatalf("Windows dir install location must be blocked: %+v", cats["install_dir"])
	}
	if len(cats["appdata"]) == 0 || !cats["appdata"][0].Blocked || cats["appdata"][0].DefaultSelected {
		t.Fatalf("AppData dir containing another installed app must be blocked: %+v", cats["appdata"])
	}
	if !strings.Contains(cats["appdata"][0].BlockedReason, "OtherApp") {
		t.Errorf("blocked reason should mention the other app: %q", cats["appdata"][0].BlockedReason)
	}
}

func TestScannerProtectsRoots(t *testing.T) {
	root := t.TempDir()
	s := testScanner(root)
	app := inventory.App{ID: "app-x", Name: "TestApp", InstallLocation: filepath.Join(root, "AppData", "Local"), Scope: "user"}
	scan := s.Scan(app, nil)
	for _, c := range scan.Candidates {
		if c.Category == "install_dir" && !c.Blocked {
			t.Fatalf("AppData\\Local root must never be a default-cleaned install dir: %+v", c)
		}
	}
}

func keys(m map[string][]Candidate) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

type fakeRegistry struct {
	keys   []string
	values []string
	fail   bool
}

func (f *fakeRegistry) BackupAndDeleteKey(hive, keyPath string) (string, error) {
	if f.fail {
		return "rb-fail", os.ErrPermission
	}
	f.keys = append(f.keys, hive+`\`+keyPath)
	return "rb-key", nil
}

func (f *fakeRegistry) BackupAndDeleteValue(hive, keyPath, valueName string) (string, error) {
	if f.fail {
		return "rb-fail", os.ErrPermission
	}
	f.values = append(f.values, hive+`\`+keyPath+`\`+valueName)
	return "rb-val", nil
}

func TestExecutorAutoCleanSelectsOnlyDefaultSafe(t *testing.T) {
	reg := &fakeRegistry{}
	var deleted []string
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	exec := NewExecutor(ExecutorOptions{
		Registry: reg, Now: func() time.Time { return now }, IsElevated: false,
		Delete: func(path string, kind cleanup.ItemKind) cleanup.DeleteOutcome {
			deleted = append(deleted, path)
			return cleanup.DeleteOutcome{Success: true, Status: "recycled"}
		},
	})
	scan := ScanResult{GroupID: "rg-test", AppName: "TestApp", Candidates: []Candidate{
		{ID: "r1", Kind: KindRegistryKey, Category: "vendor_key", Name: "key", Hive: "HKCU", KeyPath: `Software\TestApp`, Confidence: ConfidenceVeryGood, DefaultSelected: true},
		{ID: "r2", Kind: KindRegistryValue, Category: "startup", Name: "run", Hive: "HKCU", KeyPath: `Software\Run`, ValueName: "TestApp", Confidence: ConfidenceGood, DefaultSelected: true},
		{ID: "r3", Kind: KindRegistryKey, Category: "vendor_key", Name: "hklm key", Hive: "HKLM", KeyPath: `Software\TestApp`, Confidence: ConfidenceVeryGood, DefaultSelected: true, RequiresElevation: true},
		{ID: "f1", Kind: KindDirectory, Category: "appdata", Name: "dir", Path: `C:\d`, Confidence: ConfidenceVeryGood, DefaultSelected: true},
		{ID: "f2", Kind: KindFile, Category: "shortcut", Name: "lnk", Path: `C:\a.lnk`, Confidence: ConfidenceGood, DefaultSelected: false},
		{ID: "f3", Kind: KindDirectory, Category: "appdata", Name: "shared", Path: `C:\shared`, Confidence: ConfidenceQuestionable, Blocked: true, BlockedReason: "包含其他已安装软件", DefaultSelected: true},
	}}

	res := exec.Execute(scan, true, nil, false)
	if res.Cleaned != 3 || res.Failed != 0 || res.Skipped != 3 || res.Scanned != 6 {
		t.Fatalf("unexpected counts: cleaned=%d failed=%d skipped=%d scanned=%d items=%+v", res.Cleaned, res.Failed, res.Skipped, res.Scanned, res.Items)
	}
	if len(reg.keys) != 1 || reg.keys[0] != `HKCU\Software\TestApp` || len(reg.values) != 1 {
		t.Fatalf("unexpected registry operations: keys=%v values=%v", reg.keys, reg.values)
	}
	if len(deleted) != 1 || deleted[0] != `C:\d` {
		t.Fatalf("unexpected file operations: %v", deleted)
	}
	actions := map[string]string{}
	for _, it := range res.Items {
		actions[it.CandidateID] = it.Action + ":" + it.Message
	}
	if !strings.HasPrefix(actions["r1"], "cleaned") || !strings.Contains(actions["r1"], "rb-key") {
		t.Errorf("r1 should be cleaned with backup id: %s", actions["r1"])
	}
	if !strings.HasPrefix(actions["r3"], "skipped") || !strings.Contains(actions["r3"], "管理员") {
		t.Errorf("HKLM candidate should be skipped without elevation: %s", actions["r3"])
	}
	if !strings.HasPrefix(actions["f2"], "skipped") || !strings.HasPrefix(actions["f3"], "skipped") {
		t.Errorf("review/blocked candidates should be skipped: f2=%s f3=%s", actions["f2"], actions["f3"])
	}
}

func TestExecutorDryRunAndExplicitSelection(t *testing.T) {
	reg := &fakeRegistry{}
	called := 0
	exec := NewExecutor(ExecutorOptions{
		Registry: reg, IsElevated: true,
		Delete: func(path string, kind cleanup.ItemKind) cleanup.DeleteOutcome {
			called++
			return cleanup.DeleteOutcome{Success: true, Status: "recycled"}
		},
	})
	scan := ScanResult{GroupID: "rg-test", Candidates: []Candidate{
		{ID: "r1", Kind: KindRegistryKey, Category: "vendor_key", Name: "key", Hive: "HKCU", KeyPath: `Software\X`, Confidence: ConfidenceVeryGood, DefaultSelected: true},
		{ID: "f2", Kind: KindFile, Category: "shortcut", Name: "lnk", Path: `C:\a.lnk`, Confidence: ConfidenceGood, DefaultSelected: false, Blocked: true, BlockedReason: "shared"},
	}}
	dry := exec.Execute(scan, true, nil, true)
	if dry.Cleaned != 0 || len(reg.keys) != 0 || called != 0 {
		t.Fatalf("dry run must not touch anything: %+v keys=%v called=%d", dry, reg.keys, called)
	}
	if dry.Items[0].Action != "planned" {
		t.Fatalf("dry run default candidate should be planned, got %q", dry.Items[0].Action)
	}
	// Explicit selection without autoClean may select non-default items but never
	// a blocked one.
	res := exec.Execute(scan, false, []string{"f2"}, false)
	if res.Cleaned != 0 || res.Skipped != 2 || called != 0 {
		t.Fatalf("blocked item must never be cleaned even when selected: %+v", res)
	}
	res = exec.Execute(scan, false, []string{"r1"}, false)
	if res.Cleaned != 1 || len(reg.keys) != 1 {
		t.Fatalf("explicit selection should clean r1: %+v", res)
	}
}
