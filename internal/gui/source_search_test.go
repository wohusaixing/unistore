package gui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"unistore/internal/githubreleases"
	"unistore/internal/officialsite"
	"unistore/internal/packages"
)

func TestWingetAndGitHubSearchRows(t *testing.T) {
	winget := wingetSearchRows([]packages.Package{{Name: "Git", ID: "Git.Git", Version: "2.56.1", Source: "winget"}})
	if len(winget) != 1 || winget[0].Key != "winget/Git.Git" || winget[0].Kind != "Winget" || winget[0].ID != "Git.Git" {
		t.Fatalf("unexpected winget row: %+v", winget)
	}
	github := githubSearchRows([]githubreleases.Repo{{FullName: "sharkdp/fd", Description: "A simple, fast alternative to find", Language: "Rust", UpdatedAt: "2027-01-01"}})
	if len(github) != 1 || github[0].Key != "github/sharkdp/fd" || github[0].Kind != "GitHub" || github[0].ID != "sharkdp/fd" {
		t.Fatalf("unexpected github row: %+v", github)
	}
	if github[0].Detail != "A simple, fast alternative to find" {
		t.Fatalf("github detail=%q", github[0].Detail)
	}
}

func TestOfficialSearchRowsCaseInsensitive(t *testing.T) {
	manifests := []officialsite.Manifest{
		{ID: "pixpin", Name: "PixPin", Publisher: "PixPin Inc", Channels: map[string]officialsite.Channel{"stable": {}, "beta": {}}},
		{ID: "myapp", Name: "My App", Publisher: "Example", Custom: true, Channels: map[string]officialsite.Channel{"stable": {}}},
	}
	if all := officialSearchRows(manifests, ""); len(all) != 2 {
		t.Fatalf("empty query rows=%d", len(all))
	}
	rows := officialSearchRows(manifests, "mYaPp")
	if len(rows) != 1 || rows[0].ID != "myapp" || rows[0].Kind != "官网" || rows[0].Version != "stable" {
		t.Fatalf("case-insensitive filter rows=%+v", rows)
	}
	rows = officialSearchRows(manifests, "PIXPIN INC")
	if len(rows) != 1 || rows[0].ID != "pixpin" {
		t.Fatalf("publisher filter rows=%+v", rows)
	}
}

func TestApplySearchResultFillsInstallFields(t *testing.T) {
	a := &guiApp{
		installSource:   ui.NewSignal(0),
		installID:       ui.NewSignal(""),
		installVersion:  ui.NewSignal(""),
		softwareMessage: ui.NewSignal(""),
	}
	a.applySearchResult(sourceSearchRow{Kind: "官网", Name: "PixPin", ID: "pixpin", Version: "beta / stable"})
	if a.installSource.Get() != 2 || a.installID.Get() != "pixpin" || a.installVersion.Get() != "stable" {
		t.Fatalf("official fields: source=%d id=%q version=%q", a.installSource.Get(), a.installID.Get(), a.installVersion.Get())
	}
	a.applySearchResult(sourceSearchRow{Kind: "GitHub", Name: "sharkdp/fd", ID: "sharkdp/fd"})
	if a.installSource.Get() != 1 || a.installID.Get() != "sharkdp/fd" || a.installVersion.Get() != "" {
		t.Fatalf("github fields: source=%d id=%q version=%q", a.installSource.Get(), a.installID.Get(), a.installVersion.Get())
	}
	a.applySearchResult(sourceSearchRow{Kind: "Winget", Name: "Git", ID: "Git.Git", Version: "2.56.1"})
	if a.installSource.Get() != 0 || a.installID.Get() != "Git.Git" {
		t.Fatalf("winget fields: source=%d id=%q", a.installSource.Get(), a.installID.Get())
	}
}
