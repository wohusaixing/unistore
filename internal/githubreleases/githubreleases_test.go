package githubreleases

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"unistore/internal/config"
)

func TestSelectAssetPrefersWindowsX64MsvcZip(t *testing.T) {
	assets := []Asset{
		{Name: "tool-v10.2.0-x86_64-unknown-linux-gnu.tar.gz"},
		{Name: "tool-v10.2.0-x86_64-unknown-linux-musl.zip"},
		{Name: "tool-v10.2.0-aarch64-pc-windows-msvc.zip"},
		{Name: "tool-v10.2.0-i686-pc-windows-msvc.zip"},
		{Name: "tool-v10.2.0-x86_64-pc-windows-msvc.zip"},
		{Name: "tool-symbols.zip"},
	}
	choice, err := SelectAsset(assets)
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	if choice.Asset.Name != "tool-v10.2.0-x86_64-pc-windows-msvc.zip" {
		t.Fatalf("wrong asset: %+v", choice)
	}
}

func TestSelectAssetRejectsUnsupportedOnly(t *testing.T) {
	_, err := SelectAsset([]Asset{
		{Name: "tool-linux.zip"},
		{Name: "tool-arm64.zip"},
		{Name: "tool-arm64.exe"},
		{Name: "source-code.zip"},
	})
	if err == nil {
		t.Fatal("expected error when no Windows x64 zip exists")
	}
}

func TestCompareTag(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v10.2.0", "v10.3.0", -1},
		{"v10.3.0", "v10.2.0", 1},
		{"10.2.0", "v10.2.0", 0},
		{"v1.0.0", "v2.0.0", -1},
		{"v1.10.0", "v1.9.0", 1},
		{"v1.0.0-beta", "v1.0.0", -1},
	}
	for _, tc := range cases {
		if got := compareTag(tc.a, tc.b); got != tc.want {
			t.Errorf("compareTag(%q,%q)=%d want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractZipRejectsTraversalAndSymlink(t *testing.T) {
	dir := t.TempDir()
	for name, files := range map[string]map[string]string{
		"traversal.zip": {"../evil.txt": "evil"},
		"absolute.zip":  {"/evil.txt": "evil"},
	} {
		zp := filepath.Join(dir, name)
		if err := os.WriteFile(zp, makeZip(t, files), 0o644); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(dir, strings.TrimSuffix(name, ".zip"))
		if _, err := extractZip(zp, out); err == nil {
			t.Errorf("%s: expected extraction to fail", name)
		}
	}

	// Symlink entries are rejected even inside the destination.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	h := &zip.FileHeader{Name: "link"}
	h.SetMode(os.ModeSymlink | 0o777)
	if _, err := zw.CreateHeader(h); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	linkZip := filepath.Join(dir, "symlink.zip")
	if err := os.WriteFile(linkZip, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := extractZip(linkZip, filepath.Join(dir, "out")); err == nil {
		t.Fatal("expected symlink zip to be rejected")
	}
}

func TestInstallUpgradeAndShowWithMockGitHubAPI(t *testing.T) {
	zipV1 := makeZip(t, map[string]string{"tool-v1.0.0/fd.exe": "v1"})
	zipV2 := makeZip(t, map[string]string{"tool-v1.1.0/fd.exe": "v2"})
	sum1 := sha256.Sum256(zipV1)
	sum2 := sha256.Sum256(zipV2)

	var serverURL string
	mux := http.NewServeMux()
	writeRelease := func(w http.ResponseWriter, tag string, data []byte, sum [32]byte) {
		assetName := fmt.Sprintf("tool-%s-x86_64-pc-windows-msvc.zip", tag)
		rel := map[string]any{
			"tag_name": tag, "name": "Tool " + tag, "html_url": "https://example.test/acme/tool/releases/" + tag,
			"assets": []map[string]any{{
				"name": assetName, "size": len(data),
				"browser_download_url": serverURL + "/assets/" + assetName,
				"digest":               "sha256:" + hex.EncodeToString(sum[:]),
			}},
		}
		_ = json.NewEncoder(w).Encode(rel)
	}
	mux.HandleFunc("/repos/acme/tool/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		writeRelease(w, "v1.1.0", zipV2, sum2)
	})
	mux.HandleFunc("/repos/acme/tool/releases/tags/v1.0.0", func(w http.ResponseWriter, r *http.Request) {
		writeRelease(w, "v1.0.0", zipV1, sum1)
	})
	mux.HandleFunc("/assets/tool-v1.0.0-x86_64-pc-windows-msvc.zip", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(zipV1) })
	mux.HandleFunc("/assets/tool-v1.1.0-x86_64-pc-windows-msvc.zip", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(zipV2) })
	mux.HandleFunc("/search/repositories", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"full_name": "acme/tool", "stargazers_count": 42}}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	serverURL = srv.URL

	client := New(config.PathsForRoot(t.TempDir()), nil)
	client.base = srv.URL
	client.http = srv.Client()
	client.token = ""
	installDir := filepath.Join(t.TempDir(), "Programs", "tool")

	res, err := client.Install(context.Background(), InstallRequest{Repo: "acme/tool", Version: "v1.0.0", Dir: installDir})
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if res.Status != "verified" || res.ToTag != "v1.0.0" || res.Files != 1 {
		t.Fatalf("unexpected install result: %+v", res)
	}
	got, err := os.ReadFile(filepath.Join(installDir, "fd.exe"))
	if err != nil || string(got) != "v1" {
		t.Fatalf("installed file: %q err=%v", string(got), err)
	}
	if len(client.List()) != 1 {
		t.Fatalf("expected 1 installed entry, got %+v", client.List())
	}

	up, err := client.Upgrade(context.Background(), "acme/tool")
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if up.Status != "verified" || up.Action != "github_upgrade" || up.FromTag != "v1.0.0" || up.ToTag != "v1.1.0" {
		t.Fatalf("unexpected upgrade result: %+v", up)
	}
	got, _ = os.ReadFile(filepath.Join(installDir, "fd.exe"))
	if string(got) != "v2" {
		t.Fatalf("upgraded file content = %q, want v2", string(got))
	}
	again, err := client.Upgrade(context.Background(), "acme/tool")
	if err != nil {
		t.Fatalf("second upgrade: %v", err)
	}
	if again.Status != "up-to-date" {
		t.Fatalf("second upgrade should be up-to-date: %+v", again)
	}

	show, err := client.Show(context.Background(), "acme/tool", "")
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	if show.Tag != "v1.1.0" || show.Choice.Asset.Name != "tool-v1.1.0-x86_64-pc-windows-msvc.zip" {
		t.Fatalf("unexpected show: %+v", show)
	}
	repos, err := client.Search(context.Background(), "tool", 5)
	if err != nil || len(repos) != 1 || repos[0].FullName != "acme/tool" {
		t.Fatalf("unexpected search: %+v err=%v", repos, err)
	}
}

