package inventory

import "testing"

func TestMarkSourcesPriorityAndMatching(t *testing.T) {
	apps := []App{
		{ID: "git", Name: "Git", InstallLocation: `C:\Program Files\Git`},
		{ID: "fd", Name: "fd", InstallLocation: `C:\Users\me\AppData\Local\Programs\fd`},
		{ID: "pix", Name: "PixPin"},
		{ID: "my", Name: "My Custom App 2.1"},
		{ID: "other", Name: "Other Tool", InstallLocation: `C:\Program Files\Other`},
	}
	marks := []SourceMark{
		{Kind: "winget", SourceID: "Git.Git", DisplayName: "git"},
		{Kind: "winget", SourceID: "Some.Package", DisplayName: "fd"},
		{Kind: "github", SourceID: "sharkdp/fd", InstallDir: `C:\Users\me\AppData\Local\Programs\fd\bin`},
		{Kind: "winget", SourceID: "PixPin.PixPin", DisplayName: "PixPin"},
		{Kind: "official", SourceID: "pixpin", DetectName: `(?i)pixpin`},
		{Kind: "custom", SourceID: "myapp", DetectName: `(?i)^my custom`},
		{Kind: "custom", SourceID: "badregex", DetectName: `(`},
	}
	got := MarkSources(apps, marks)
	want := map[string][2]string{
		"git":   {"winget", "Git.Git"},
		"fd":    {"github", "sharkdp/fd"},
		"pix":   {"official", "pixpin"},
		"my":    {"custom", "myapp"},
		"other": {"", ""},
	}
	for _, app := range got {
		w := want[app.ID]
		if app.Source != w[0] || app.SourceID != w[1] {
			t.Errorf("%s source=(%q,%q) want (%q,%q)", app.ID, app.Source, app.SourceID, w[0], w[1])
		}
	}
	if apps[1].Source != "" || apps[2].Source != "" {
		t.Fatalf("input slice was mutated: %+v", apps)
	}
}

func TestMarkSourcesDirPrefixRequiresSeparator(t *testing.T) {
	apps := []App{
		{ID: "a", Name: "A", InstallLocation: `C:\Apps\Foo`},
		{ID: "b", Name: "B", InstallLocation: `C:\Apps\FooBar`},
	}
	got := MarkSources(apps, []SourceMark{{Kind: "github", SourceID: "o/r", InstallDir: `C:\Apps\Foo`}})
	if got[0].Source != "github" {
		t.Fatalf("exact dir should match: %+v", got[0])
	}
	if got[1].Source != "" {
		t.Fatalf("sibling prefix dir must not match: %+v", got[1])
	}
}

func TestMarkSourcesKeepsExistingHigherPriority(t *testing.T) {
	apps := []App{{ID: "a", Name: "Foo", Source: "github", SourceID: "o/r"}}
	got := MarkSources(apps, []SourceMark{{Kind: "winget", SourceID: "Foo.Bar", DisplayName: "Foo"}})
	if got[0].Source != "github" || got[0].SourceID != "o/r" {
		t.Fatalf("higher priority existing source was overwritten: %+v", got[0])
	}
}
