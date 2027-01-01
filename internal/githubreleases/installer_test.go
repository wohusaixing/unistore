package githubreleases

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"unistore/internal/config"
)

func TestSelectAssetSupportsExeAndMsi(t *testing.T) {
	withBoth := []Asset{
		{Name: "LocalSend-1.19.1-windows-x86-64.exe"},
		{Name: "LocalSend-CLI-1.19.1-windows-x86-64.exe"},
		{Name: "LocalSend-1.19.1-windows-x86-64.zip"},
		{Name: "LocalSend-1.19.1-windows-arm-64.exe"},
	}
	auto, err := SelectAsset(withBoth)
	if err != nil || auto.Kind != "zip" || auto.Asset.Name != "LocalSend-1.19.1-windows-x86-64.zip" {
		t.Fatalf("auto should prefer portable zip: %+v err=%v", auto, err)
	}
	exeOnly := []Asset{
		{Name: "LocalSend-CLI-1.19.1-windows-x86-64.exe"},
		{Name: "LocalSend-1.19.1-windows-x86-64.exe"},
		{Name: "LocalSend-1.19.1-windows-arm-64.exe"},
	}
	exe, err := SelectAsset(exeOnly)
	if err != nil || exe.Kind != "exe" || exe.Asset.Name != "LocalSend-1.19.1-windows-x86-64.exe" {
		t.Fatalf("exe-only should pick the GUI exe over CLI and arm64: %+v err=%v", exe, err)
	}
	explicit, err := selectAsset(withBoth, "exe", "")
	if err != nil || explicit.Asset.Name != "LocalSend-1.19.1-windows-x86-64.exe" {
		t.Fatalf("explicit exe kind failed: %+v err=%v", explicit, err)
	}
	byName, err := selectAsset(withBoth, "", "LocalSend-CLI-1.19.1-windows-x86-64.exe")
	if err != nil || byName.Asset.Name != "LocalSend-CLI-1.19.1-windows-x86-64.exe" {
		t.Fatalf("exact asset name failed: %+v err=%v", byName, err)
	}
	msi, err := SelectAsset([]Asset{
		{Name: "Sunshine-Windows-ARM64-installer.msi"},
		{Name: "Sunshine-Windows-AMD64-installer.msi"},
	})
	if err != nil || msi.Kind != "msi" || msi.Asset.Name != "Sunshine-Windows-AMD64-installer.msi" {
		t.Fatalf("msi selection failed: %+v err=%v", msi, err)
	}
	if _, err := selectAsset([]Asset{{Name: "Tool-linux-x86_64.exe"}}, "exe", ""); err == nil {
		t.Fatal("linux exe must be rejected")
	}
	if _, err := selectAsset(withBoth, "dmg", ""); err == nil {
		t.Fatal("unsupported kind must be rejected")
	}
}

func TestInstallerCommandHeuristics(t *testing.T) {
	dir := t.TempDir()
	inno := filepath.Join(dir, "inno-setup.exe")
	if err := os.WriteFile(inno, []byte("...This file was created with Inno Setup..."), 0o644); err != nil {
		t.Fatal(err)
	}
	name, args := installerCommand(inno, "exe", "user")
	if name != inno || !containsAny(strings.Join(args, " "), "/VERYSILENT") || !containsAny(strings.Join(args, " "), "/CURRENTUSER") {
		t.Fatalf("inno command: name=%q args=%v", name, args)
	}
	nsis := filepath.Join(dir, "nsis-setup.exe")
	if err := os.WriteFile(nsis, []byte("...Nullsoft Install System..."), 0o644); err != nil {
		t.Fatal(err)
	}
	name, args = installerCommand(nsis, "exe", "machine")
	if name != nsis || len(args) != 1 || args[0] != "/S" {
		t.Fatalf("nsis command: name=%q args=%v", name, args)
	}
	name, args = installerCommand(filepath.Join(dir, "package.msi"), "msi", "user")
	if name != "msiexec.exe" || len(args) != 4 || args[0] != "/i" || args[2] != "/qn" || args[3] != "/norestart" {
		t.Fatalf("msi command: name=%q args=%v", name, args)
	}
}

func TestInstallExeWithFakeInstaller(t *testing.T) {
	payload := bytes.Repeat([]byte("MZ"), 80)
	sum := sha256.Sum256(payload)
	assetName := "Tool-2.0.0-windows-x86-64.exe"
	var serverURL string
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/acme/tool/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v2.0.0",
			"assets": []map[string]any{{
				"name": assetName, "browser_download_url": serverURL + "/" + assetName,
				"size": len(payload), "digest": "sha256:" + hex.EncodeToString(sum[:]),
			}},
		})
	})
	mux.HandleFunc("/"+assetName, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(payload) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	serverURL = srv.URL

	client := New(config.PathsForRoot(t.TempDir()), nil)
	client.base = srv.URL
	client.http = srv.Client()
	client.token = ""
	var calls [][]string
	client.runInstaller = func(ctx context.Context, path string, args []string, timeout time.Duration) (int, string, error) {
		calls = append(calls, append([]string{path}, args...))
		return 0, "fake installer output", nil
	}
	client.detectApp = func(repo string) (string, string, string) {
		return "2.0.0", `C:\Users\tester\AppData\Local\Programs\Tool`, "Tool 2.0.0"
	}

	res, err := client.Install(context.Background(), InstallRequest{Repo: "acme/tool"})
	if err != nil {
		t.Fatalf("install exe: %v", err)
	}
	if res.Status != "verified" || res.Kind != "exe" || res.Asset != assetName {
		t.Fatalf("unexpected exe install result: %+v", res)
	}
	if res.InstallDir != `C:\Users\tester\AppData\Local\Programs\Tool` || res.InstallerExitCode != 0 {
		t.Fatalf("installer result fields wrong: %+v", res)
	}
	if len(calls) != 1 || len(calls[0]) != 2 || calls[0][1] != "/S" {
		t.Fatalf("unexpected installer invocation: %v", calls)
	}
	list := client.List()
	if len(list) != 1 || list[0].Kind != "exe" || list[0].Tag != "v2.0.0" || list[0].DisplayName != "Tool 2.0.0" {
		t.Fatalf("unexpected state after exe install: %+v", list)
	}
	up, err := client.Upgrade(context.Background(), "acme/tool")
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if up.Status != "up-to-date" || up.FromTag != "v2.0.0" {
		t.Fatalf("expected up-to-date exe state: %+v", up)
	}
}
