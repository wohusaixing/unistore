package cleanup

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"unistore/internal/audit"
	"unistore/internal/config"
)

func testEnv(root string) Environment {
	return Environment{
		UserProfile:     filepath.Join(root, "Users", "Tester"),
		LocalAppData:    filepath.Join(root, "Users", "Tester", "AppData", "Local"),
		RoamingAppData:  filepath.Join(root, "Users", "Tester", "AppData", "Roaming"),
		Temp:            filepath.Join(root, "Temp"),
		WindowsDir:      filepath.Join(root, "Windows"),
		ProgramData:     filepath.Join(root, "ProgramData"),
		ProgramFiles:    filepath.Join(root, "Program Files"),
		ProgramFilesX86: filepath.Join(root, "Program Files (x86)"),
		SystemDrive:     "C:",
		IsElevated:      false,
	}
}

func makeDir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	return path
}

func makeFile(t *testing.T, path, content string, age time.Duration) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if age > 0 {
		when := time.Now().Add(-age)
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatalf("chtimes %s: %v", path, err)
		}
	}
	return path
}

func TestNormalizeCategories(t *testing.T) {
	cases := []struct {
		in      []string
		wantLen int
		wantErr bool
	}{
		{nil, 4, false},
		{[]string{"ALL"}, 4, false},
		{[]string{"build"}, 1, false},
		{[]string{"build,ai"}, 2, false},
		{[]string{"system-disk"}, 1, false},
		{[]string{"custom"}, 1, false},
		{[]string{"nope"}, 0, true},
	}
	for _, c := range cases {
		got, err := NormalizeCategories(c.in)
		if c.wantErr {
			if err == nil {
				t.Fatalf("%v: expected error", c.in)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%v: unexpected error %v", c.in, err)
		}
		if len(got) != c.wantLen {
			t.Fatalf("%v: got %v", c.in, got)
		}
	}
}

func TestHardProtection(t *testing.T) {
	root := t.TempDir()
	env := testEnv(root)
	makeDir(t, env.WindowsDir)
	makeDir(t, env.UserProfile)

	if ok, _ := IsHardProtected(env.WindowsDir, env); !ok {
		t.Fatal("WindowsDir must be protected")
	}
	if ok, _ := IsHardProtected(env.UserProfile, env); !ok {
		t.Fatal("UserProfile must be protected")
	}
	if ok, _ := IsHardProtected(root, env); !ok {
		t.Fatal("an ancestor of protected locations must be protected")
	}
	inside := filepath.Join(env.Temp, "junk")
	if ok, _ := IsHardProtected(inside, env); ok {
		t.Fatalf("%s must not be protected", inside)
	}
}

func TestBuildCacheScanner(t *testing.T) {
	root := t.TempDir()
	env := testEnv(root)
	project := makeDir(t, filepath.Join(root, "proj"))
	makeFile(t, filepath.Join(project, "Cargo.toml"), "[package]", 0)
	makeDir(t, filepath.Join(project, "target", "debug"))
	makeFile(t, filepath.Join(project, "package.json"), "{}", 0)
	makeDir(t, filepath.Join(project, "node_modules", "pkg"))
	makeFile(t, filepath.Join(project, "app.csproj"), "<Project/>", 0)
	makeDir(t, filepath.Join(project, "bin", "Debug"))
	makeDir(t, filepath.Join(project, "obj"))
	makeDir(t, filepath.Join(project, "pkg", "__pycache__"))

	ctx := &ScanContext{Roots: []string{root}, Now: time.Now().UTC(), Env: env, MinAgeDays: 3, Categories: []Category{CategoryBuild}}
	items, errs := (&BuildCacheScanner{}).Scan(ctx)
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	found := map[string]bool{}
	for _, item := range items {
		found[filepath.Base(item.Path)] = true
		if !item.Selectable {
			t.Fatalf("build cache %s should be selectable: %s", item.Path, item.BlockedReason)
		}
		if !item.DefaultSelected {
			t.Fatalf("build cache %s should be default selected", item.Path)
		}
	}
	for _, want := range []string{"target", "node_modules", "bin", "obj", "__pycache__"} {
		if !found[want] {
			t.Fatalf("missing %s in %v", want, found)
		}
	}
}

func TestBuildCacheScannerRequiresProjectFile(t *testing.T) {
	root := t.TempDir()
	env := testEnv(root)
	makeDir(t, filepath.Join(root, "random", "target"))
	makeDir(t, filepath.Join(root, "other", "node_modules"))
	ctx := &ScanContext{Roots: []string{root}, Now: time.Now().UTC(), Env: env}
	items, _ := (&BuildCacheScanner{}).Scan(ctx)
	if len(items) != 0 {
		t.Fatalf("expected no candidates without project files, got %d", len(items))
	}
}

func TestAIGenerationScanner(t *testing.T) {
	root := t.TempDir()
	env := testEnv(root)
	comfy := makeDir(t, filepath.Join(root, "ComfyUI"))
	makeFile(t, filepath.Join(comfy, "main.py"), "print(1)", 0)
	makeDir(t, filepath.Join(comfy, "custom_nodes"))
	makeDir(t, filepath.Join(comfy, "output", "2026"))
	makeDir(t, filepath.Join(comfy, "temp"))

	sd := makeDir(t, filepath.Join(root, "stable-diffusion-webui"))
	makeFile(t, filepath.Join(sd, "launch.py"), "", 0)
	makeDir(t, filepath.Join(sd, "outputs", "txt2img-images"))

	ctx := &ScanContext{Roots: []string{root}, Now: time.Now().UTC(), Env: env}
	items, _ := (&AIGenerationScanner{}).Scan(ctx)
	if len(items) != 3 {
		t.Fatalf("expected 3 AI items, got %d: %+v", len(items), items)
	}
	for _, item := range items {
		if item.DefaultSelected {
			t.Fatalf("AI output %s must not be default selected", item.Path)
		}
		if item.Risk != RiskMedium {
			t.Fatalf("AI output %s should be medium risk, got %s", item.Path, item.Risk)
		}
	}
}

func TestSystemDiskScannerUsesAgeFilter(t *testing.T) {
	root := t.TempDir()
	env := testEnv(root)
	makeDir(t, env.Temp)
	makeFile(t, filepath.Join(env.Temp, "old.log"), "old", 10*24*time.Hour)
	makeFile(t, filepath.Join(env.Temp, "new.log"), "new", 0)

	ctx := &ScanContext{Roots: []string{root}, Now: time.Now().UTC(), Env: env, MinAgeDays: 3, Categories: []Category{CategorySystem}}
	items, _ := (&SystemDiskScanner{}).Scan(ctx)
	var sawOld, sawNew bool
	for _, item := range items {
		switch filepath.Base(item.Path) {
		case "old.log":
			sawOld = true
		case "new.log":
			sawNew = true
		}
	}
	if !sawOld {
		t.Fatal("expected old temp file as a candidate")
	}
	if sawNew {
		t.Fatal("new temp file must be filtered by minimum age")
	}
}

func TestCustomRuleScannerWildcard(t *testing.T) {
	root := t.TempDir()
	env := testEnv(root)
	logs := makeDir(t, filepath.Join(root, "data", "logs"))
	makeFile(t, filepath.Join(logs, "a.log"), "a", 5*24*time.Hour)
	makeFile(t, filepath.Join(logs, "keep.txt"), "b", 5*24*time.Hour)
	makeFile(t, filepath.Join(logs, "new.log"), "c", 0)

	cfg := config.Config{Rules: []config.Rule{{
		ID: "cr-test", Name: "logs", Pattern: filepath.Join(logs, "*.log"), MinAgeDays: 3, DefaultSelected: true, Enabled: true,
	}}}
	ctx := &ScanContext{Roots: []string{root}, Now: time.Now().UTC(), Env: env, MinAgeDays: 3, Config: cfg}
	items, errs := (&CustomRuleScanner{}).Scan(ctx)
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 matched file, got %d: %+v", len(items), items)
	}
	if filepath.Base(items[0].Path) != "a.log" {
		t.Fatalf("expected a.log, got %s", items[0].Path)
	}
	if !items[0].DefaultSelected {
		t.Fatal("rule defaultSelected should carry over")
	}
}

