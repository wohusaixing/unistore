package cli

import (
	"io"

	"unistore/internal/registryclean"
)

func (a *App) registryScan(w io.Writer, args []string) int {
	fs := newFlags("registry-scan")
	var categories stringList
	fs.Var(&categories, "category", "startup|uninstall|all (repeatable)")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "registry-scan", err)
	}
	result, err := a.Registry.Scan(registryclean.ScanRequest{Categories: categories})
	if err != nil {
		return a.fail(w, "registry-scan", err)
	}
	return a.ok(w, "registry-scan", result)
}

func (a *App) registryExecute(w io.Writer, args []string) int {
	fs := newFlags("registry-execute")
	scanID := fs.String("scan", "", "registry scan id")
	var items stringList
	fs.Var(&items, "item", "candidate id (repeatable)")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "registry-execute", err)
	}
	result, err := a.Registry.Execute(*scanID, items)
	if err != nil {
		return a.fail(w, "registry-execute", err)
	}
	return a.ok(w, "registry-execute", result)
}

func (a *App) registryBackups(w io.Writer, args []string) int {
	fs := newFlags("registry-backups")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "registry-backups", err)
	}
	backups, err := a.Registry.ListBackups()
	if err != nil {
		return a.fail(w, "registry-backups", err)
	}
	return a.ok(w, "registry-backups", map[string]any{"backups": backups})
}

func (a *App) registryRestore(w io.Writer, args []string) int {
	fs := newFlags("registry-restore")
	id := fs.String("id", "", "backup id")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "registry-restore", err)
	}
	result, err := a.Registry.Restore(*id)
	if err != nil {
		return a.fail(w, "registry-restore", err)
	}
	return a.ok(w, "registry-restore", result)
}