func TestInstallRejectsDigestMismatch(t *testing.T) {
	zipV1 := makeZip(t, map[string]string{"fd.exe": "v1"})
	var serverURL string
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/acme/tool/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v1.0.0",
			"assets": []map[string]any{{
				"name": "tool-x86_64-pc-windows-msvc.zip", "browser_download_url": serverURL + "/a.zip",
				"digest": "sha256:" + strings.Repeat("0", 64),
			}},
		})
	})
	mux.HandleFunc("/a.zip", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(zipV1) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	serverURL = srv.URL
	client := New(config.PathsForRoot(t.TempDir()), nil)
	client.base = srv.URL
	client.http = srv.Client()
	res, err := client.Install(context.Background(), InstallRequest{Repo: "acme/tool", Dir: filepath.Join(t.TempDir(), "tool")})
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if res.Status != "failed" || !strings.Contains(res.Message, "digest") {
		t.Fatalf("expected digest failure, got %+v", res)
	}
	if _, statErr := os.Stat(filepath.Join(t.TempDir(), "tool")); statErr == nil {
		t.Fatal("install dir should not exist after digest mismatch")
	}
}

func TestUnsafeInstallDir(t *testing.T) {
	if !unsafeInstallDir(`C:\`) || !unsafeInstallDir(`C:\Windows`) || !unsafeInstallDir(`C:\Windows\System32`) {
		t.Fatal("drive root and Windows dirs must be unsafe")
	}
	if unsafeInstallDir(filepath.Join(t.TempDir(), "Programs", "tool")) {
		t.Fatal("temp program dir should be safe")
	}
}
