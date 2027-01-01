package cli

import (
	"context"
	"io"
	"strings"

	"unistore/internal/cleanup"
	"unistore/internal/githubreleases"
)

func (a *App) githubSearch(ctx context.Context, w io.Writer, args []string) int {
	fs := newFlags("github-search")
	query := fs.String("query", "", "repository search query")
	limit := fs.Int("limit", 10, "max results (1-50)")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "github-search", err)
	}
	if strings.TrimSpace(*query) == "" {
		return a.fail(w, "github-search", cleanup.NewError("INVALID_ARGUMENT", "缺少 --query"))
	}
	repos, err := a.Github.Search(ctx, *query, *limit)
	if err != nil {
		return a.fail(w, "github-search", cleanup.NewError("GITHUB_SEARCH_FAILED", err.Error()))
	}
	return a.ok(w, "github-search", map[string]any{"repositories": repos, "count": len(repos)})
}

func (a *App) githubShow(ctx context.Context, w io.Writer, args []string) int {
	fs := newFlags("github-show")
	repo := fs.String("repo", "", "GitHub repository owner/name")
	version := fs.String("version", "", "release tag (default: latest)")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "github-show", err)
	}
	if strings.TrimSpace(*repo) == "" && fs.NArg() > 0 {
		*repo = fs.Arg(0)
	}
	if strings.TrimSpace(*repo) == "" {
		return a.fail(w, "github-show", cleanup.NewError("INVALID_ARGUMENT", "缺少 --repo owner/name"))
	}
	res, err := a.Github.Show(ctx, *repo, *version)
	if err != nil {
		return a.fail(w, "github-show", cleanup.NewError("GITHUB_SHOW_FAILED", err.Error()))
	}
	return a.ok(w, "github-show", res)
}

func (a *App) githubInstall(ctx context.Context, w io.Writer, args []string) int {
	fs := newFlags("github-install")
	repo := fs.String("repo", "", "GitHub repository owner/name")
	version := fs.String("version", "", "release tag (default: latest)")
	scope := fs.String("scope", "user", "user|machine (machine requires elevation)")
	dir := fs.String("dir", "", "custom install directory (zip only)")
	kind := fs.String("kind", "auto", "asset kind: auto|zip|exe|msi")
	asset := fs.String("asset", "", "exact asset name override")
	dryRun := fs.Bool("dry-run", false, "resolve release/asset and show the plan without installing")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "github-install", err)
	}
	if strings.TrimSpace(*repo) == "" && fs.NArg() > 0 {
		*repo = fs.Arg(0)
	}
	if strings.TrimSpace(*repo) == "" {
		return a.fail(w, "github-install", cleanup.NewError("INVALID_ARGUMENT", "缺少 --repo owner/name"))
	}
	res, err := a.Github.Install(ctx, githubreleases.InstallRequest{
		Repo: *repo, Version: *version, Scope: *scope, Dir: *dir, AssetKind: *kind, AssetName: *asset, DryRun: *dryRun,
	})
	if err != nil {
		return a.fail(w, "github-install", cleanup.NewError("GITHUB_INSTALL_FAILED", err.Error()))
	}
	return a.ok(w, "github-install", res)
}

func (a *App) githubUpgrade(ctx context.Context, w io.Writer, args []string) int {
	fs := newFlags("github-upgrade")
	repo := fs.String("repo", "", "GitHub repository owner/name")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "github-upgrade", err)
	}
	if strings.TrimSpace(*repo) == "" && fs.NArg() > 0 {
		*repo = fs.Arg(0)
	}
	if strings.TrimSpace(*repo) == "" {
		return a.fail(w, "github-upgrade", cleanup.NewError("INVALID_ARGUMENT", "缺少 --repo owner/name"))
	}
	res, err := a.Github.Upgrade(ctx, *repo)
	if err != nil {
		return a.fail(w, "github-upgrade", cleanup.NewError("GITHUB_UPGRADE_FAILED", err.Error()))
	}
	return a.ok(w, "github-upgrade", res)
}

func (a *App) githubList(w io.Writer) int {
	entries := a.Github.List()
	return a.ok(w, "github-list", map[string]any{"installed": entries, "count": len(entries)})
}