// fakeDeleter records calls and simulates delete outcomes.
type fakeDeleter struct {
	paths  []string
	failed map[string]bool
}

func (f *fakeDeleter) Delete(path string, kind ItemKind, mode DeleteMode) DeleteOutcome {
	f.paths = append(f.paths, path)
	if f.failed[path] {
		return DeleteOutcome{Status: "failed", Message: "simulated failure"}
	}
	return DeleteOutcome{Success: true, Status: "deleted"}
}

func newTestService(t *testing.T, env Environment, deleter Deleter) *Service {
	t.Helper()
	paths := config.Paths{
		Root:       t.TempDir(),
		ConfigFile: filepath.Join(t.TempDir(), "config.json"),
		AuditFile:  filepath.Join(t.TempDir(), "events.jsonl"),
		ScansDir:   filepath.Join(t.TempDir(), "scans"),
		ResultsDir: filepath.Join(t.TempDir(), "results"),
	}
	if err := paths.EnsureCreated(); err != nil {
		t.Fatalf("ensure paths: %v", err)
	}
	return NewService(ServiceOptions{
		Paths:    paths,
		Audit:    audit.New(paths.AuditFile),
		Env:      func() Environment { return env },
		Now:      func() time.Time { return time.Now().UTC() },
		Scanners: []Scanner{&BuildCacheScanner{}, &CustomRuleScanner{}},
		Deleter:  deleter,
	})
}

