package gui

import (
	"strings"
	"testing"

	"unistore/internal/packages"
)

func TestSoftwareUpgradeRowsFromPackages(t *testing.T) {
	rows := softwareUpgradeRowsFromPackages([]packages.Package{
		{Name: "Git", ID: "Git.Git", Version: "2.56.1", Available: "2.56.1.2", Source: "winget"},
	})
	if len(rows) != 1 {
		t.Fatalf("rows=%d want 1", len(rows))
	}
	row := rows[0]
	if row.ID != "Git.Git" || row.Name != "Git" || row.Version != "2.56.1" || row.Available != "2.56.1.2" || row.Source != "winget" || row.Status != softwareUpgradePending {
		t.Fatalf("unexpected row: %+v", row)
	}
}

func TestSelectedSoftwareUpgradeTargets(t *testing.T) {
	rows := []softwareUpgradeRow{
		{ID: "A", Name: "A", Status: softwareUpgradePending},
		{ID: "B", Name: "B", Status: softwareUpgradeVerified},
		{ID: "C", Name: "C", Status: softwareUpgradeFailed},
		{ID: "D", Name: "D", Status: softwareUpgradeRunning},
		{ID: "E", Name: "E", Status: softwareUpgradeUnverified},
		{ID: "", Name: "Empty", Status: softwareUpgradePending},
	}
	got := selectedSoftwareUpgradeTargets(rows, []string{"C", "B", "D", "X", "A", "E", ""})
	if len(got) != 3 {
		t.Fatalf("targets=%d want 3: %+v", len(got), got)
	}
	for i, want := range []string{"A", "C", "E"} {
		if got[i].ID != want {
			t.Errorf("target[%d]=%q want %q (table order should be preserved)", i, got[i].ID, want)
		}
	}
	if none := selectedSoftwareUpgradeTargets(rows, nil); len(none) != 0 {
		t.Fatalf("no selection should yield no targets: %+v", none)
	}
}

func TestUpdateSoftwareUpgradeRowIsImmutable(t *testing.T) {
	orig := []softwareUpgradeRow{
		{ID: "A", Version: "1.0", Available: "2.0", Status: softwareUpgradePending},
		{ID: "B", Version: "3.0", Available: "4.0", Status: softwareUpgradePending},
	}
	upd := updateSoftwareUpgradeRow(orig, "A", softwareUpgradeVerified, "版本 1.0 -> 2.0，已回读核验", "2.0", "")
	if orig[0].Status != softwareUpgradePending || orig[0].Version != "1.0" {
		t.Fatalf("original slice was mutated: %+v", orig[0])
	}
	if upd[0].Status != softwareUpgradeVerified || upd[0].Version != "2.0" || upd[0].Message != "版本 1.0 -> 2.0，已回读核验" || upd[0].Advice != "" {
		t.Fatalf("updated row unexpected: %+v", upd[0])
	}
	if upd[1] != orig[1] {
		t.Fatalf("other row changed: %+v", upd[1])
	}
	failed := updateSoftwareUpgradeRow(orig, "B", softwareUpgradeFailed, "1603", "3.0", "以管理员身份重试")
	if failed[1].Advice != "以管理员身份重试" || failed[0] != orig[0] {
		t.Fatalf("advice update unexpected: %+v", failed)
	}
	noMatch := updateSoftwareUpgradeRow(orig, "missing", softwareUpgradeFailed, "x", "9.0", "建议")
	if len(noMatch) != len(orig) || noMatch[0] != orig[0] || noMatch[1] != orig[1] {
		t.Fatalf("missing ID should leave rows unchanged: %+v", noMatch)
	}
}

func TestSoftwareUpgradeStatusLabelAndSnippet(t *testing.T) {
	if label, _ := softwareUpgradeStatusLabel(""); label != softwareUpgradePending {
		t.Errorf("empty status label=%q", label)
	}
	for _, status := range []string{softwareUpgradePending, softwareUpgradeRunning, softwareUpgradeVerified, softwareUpgradeUnverified, softwareUpgradeFailed} {
		if label, _ := softwareUpgradeStatusLabel(status); label != status {
			t.Errorf("status %q label=%q", status, label)
		}
	}
	got := softwareUpgradeSnippet(" line1\r\nline2 ", 40)
	if got != "line1 line2" {
		t.Errorf("snippet trimmed/newline=%q", got)
	}
	if got := softwareUpgradeSnippet(strings.Repeat("x", 20), 10); got != "xxxxxxxxxx…" {
		t.Errorf("snippet truncation=%q", got)
	}
}
