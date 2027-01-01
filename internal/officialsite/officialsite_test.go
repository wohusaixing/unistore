package officialsite

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"unistore/internal/config"
)

func TestCompareVersion(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"3.7.4.8", "3.8.2.3", -1},
		{"3.8.2.3", "3.7.4.8", 1},
		{"3.8.2.3", "3.8.2.3", 0},
		{"3.8.2", "3.8.2.0", 0},
		{"v3.8.2.3", "3.8.2.3", 0},
		{"", "1.0", -1},
	}
	for _, tc := range cases {
		if got := compareVersion(tc.a, tc.b); got != tc.want {
			t.Errorf("compareVersion(%q,%q)=%d want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestLatestProbesPageAndExpandsTemplate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<a href="PixPin_win_3.8.2.3.exe">download</a>`))
	}))
	defer srv.Close()
	m := Manifest{
		ID: "pixpin", Name: "PixPin", DetectName: `(?i)pixpin`,
		Channels: map[string]Channel{
			"beta": {
				VersionURL: srv.URL + "/download/", VersionRegex: `PixPin_win_([0-9.]+)\.exe`,
				DownloadURLTemplate: "https://download.example/PixPin_win_{version}.exe",
				Scope:               "user", SilentArgs: "/VERYSILENT",
			},
		},
	}
	s := &Service{client: srv.Client(), manifests: map[string]Manifest{"pixpin": m}}
	rel, err := s.latest(context.Background(), m, "beta")
	if err != nil {
		t.Fatalf("latest: %v", err)
	}
	if rel.Version != "3.8.2.3" || rel.DownloadURL != "https://download.example/PixPin_win_3.8.2.3.exe" || rel.Scope != "user" {
		t.Fatalf("unexpected release: %+v", rel)
	}
	if _, err := s.latest(context.Background(), m, "stable"); err == nil {
		t.Fatal("missing channel should error")
	}
}

func TestLatestFullMatchBetaRegex(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html>PixPin Beta 3.8.2.3 ... older 3.7.4.5 ... 3.6.5.1</html>`))
	}))
	defer srv.Close()
	s := New(config.PathsForRoot(t.TempDir()), nil)
	m, err := s.manifest("pixpin")
	if err != nil {
		t.Fatal(err)
	}
	ch := m.Channels["beta"]
	ch.VersionURL = srv.URL + "/beta"
	m.Channels["beta"] = ch
	s.manifests["pixpin"] = m
	rel, err := s.latest(context.Background(), m, "beta")
	if err != nil {
		t.Fatalf("latest: %v", err)
	}
	if rel.Version != "3.8.2.3" {
		t.Fatalf("expected first 3.8.2.3 from page, got %q", rel.Version)
	}
	if rel.DownloadURL != "https://download.pixpinapp.com/PixPin_win_3.8.2.3.exe" {
		t.Fatalf("unexpected download url: %s", rel.DownloadURL)
	}
}

func TestBuiltinAndCustomManifests(t *testing.T) {
	paths := config.PathsForRoot(t.TempDir())
	customDir := filepath.Join(paths.Root, "sources")
	if err := os.MkdirAll(customDir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `{"manifests":[{"id":"myapp","name":"MyApp","channels":{"stable":{"versionUrl":"https://example.test/v","versionRegex":"v([0-9.]+)","downloadUrlTemplate":"https://example.test/MyApp-{version}.exe","silentArgs":"/S","scope":"user"}}}]}`
	if err := os.WriteFile(filepath.Join(customDir, "official-sites.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	s := New(paths, nil)
	list := s.List()
	ids := map[string]bool{}
	for _, m := range list {
		ids[m.ID] = true
	}
	if !ids["pixpin"] || !ids["myapp"] {
		t.Fatalf("expected pixpin + custom myapp, got %v", ids)
	}
	m, err := s.manifest("myapp")
	if err != nil {
		t.Fatal(err)
	}
	if m.DetectName == "" || m.Channels["stable"].VersionURL == "" {
		t.Fatalf("custom manifest not loaded correctly: %+v", m)
	}
}
