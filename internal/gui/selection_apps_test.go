package gui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"unistore/internal/inventory"
)

func TestAppSelectionIDsRespectsSearchAndSourceFilter(t *testing.T) {
	a := &guiApp{
		apps: ui.NewSignalFunc([]inventory.App{
			{ID: "git", Name: "Git", Publisher: "The Git Development Community", Source: "winget"},
			{ID: "fd", Name: "fd", Publisher: "sharkdp", Source: "github"},
			{ID: "other", Name: "Other", Publisher: "Example", Source: "registry"},
		}, nil),
		appQuery:     ui.NewSignal(""),
		sourceFilter: ui.NewSignal(0),
	}
	if got := a.appSelectionIDs(); len(got) != 3 {
		t.Fatalf("all ids=%v want 3", got)
	}

	a.sourceFilter.Set(2) // GitHub
	if got := a.appSelectionIDs(); len(got) != 1 || got[0] != "fd" {
		t.Fatalf("github ids=%v want [fd]", got)
	}

	a.sourceFilter.Set(0)
	a.appQuery.Set("git")
	if got := a.appSelectionIDs(); len(got) != 1 || got[0] != "git" {
		t.Fatalf("search ids=%v want [git]", got)
	}

	// Header select-all must only touch visible rows; unrelated selection stays.
	selected := ui.NewSet[string]()
	a.appQuery.Set("")
	a.sourceFilter.Set(2) // fd only
	ids := a.appSelectionIDs()
	toggleAllSelection(selected, ids)
	if !selected.Has("fd") || selected.Has("git") || selected.Has("other") {
		t.Fatalf("filtered select-all selected wrong rows: %v", selected.PeekKeys())
	}
	toggleAllSelection(selected, ids)
	if selected.Has("fd") {
		t.Fatal("second header toggle should clear filtered rows")
	}
}
