package officialsite

import (
	"strings"
	"testing"

	"unistore/internal/config"
)

func TestSaveCustomJSONAddsReloadsAndRemovesManifest(t *testing.T) {
	svc := New(config.Paths{Root: t.TempDir()}, nil)
	raw := `{"manifests":[{"id":"MyApp","name":"My App","detectNameRegex":"(?i)my app","channels":{"stable":{"versionUrl":"https://example.test/download","versionRegex":"v([0-9.]+)","downloadUrlTemplate":"https://example.test/{version}.exe","silentArgs":"/S","scope":"user","fileType":"exe"}}}]}`
	if err := svc.SaveCustomJSON(raw); err != nil {
		t.Fatalf("save: %v", err)
	}
	list := svc.List()
	foundCustom, foundBuiltin := false, false
	for _, m := range list {
		if m.ID == "myapp" {
			foundCustom = true
			if !m.Custom {
				t.Errorf("myapp should be marked custom: %+v", m)
			}
			if m.DetectName != "(?i)my app" {
				t.Errorf("detect regex not preserved: %q", m.DetectName)
			}
		}
		if m.ID == "pixpin" {
			foundBuiltin = true
			if m.Custom {
				t.Errorf("builtin pixpin must not be marked custom")
			}
		}
	}
	if !foundCustom || !foundBuiltin {
		t.Fatalf("custom=%v builtin=%v", foundCustom, foundBuiltin)
	}
	if !strings.Contains(svc.CustomJSON(), `"myapp"`) {
		t.Fatalf("custom JSON not readable back: %s", svc.CustomJSON())
	}

	if err := svc.SaveCustomJSON(`{bad json`); err == nil {
		t.Fatal("invalid JSON should be rejected")
	}
	if !strings.Contains(svc.CustomJSON(), `"myapp"`) {
		t.Fatal("rejected save must not overwrite existing file")
	}
	if err := svc.SaveCustomJSON(`{"manifests":[{"id":"x","name":"X","channels":{}}]}`); err == nil {
		t.Fatal("manifest without channels should be rejected")
	}
	if err := svc.SaveCustomJSON(`{"manifests":[{"id":"x","name":"X","channels":{"stable":{"versionUrl":"u","versionRegex":"(","downloadUrlTemplate":"d"}}}]}`); err == nil {
		t.Fatal("invalid versionRegex should be rejected")
	}

	if err := svc.SaveCustomJSON(`{"manifests":[]}`); err != nil {
		t.Fatalf("clear: %v", err)
	}
	for _, m := range svc.List() {
		if m.ID == "myapp" {
			t.Fatal("removed custom manifest still present after reload")
		}
	}
	if len(svc.List()) == 0 {
		t.Fatal("builtin manifests should remain after clearing custom sources")
	}
}