func TestServiceScanAndExecute(t *testing.T) {
	root := t.TempDir()
	env := testEnv(root)
	project := makeDir(t, filepath.Join(root, "proj"))
	makeFile(t, filepath.Join(project, "Cargo.toml"), "[package]", 0)
	target := makeDir(t, filepath.Join(project, "target"))
	makeFile(t, filepath.Join(target, "blob.bin"), "0123456789", 0)

	fake := &fakeDeleter{}
	svc := newTestService(t, env, fake)
	scan, err := svc.Scan(ScanRequest{Categories: []string{"build"}, Roots: []string{root}, MinAgeDays: intPtr(3)})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if scan.TotalItems != 1 {
		t.Fatalf("expected 1 item, got %d", scan.TotalItems)
	}
	if scan.Items[0].SizeBytes < 10 {
		t.Fatalf("expected measured size, got %d", scan.Items[0].SizeBytes)
	}

	loaded, err := svc.LoadScan(scan.ScanID)
	if err != nil {
		t.Fatalf("load scan: %v", err)
	}
	if loaded.ScanID != scan.ScanID {
		t.Fatal("scan id mismatch")
	}

	exec, err := svc.Execute(scan.ScanID, []string{scan.Items[0].ID}, "permanent")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if exec.Succeeded != 1 || exec.Failed != 0 {
		t.Fatalf("unexpected execution: %+v", exec)
	}
	if len(fake.paths) != 1 || fake.paths[0] != target {
		t.Fatalf("deleter got %v, want %s", fake.paths, target)
	}
}

func TestServiceExecuteRejectsStalePathAndHardProtection(t *testing.T) {
	root := t.TempDir()
	env := testEnv(root)
	project := makeDir(t, filepath.Join(root, "proj"))
	makeFile(t, filepath.Join(project, "Cargo.toml"), "", 0)
	target := makeDir(t, filepath.Join(project, "target"))

	fake := &fakeDeleter{}
	svc := newTestService(t, env, fake)
	scan, err := svc.Scan(ScanRequest{Categories: []string{"build"}, Roots: []string{root}})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if err := os.RemoveAll(target); err != nil {
		t.Fatalf("remove: %v", err)
	}
	exec, err := svc.Execute(scan.ScanID, []string{scan.Items[0].ID}, "permanent")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if exec.Skipped != 1 || len(fake.paths) != 0 {
		t.Fatalf("missing path must be skipped without deleting: %+v calls=%v", exec, fake.paths)
	}

	if _, err := svc.Execute(scan.ScanID, nil, "permanent"); err == nil {
		t.Fatal("expected error for empty item selection")
	}
	if _, err := svc.Execute("../evil", []string{"x"}, "permanent"); err == nil {
		t.Fatal("expected invalid scan id to be rejected")
	}
}

func TestServiceRulesLifecycle(t *testing.T) {
	root := t.TempDir()
	env := testEnv(root)
	svc := newTestService(t, env, &fakeDeleter{})

	rule, err := svc.AddRule("微信缓存", filepath.Join(root, "Tencent", "WeChat", "Cache"), 3, false, "手动选择")
	if err != nil {
		t.Fatalf("add rule: %v", err)
	}
	if rule.ID == "" || !rule.Enabled {
		t.Fatalf("unexpected rule: %+v", rule)
	}
	rules, err := svc.ListRules()
	if err != nil || len(rules) != 1 {
		t.Fatalf("list rules: %v %v", rules, err)
	}
	if _, err := svc.AddRule("dup", rule.Pattern, 0, false, ""); err == nil {
		t.Fatal("duplicate pattern must be rejected")
	}
	if _, err := svc.AddRule("protected", env.WindowsDir+`\*`, 0, false, ""); err == nil {
		t.Fatal("rule on a protected location must be rejected")
	}
	updated, err := svc.SetRuleEnabled(rule.ID, false)
	if err != nil || updated.Enabled {
		t.Fatalf("disable rule: %+v %v", updated, err)
	}
	if err := svc.RemoveRule(rule.ID); err != nil {
		t.Fatalf("remove rule: %v", err)
	}
	if rules, _ := svc.ListRules(); len(rules) != 0 {
		t.Fatalf("expected no rules left, got %v", rules)
	}
	if err := svc.RemoveRule("cr-missing"); err == nil {
		t.Fatal("removing an unknown rule must fail")
	}
}

