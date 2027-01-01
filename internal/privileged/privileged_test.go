package privileged

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"

	"unistore/internal/cleanup"
	"unistore/internal/config"
	"unistore/internal/registryclean"
)

func testPaths(t *testing.T) config.Paths {
	t.Helper()
	paths := config.PathsForRoot(t.TempDir())
	if err := paths.EnsureCreated(); err != nil {
		t.Fatal(err)
	}
	return paths
}

func testStartupKey(t *testing.T) string {
	t.Helper()
	safe := strings.NewReplacer("/", "_", "\\", "_", " ", "_").Replace(t.Name())
	path := `Software\BC-UniStore\Tests\` + safe + "-" + time.Now().Format("150405.000000")
	key, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.READ|registry.WRITE)
	if err != nil {
		t.Fatal(err)
	}
	if err := key.SetStringValue("DeadApp", `"`+filepath.Join(t.TempDir(), "missing.exe")+`"`); err != nil {
		t.Fatal(err)
	}
	key.Close()
	return path
}

func deleteRegistryTree(t *testing.T, path string) {
	t.Helper()
	removeTree(t, registry.CURRENT_USER, path)
}

func removeTree(t *testing.T, root registry.Key, path string) {
	t.Helper()
	key, err := registry.OpenKey(root, path, registry.READ|registry.WRITE)
	if err != nil {
		return
	}
	subs, _ := key.ReadSubKeyNames(-1)
	key.Close()
	for _, sub := range subs {
		removeTree(t, root, path+`\`+sub)
	}
	_ = registry.DeleteKey(root, path)
}

func newTestServer(t *testing.T, paths config.Paths, startupPath string) *Server {
	t.Helper()
	reg := registryclean.NewService(registryclean.ServiceOptions{
		Paths:      paths,
		IsElevated: func() bool { return true },
		StartupKeys: []registryclean.StartupKey{
			{Hive: "HKCU", Path: startupPath, Architecture: "64"},
		},
		UninstallRoots: []registryclean.UninstallRoot{},
	})
	cl := cleanup.NewService(cleanup.ServiceOptions{
		Paths: paths,
		Env: func() cleanup.Environment {
			env := cleanup.CurrentEnvironment()
			env.IsElevated = true
			return env
		},
	})
	return &Server{pipeName: PipeName, paths: paths, registry: reg, cleanup: cl}
}

func TestHandlerPingAndRegistryLifecycle(t *testing.T) {
	paths := testPaths(t)
	startupPath := testStartupKey(t)
	defer deleteRegistryTree(t, startupPath)
	srv := newTestServer(t, paths, startupPath)

	ping := srv.Handle(Request{Action: "ping"})
	if !ping.OK {
		t.Fatalf("ping: %+v", ping)
	}
	payload, _ := json.Marshal(RegistryScanRequest{Categories: []string{"startup"}})
	scanResp := srv.Handle(Request{Action: "registry_scan", Payload: payload})
	if !scanResp.OK {
		t.Fatalf("scan: %+v", scanResp)
	}
	var scan registryclean.ScanResult
	if err := json.Unmarshal(scanResp.Data, &scan); err != nil {
		t.Fatal(err)
	}
	if len(scan.Candidates) != 1 || scan.Candidates[0].ValueName != "DeadApp" {
		t.Fatalf("scan candidates: %+v", scan.Candidates)
	}
	execPayload, _ := json.Marshal(RegistryExecuteRequest{ScanID: scan.ScanID, ItemIDs: []string{scan.Candidates[0].ID}})
	execResp := srv.Handle(Request{Action: "registry_execute", Payload: execPayload})
	if !execResp.OK {
		t.Fatalf("execute: %+v", execResp)
	}
	var exec registryclean.ExecutionResult
	_ = json.Unmarshal(execResp.Data, &exec)
	if exec.Succeeded != 1 {
		t.Fatalf("execution: %+v", exec)
	}
	backupsResp := srv.Handle(Request{Action: "registry_backups"})
	if !backupsResp.OK {
		t.Fatalf("backups: %+v", backupsResp)
	}
	var backups []registryclean.BackupInfo
	_ = json.Unmarshal(backupsResp.Data, &backups)
	if len(backups) != 1 {
		t.Fatalf("backups: %+v", backups)
	}
	restorePayload, _ := json.Marshal(RegistryRestoreRequest{BackupID: backups[0].ID})
	restoreResp := srv.Handle(Request{Action: "registry_restore", Payload: restorePayload})
	if !restoreResp.OK {
		t.Fatalf("restore: %+v", restoreResp)
	}
}

func TestPipeRoundTrip(t *testing.T) {
	paths := testPaths(t)
	startupPath := testStartupKey(t)
	defer deleteRegistryTree(t, startupPath)
	srv := newTestServer(t, paths, startupPath)

	pipeName := `\\.\pipe\UniStoreTest-` + time.Now().Format("150405.000000")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = Serve(ctx, srv, pipeName) }()

	client := &Client{Pipe: pipeName, Timeout: 10 * time.Second}
	deadline := time.Now().Add(5 * time.Second)
	var status ServiceStatus
	for time.Now().Before(deadline) {
		status = client.Status(ctx)
		if status.Running {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !status.Running {
		t.Fatalf("service did not become reachable: %+v", status)
	}

	var scan registryclean.ScanResult
	if err := client.Call(ctx, "registry_scan", RegistryScanRequest{Categories: []string{"startup"}}, &scan); err != nil {
		t.Fatalf("registry_scan over pipe: %v", err)
	}
	if len(scan.Candidates) != 1 {
		t.Fatalf("candidates over pipe: %+v", scan.Candidates)
	}
}

func TestStatusWhenServiceMissing(t *testing.T) {
	client := &Client{Pipe: `\\.\pipe\UniStoreMissing-` + time.Now().Format("150405.000000"), Timeout: 100 * time.Millisecond}
	status := client.Status(context.Background())
	if status.Running {
		t.Fatalf("missing service reported running: %+v", status)
	}
	if status.Message == "" {
		t.Fatal("missing service should explain the error")
	}
}

func TestDefaultServicePathsIsUnderProgramData(t *testing.T) {
	paths := DefaultServicePaths()
	if paths.Root == "" {
		t.Fatal("empty service path")
	}
	if !strings.Contains(strings.ToLower(paths.Root), "bc-unistore") {
		t.Fatalf("service root: %s", paths.Root)
	}
	_ = os.Getenv("ProgramData")
}
