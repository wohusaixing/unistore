package cli

import (
	"context"
	"io"
	"strings"

	"unistore/internal/cleanup"
)

func (a *App) duplicatesScan(ctx context.Context, w io.Writer, args []string) int {
	_ = ctx
	fs := newFlags("duplicates-scan")
	root := fs.String("root", "", "directory to scan")
	minSize := fs.Int64("min-size", 1024, "minimum file size in bytes")
	maxFiles := fs.Int("max-files", 200000, "maximum files to consider")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "duplicates-scan", err)
	}
	if strings.TrimSpace(*root) == "" {
		return a.fail(w, "duplicates-scan", cleanup.NewError("INVALID_ARGUMENT", "缺少 --root"))
	}
	res, err := a.Deep.ScanDuplicates(*root, *minSize, *maxFiles)
	if err != nil {
		return a.fail(w, "duplicates-scan", cleanup.NewError("DUPLICATES_SCAN_FAILED", err.Error()))
	}
	return a.ok(w, "duplicates-scan", res)
}

func (a *App) duplicatesClean(ctx context.Context, w io.Writer, args []string) int {
	_ = ctx
	fs := newFlags("duplicates-clean")
	scanID := fs.String("scan", "", "duplicate scan id")
	var groups stringList
	fs.Var(&groups, "group", "duplicate group id (repeatable; empty = all groups)")
	mode := fs.String("mode", "recycle", "recycle|permanent")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "duplicates-clean", err)
	}
	if strings.TrimSpace(*scanID) == "" {
		return a.fail(w, "duplicates-clean", cleanup.NewError("INVALID_ARGUMENT", "缺少 --scan"))
	}
	res, err := a.Deep.CleanDuplicates(*scanID, groups, *mode)
	if err != nil {
		return a.fail(w, "duplicates-clean", cleanup.NewError("DUPLICATES_CLEAN_FAILED", err.Error()))
	}
	return a.ok(w, "duplicates-clean", res)
}

func (a *App) emptyScan(ctx context.Context, w io.Writer, args []string) int {
	_ = ctx
	fs := newFlags("empty-scan")
	root := fs.String("root", "", "directory to scan")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "empty-scan", err)
	}
	if strings.TrimSpace(*root) == "" {
		return a.fail(w, "empty-scan", cleanup.NewError("INVALID_ARGUMENT", "缺少 --root"))
	}
	res, err := a.Deep.ScanEmpty(*root)
	if err != nil {
		return a.fail(w, "empty-scan", cleanup.NewError("EMPTY_SCAN_FAILED", err.Error()))
	}
	return a.ok(w, "empty-scan", res)
}

func (a *App) emptyClean(ctx context.Context, w io.Writer, args []string) int {
	_ = ctx
	fs := newFlags("empty-clean")
	scanID := fs.String("scan", "", "empty scan id")
	var items stringList
	fs.Var(&items, "item", "empty item id (repeatable; empty = all items)")
	mode := fs.String("mode", "recycle", "recycle|permanent")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "empty-clean", err)
	}
	if strings.TrimSpace(*scanID) == "" {
		return a.fail(w, "empty-clean", cleanup.NewError("INVALID_ARGUMENT", "缺少 --scan"))
	}
	res, err := a.Deep.CleanEmpty(*scanID, items, *mode)
	if err != nil {
		return a.fail(w, "empty-clean", cleanup.NewError("EMPTY_CLEAN_FAILED", err.Error()))
	}
	return a.ok(w, "empty-clean", res)
}

func (a *App) recycleEmpty(ctx context.Context, w io.Writer, args []string) int {
	_ = ctx
	fs := newFlags("recycle-empty")
	dryRun := fs.Bool("dry-run", false, "show the plan without emptying the Recycle Bin")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "recycle-empty", err)
	}
	res, err := a.Deep.EmptyRecycleBin(*dryRun)
	if err != nil {
		return a.fail(w, "recycle-empty", cleanup.NewError("RECYCLE_EMPTY_FAILED", err.Error()))
	}
	return a.ok(w, "recycle-empty", res)
}
