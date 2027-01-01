package registryclean

import (
	"fmt"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"

	"unistore/internal/config"
)

func newResidualTestService(t *testing.T) (*Service, string) {
	t.Helper()
	name := fmt.Sprintf(`Software\UniStoreResidualTest-%d`, time.Now().UnixNano())
	t.Cleanup(func() {
		_ = deleteKeyTree(registry.CURRENT_USER, name)
	})
	return NewService(ServiceOptions{
		Paths:      config.PathsForRoot(t.TempDir()),
		IsElevated: func() bool { return true },
	}), name
}

func TestBackupAndDeleteValueAndRestore(t *testing.T) {
	svc, path := newResidualTestService(t)
	key, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	if err := key.SetStringValue("Value", "hello-residual"); err != nil {
		key.Close()
		t.Fatal(err)
	}
	key.Close()

	backupID, err := svc.BackupAndDeleteValue("HKCU", path, "Value")
	if err != nil {
		t.Fatalf("backup+delete value: %v", err)
	}
	if backupID == "" {
		t.Fatal("missing backup id")
	}
	key, err = registry.OpenKey(registry.CURRENT_USER, path, registry.READ)
	if err != nil {
		t.Fatalf("key should still exist: %v", err)
	}
	if _, _, err := key.GetValue("Value", nil); err == nil {
		key.Close()
		t.Fatal("value was not deleted")
	}
	key.Close()

	if _, err := svc.Restore(backupID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	key, err = registry.OpenKey(registry.CURRENT_USER, path, registry.READ)
	if err != nil {
		t.Fatal(err)
	}
	defer key.Close()
	value, _, err := key.GetStringValue("Value")
	if err != nil || value != "hello-residual" {
		t.Fatalf("value not restored: value=%q err=%v", value, err)
	}
}

func TestBackupAndDeleteKeyAndRestore(t *testing.T) {
	svc, path := newResidualTestService(t)
	key, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	if err := key.SetStringValue("Name", "residual-key"); err != nil {
		key.Close()
		t.Fatal(err)
	}
	sub, _, err := registry.CreateKey(registry.CURRENT_USER, path+`\Child`, registry.ALL_ACCESS)
	if err != nil {
		key.Close()
		t.Fatal(err)
	}
	if err := sub.SetDWordValue("Enabled", 1); err != nil {
		sub.Close()
		key.Close()
		t.Fatal(err)
	}
	sub.Close()
	key.Close()

	backupID, err := svc.BackupAndDeleteKey("HKCU", path)
	if err != nil {
		t.Fatalf("backup+delete key: %v", err)
	}
	if backupID == "" {
		t.Fatal("missing backup id")
	}
	if k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.READ); err == nil {
		k.Close()
		t.Fatal("key was not deleted")
	}

	if _, err := svc.Restore(backupID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	key, err = registry.OpenKey(registry.CURRENT_USER, path, registry.READ)
	if err != nil {
		t.Fatal(err)
	}
	name, _, err := key.GetStringValue("Name")
	key.Close()
	if err != nil || name != "residual-key" {
		t.Fatalf("key value not restored: name=%q err=%v", name, err)
	}
	sub, err = registry.OpenKey(registry.CURRENT_USER, path+`\Child`, registry.READ)
	if err != nil {
		t.Fatalf("subkey not restored: %v", err)
	}
	enabled, _, err := sub.GetIntegerValue("Enabled")
	sub.Close()
	if err != nil || enabled != 1 {
		t.Fatalf("subkey value not restored: enabled=%d err=%v", enabled, err)
	}
}
