package gui

import "testing"

func TestAppSourceLabelsAndFilters(t *testing.T) {
	labels := map[string]string{
		"": "注册表", "winget": "Winget", "github": "GitHub",
		"official": "官网", "custom": "自定义", "registry": "注册表", "unknown": "unknown",
	}
	for input, want := range labels {
		if got := appSourceLabel(input); got != want {
			t.Errorf("appSourceLabel(%q)=%q want %q", input, got, want)
		}
	}
	if len(softwareSourceFilters) != 6 {
		t.Fatalf("source filter count=%d want 6", len(softwareSourceFilters))
	}
	if !matchesSourceFilter("winget", 0) || !matchesSourceFilter("github", 0) {
		t.Fatal("filter 0 (all) should match every source")
	}
	checks := []struct {
		source string
		filter int
		want   bool
	}{
		{"winget", 1, true}, {"github", 1, false},
		{"github", 2, true}, {"official", 3, true}, {"custom", 4, true},
		{"", 5, true}, {"winget", 5, false}, {"custom", 4, true}, {"winget", 99, true},
	}
	for _, c := range checks {
		if got := matchesSourceFilter(c.source, c.filter); got != c.want {
			t.Errorf("matchesSourceFilter(%q,%d)=%v want %v", c.source, c.filter, got, c.want)
		}
	}
}

func TestFirstOfficialChannel(t *testing.T) {
	cases := map[string]string{
		"beta / stable": "stable",
		"beta":          "beta",
		"alpha / beta":  "alpha",
		"":              "stable",
	}
	for input, want := range cases {
		if got := firstOfficialChannel(input); got != want {
			t.Errorf("firstOfficialChannel(%q)=%q want %q", input, got, want)
		}
	}
}
