package privileged

import (
	"encoding/json"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func residualTestKey(t *testing.T) string {
	t.Helper()
	path := `Software\BC-UniStore\Tests\ResidualService-` + time.Now().Format("150405.000000000")
	key, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.READ|registry.WRITE)
	if err != nil {
		t.Fatal(err)
	}
	if err := key.SetStringValue("Name", "hello-service"); err != nil {
		key.Close()
		t.Fatal(err)
	}
	sub, _, err := registry.CreateKey(registry.CURRENT_USER, path+`\Child`, registry.READ|registry.WRITE)
	if err != nil {
		key.Close()
		t.Fatal(err)
	}
	sub.Close()
	key.Close()
	t.Cleanup(func() { deleteRegistryTree(t, path) })
	return path
}

func TestResidualRegistryDeleteValueAndRestore(t *testing.T) {
	srv := NewServer(ServerOptions{Paths: testPaths(t)})
	path := residualTestKey(t)
	payload, _ := json.Marshal(ResidualRegistryDeleteRequest{Hive: "HKCU", KeyPath: path, Kind: "value", ValueName: "Name"})
	resp := srv.Handle(Request{Action: "residual_registry_delete", Payload: payload})
	if !resp.OK {
		t.Fatalf("delete value: %+v", resp)
	}
	var deleted ResidualRegistryDeleteResult
	if err := json.Unmarshal(resp.Data, &deleted); err != nil {
		t.Fatal(err)
	}
	if deleted.BackupID == "" || deleted.Kind != "value" {
		t.Fatalf("delete result: %+v", deleted)
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.READ)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := key.GetStringValue("Name"); err == nil {
		key.Close()
		t.Fatal("value still exists after service delete")
	}
	key.Close()

	restorePayload, _ := json.Marshal(RegistryRestoreRequest{BackupID: deleted.BackupID})
	restoreResp := srv.Handle(Request{Action: "residual_registry_restore", Payload: restorePayload})
	if !restoreResp.OK {
		t.Fatalf("restore value: %+v", restoreResp)
	}
	key, err = registry.OpenKey(registry.CURRENT_USER, path, registry.READ)
	if err != nil {
		t.Fatal(err)
	}
	value, _, err := key.GetStringValue("Name")
	key.Close()
	if err != nil || value != "hello-service" {
		t.Fatalf("restored value = %q err=%v", value, err)
	}
}

func TestResidualRegistryDeleteFullKeyAndRestore(t *testing.T) {
	srv := NewServer(ServerOptions{Paths: testPaths(t)})
	path := residualTestKey(t)
	payload, _ := json.Marshal(ResidualRegistryDeleteRequest{Hive: "HKCU", KeyPath: path, Kind: "key"})
	resp := srv.Handle(Request{Action: "residual_registry_delete", Payload: payload})
	if !resp.OK {
		t.Fatalf("delete key: %+v", resp)
	}
	var deleted ResidualRegistryDeleteResult
	_ = json.Unmarshal(resp.Data, &deleted)
	if deleted.BackupID == "" || deleted.Kind != "key" {
		t.Fatalf("delete result: %+v", deleted)
	}
	if key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.READ); err == nil {
		key.Close()
		t.Fatal("key still exists after service delete")
	}
	restorePayload, _ := json.Marshal(RegistryRestoreRequest{BackupID: deleted.BackupID})
	restoreResp := srv.Handle(Request{Action: "residual_registry_restore", Payload: restorePayload})
	if !restoreResp.OK {
		t.Fatalf("restore key: %+v", restoreResp)
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.READ)
	if err != nil {
		t.Fatal(err)
	}
	value, _, err := key.GetStringValue("Name")
	key.Close()
	if err != nil || value != "hello-service" {
		t.Fatalf("restored key value = %q err=%v", value, err)
	}
	sub, err := registry.OpenKey(registry.CURRENT_USER, path+`\Child`, registry.READ)
	if err != nil {
		t.Fatalf("restored subkey missing: %v", err)
	}
	sub.Close()
}

func TestResidualRegistryRejectsBadInput(t *testing.T) {
	srv := NewServer(ServerOptions{Paths: testPaths(t)})
	for _, bad := range []ResidualRegistryDeleteRequest{
		{Hive: "HKCR", KeyPath: `Software\X`, Kind: "key"},
		{Hive: "HKCU", KeyPath: "", Kind: "key"},
		{Hive: "HKCU", KeyPath: `Software\X`, Kind: "tree"},
	} {
		payload, _ := json.Marshal(bad)
		resp := srv.Handle(Request{Action: "residual_registry_delete", Payload: payload})
		if resp.OK {
			t.Fatalf("bad request accepted: %+v", bad)
		}
	}
}
