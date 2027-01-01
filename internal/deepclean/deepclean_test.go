package deepclean

import (
	"os"
	"path/filepath"
	"testing"

	"unistore/internal/config"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDuplicateAndEmptyCleanup(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "keep.txt")
	b := filepath.Join(root, "copy.txt")
	c := filepath.Join(root, "unique.txt")
	emptyDir := filepath.Join(root, "empty-dir")
	zero := filepath.Join(root, "zero.txt")
	writeTestFile(t, a, "same-content-123")
	writeTestFile(t, b, "same-content-123")
	writeTestFile(t, c, "different-content")
	if err := os.MkdirAll(emptyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, zero, "")

	svc := New(config.PathsForRoot(t.TempDir()), nil)
	dup, err := svc.ScanDuplicates(root, 1, 0)
	if err != nil {
		t.Fatalf("scan duplicates: %v", err)
	}
	if dup.GroupCount != 1 || len(dup.Groups) != 1 || len(dup.Groups[0].Files) != 2 {
		t.Fatalf("unexpected duplicate scan: %+v", dup)
	}
	group := dup.Groups[0]
	if group.WastedBytes != 16 || group.Keep == "" {
		t.Fatalf("unexpected group: %+v", group)
	}
	clean, err := svc.CleanDuplicates(dup.ScanID, []string{group.ID}, "permanent")
	if err != nil {
		t.Fatalf("clean duplicates: %v", err)
	}
	if clean.Succeeded != 1 || clean.Failed != 0 || clean.FreedBytes != 16 {
		t.Fatalf("unexpected duplicate cleanup: %+v", clean)
	}
	if _, err := os.Stat(group.Keep); err != nil {
		t.Fatalf("kept file missing: %v", err)
	}
	deleted := group.Files[1].Path
	if _, err := os.Stat(deleted); !os.IsNotExist(err) {
		t.Fatalf("duplicate still exists: %s", deleted)
	}

	empty, err := svc.ScanEmpty(root)
	if err != nil {
		t.Fatalf("scan empty: %v", err)
	}
	if empty.EntryCount < 2 {
		t.Fatalf("expected empty dir + zero file, got %+v", empty)
	}
	ids := make([]string, 0, len(empty.Entries))
	for _, e := range empty.Entries {
		ids = append(ids, e.ID)
	}
	eclean, err := svc.CleanEmpty(empty.ScanID, ids, "permanent")
	if err != nil {
		t.Fatalf("clean empty: %v", err)
	}
	if eclean.Succeeded != len(empty.Entries) || eclean.Failed != 0 {
		t.Fatalf("unexpected empty cleanup: %+v", eclean)
	}
	if _, err := os.Stat(emptyDir); !os.IsNotExist(err) {
		t.Fatalf("empty dir still exists: %s", emptyDir)
	}
	if _, err := os.Stat(zero); !os.IsNotExist(err) {
		t.Fatalf("zero file still exists: %s", zero)
	}

	rec, err := svc.EmptyRecycleBin(true)
	if err != nil || rec.Status != "planned" {
		t.Fatalf("recycle dry run: %+v err=%v", rec, err)
	}
}