func TestServiceRunExecutesDefaultSelectedOnly(t *testing.T) {
	root := t.TempDir()
	env := testEnv(root)
	project := makeDir(t, filepath.Join(root, "proj"))
	makeFile(t, filepath.Join(project, "Cargo.toml"), "", 0)
	makeDir(t, filepath.Join(project, "target"))
	comfy := makeDir(t, filepath.Join(root, "ComfyUI"))
	makeFile(t, filepath.Join(comfy, "main.py"), "", 0)
	makeDir(t, filepath.Join(comfy, "custom_nodes"))
	makeDir(t, filepath.Join(comfy, "output"))

	fake := &fakeDeleter{}
	svc := NewService(ServiceOptions{
		Paths:    config.DefaultPaths(),
		Audit:    audit.New(filepath.Join(t.TempDir(), "audit.jsonl")),
		Env:      func() Environment { return env },
		Now:      func() time.Time { return time.Now().UTC() },
		Scanners: DefaultScanners(),
		Deleter:  fake,
	})
	// Point the service data directory at a temp directory instead of the real profile.
	svc.paths = config.Paths{
		Root:       t.TempDir(),
		ConfigFile: filepath.Join(t.TempDir(), "config.json"),
		AuditFile:  filepath.Join(t.TempDir(), "events.jsonl"),
		ScansDir:   filepath.Join(t.TempDir(), "scans"),
		ResultsDir: filepath.Join(t.TempDir(), "results"),
	}
	if err := svc.paths.EnsureCreated(); err != nil {
		t.Fatalf("ensure: %v", err)
	}

	run, err := svc.Run(ScanRequest{Categories: []string{"build", "ai"}, Roots: []string{root}, MinAgeDays: intPtr(0)}, "permanent")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if run.Execution.Succeeded != 1 {
		t.Fatalf("expected only the build cache to run, got %+v", run.Execution)
	}
	if len(fake.paths) != 1 || filepath.Base(fake.paths[0]) != "target" {
		t.Fatalf("deleter got %v", fake.paths)
	}
}

func TestDiskAnalyze(t *testing.T) {
	root := t.TempDir()
	env := testEnv(root)
	svc := newTestService(t, env, &fakeDeleter{})
	dir := makeDir(t, filepath.Join(root, "big"))
	makeFile(t, filepath.Join(dir, "a.bin"), string(make([]byte, 2048)), 0)
	makeFile(t, filepath.Join(root, "small.txt"), "hi", 0)

	result, err := svc.AnalyzeDisk(root, 5)
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if result.TotalBytes < 2050 {
		t.Fatalf("expected total size, got %d", result.TotalBytes)
	}
	if len(result.Entries) == 0 || result.Entries[0].Name != "big" {
		t.Fatalf("expected big directory first, got %+v", result.Entries)
	}
	if len(result.LargestFiles) == 0 || filepath.Base(result.LargestFiles[0].Path) != "a.bin" {
		t.Fatalf("expected a.bin as largest file, got %+v", result.LargestFiles)
	}
	if _, err := svc.AnalyzeDisk(filepath.Join(root, "missing"), 5); err == nil {
		t.Fatal("missing path must fail")
	}
	if _, err := svc.AnalyzeDisk(filepath.Join(dir, "a.bin"), 5); err == nil {
		t.Fatal("file path must be rejected")
	}
}

func TestFormatBytes(t *testing.T) {
	cases := map[int64]string{0: "0 B", 512: "512 B", 1024: "1.0 KiB", 1536: "1.5 KiB", 1048576: "1.0 MiB"}
	for in, want := range cases {
		if got := FormatBytes(in); got != want {
			t.Fatalf("FormatBytes(%d) = %q, want %q", in, got, want)
		}
	}
}

func intPtr(v int) *int { return &v }
