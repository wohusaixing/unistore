package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"

	"unistore/internal/config"
	"unistore/internal/privileged"
	"unistore/internal/registryclean"
)

func TestServiceResidualDeleteRestoreThroughPipe(t *testing.T) {
	paths := config.PathsForRoot(t.TempDir())
	if err := paths.EnsureCreated(); err != nil {
		t.Fatal(err)
	}
	pipe := fmt.Sprintf(`\\.\pipe\UniStoreResidualCLITest-%d`, time.Now().UnixNano())
	reg := registryclean.NewService(registryclean.ServiceOptions{Paths: paths, IsElevated: func() bool { return true }})
	srv := privileged.NewServer(privileged.ServerOptions{PipeName: pipe, Paths: paths, Registry: reg})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = privileged.Serve(ctx, srv, pipe) }()
	t.Setenv("UNISTORE_PRIVILEGED_PIPE", pipe)

	client := privileged.NewClient()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if client.Status(ctx).Running {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !client.Status(ctx).Running {
		t.Fatal("test privileged pipe did not start")
	}

	path := fmt.Sprintf(`Software\BC-UniStore\Tests\CLIResidual-%d`, time.Now().UnixNano())
	key, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.READ|registry.WRITE)
	if err != nil {
		t.Fatal(err)
	}
	if err := key.SetStringValue("Value", "cli-hello"); err != nil {
		key.Close()
		t.Fatal(err)
	}
	key.Close()
	defer registry.DeleteKey(registry.CURRENT_USER, path)

	app := &App{}
	var out bytes.Buffer
	if code := app.serviceCommand(&out, []string{"residual-delete", "--hive", "HKCU", "--kind", "value", "--key", path, "--value", "Value"}); code != 0 {
		t.Fatalf("residual-delete CLI failed: %s", out.String())
	}
	text := out.String()
	var envelope struct {
		OK   bool `json:"ok"`
		Data struct {
			BackupID string `json:"backupId"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(text), &envelope); err != nil {
		t.Fatalf("CLI output is not JSON: %v\n%s", err, text)
	}
	if !envelope.OK || envelope.Data.BackupID == "" {
		t.Fatalf("CLI delete output: %s", text)
	}
	key, err = registry.OpenKey(registry.CURRENT_USER, path, registry.READ)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := key.GetStringValue("Value"); err == nil {
		key.Close()
		t.Fatal("value still exists after CLI delete")
	}
	key.Close()

	out.Reset()
	if code := app.serviceCommand(&out, []string{"residual-restore", "--id", envelope.Data.BackupID}); code != 0 {
		t.Fatalf("residual-restore CLI failed: %s", out.String())
	}
	key, err = registry.OpenKey(registry.CURRENT_USER, path, registry.READ)
	if err != nil {
		t.Fatal(err)
	}
	value, _, err := key.GetStringValue("Value")
	key.Close()
	if err != nil || value != "cli-hello" {
		t.Fatalf("restored value = %q err=%v", value, err)
	}
}
