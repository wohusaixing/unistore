package gui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	selectionGlyphOff   = "☐"
	selectionGlyphOn    = "☑"
	selectionGlyphMixed = "▣"
)

// selectionTableColumn is the fixed leading column for batch tables.
func selectionTableColumn() ui.TableColumn {
	return ui.TableColumn{Title: "", Width: 40, Fixed: true}
}

// selectionCell draws a clickable checkbox that reads and writes the same
// selection set Table.SelectMany uses. Keeping the set as the only selection
// state avoids per-row signal synchronization across row remounts.
func selectionCell(selected *ui.Set[string], id, label string) {
	ui.Button(ui.NewMemo(func() string {
		if selected.Has(id) {
			return selectionGlyphOn
		}
		return selectionGlyphOff
	})).OnClick(func() { selected.Toggle(id) }).
		Label("选择 " + label).
		Style(s.Of(s.Width(28), s.Height(24), s.Padding(0)))
}

// selectionHeaderCell puts a tri-state select-all checkbox in the first header
// cell: empty when none are chosen, mixed when some are, and checked when all
// are.
func selectionHeaderCell(selected *ui.Set[string], ids func() []string) func(ui.Element, int) {
	return func(cell ui.Element, col int) {
		if col != 0 {
			return
		}
		cell.Children(func() {
			ui.Button(ui.NewMemo(func() string {
				return selectionHeaderGlyph(selected, ids())
			})).OnClick(func() { toggleAllSelection(selected, ids()) }).
				Label("全选或取消全选").
				Style(s.Of(s.Width(28), s.Height(24), s.Padding(0)))
		})
	}
}

func uniqueSelectionIDs(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func selectionHeaderGlyph(selected *ui.Set[string], ids []string) string {
	ids = uniqueSelectionIDs(ids)
	if len(ids) == 0 {
		return selectionGlyphOff
	}
	chosen := 0
	for _, id := range ids {
		if selected.Has(id) {
			chosen++
		}
	}
	switch {
	case chosen == 0:
		return selectionGlyphOff
	case chosen == len(ids):
		return selectionGlyphOn
	default:
		return selectionGlyphMixed
	}
}

func toggleAllSelection(selected *ui.Set[string], ids []string) {
	ids = uniqueSelectionIDs(ids)
	if len(ids) == 0 {
		return
	}
	all := true
	for _, id := range ids {
		if !selected.Has(id) {
			all = false
			break
		}
	}
	for _, id := range ids {
		selected.Set(id, !all)
	}
}

// appSelectionIDs follows the currently filtered installed list, so the
// tri-state header only selects/unselects rows the user can see.
func (a *guiApp) appSelectionIDs() []string {
	apps := a.filteredApps().Get()
	ids := make([]string, 0, len(apps))
	for _, app := range apps {
		ids = append(ids, app.ID)
	}
	return ids
}

func (a *guiApp) upgradeSelectionIDs() []string {
	rows := a.upgradeRows.Get()
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids
}

func (a *guiApp) toolSelectionIDs() []string {
	rows := a.toolchains.Get()
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids
}

func (a *guiApp) githubSelectionIDs() []string {
	rows := a.githubRows.Get()
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.Repo)
	}
	return ids
}
