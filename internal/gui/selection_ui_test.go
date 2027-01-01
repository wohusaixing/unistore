package gui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSelectionTableColumn(t *testing.T) {
	col := selectionTableColumn()
	if !col.Fixed || col.Width != 40 || col.Title != "" {
		t.Fatalf("unexpected selection column: %+v", col)
	}
	if col.Sortable {
		t.Fatal("selection column must not be sortable")
	}
}

func TestSelectionHeaderGlyphAndToggleAll(t *testing.T) {
	selected := ui.NewSet[string]()
	ids := []string{"a", "b", "b", "", "c"}

	if got := selectionHeaderGlyph(selected, nil); got != selectionGlyphOff {
		t.Fatalf("no ids glyph=%q", got)
	}
	unique := uniqueSelectionIDs(ids)
	if len(unique) != 3 {
		t.Fatalf("unique ids=%v", unique)
	}
	if got := selectionHeaderGlyph(selected, ids); got != selectionGlyphOff {
		t.Fatalf("none selected glyph=%q", got)
	}

	selected.Add("a")
	if got := selectionHeaderGlyph(selected, ids); got != selectionGlyphMixed {
		t.Fatalf("some selected glyph=%q want mixed", got)
	}
	toggleAllSelection(selected, ids) // mixed -> all
	for _, id := range []string{"a", "b", "c"} {
		if !selected.Has(id) {
			t.Fatalf("%s should be selected: %v", id, selected.PeekKeys())
		}
	}
	if got := selectionHeaderGlyph(selected, ids); got != selectionGlyphOn {
		t.Fatalf("all selected glyph=%q want on", got)
	}

	selected.Add("stale")
	toggleAllSelection(selected, ids) // all -> clear only current ids
	if selected.Has("a") || selected.Has("b") || selected.Has("c") {
		t.Fatalf("current ids should be cleared: %v", selected.PeekKeys())
	}
	if !selected.Has("stale") {
		t.Fatal("unrelated selection 'stale' must be preserved")
	}
	toggleAllSelection(selected, nil)
	if !selected.Has("stale") {
		t.Fatal("empty ids must not clear unrelated selection")
	}
}
