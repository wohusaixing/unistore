package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"unistore/internal/audit"
	"unistore/internal/cleanup"
	"unistore/internal/config"
	"unistore/internal/deepclean"
	"unistore/internal/githubreleases"
	"unistore/internal/inventory"
	"unistore/internal/officialsite"
	"unistore/internal/packages"
	"unistore/internal/registryclean"
	"unistore/internal/software"
	"unistore/internal/toolchain"
)

// Version is the UniStore release version. Release builds override it with:
// -ldflags "-X unistore/internal/cli.Version=<version>"
var Version = "0.1.1"

type App struct {
	Paths      config.Paths
	Audit      *audit.Log
	Cleanup    *cleanup.Service
	Software   *software.Service
	Registry   *registryclean.Service
	Official   *officialsite.Service
	Github     *githubreleases.Client
	Toolchains *toolchain.Service
	Deep       *deepclean.Service
}

func New() *App {
	paths := config.DefaultPaths()
	_ = paths.EnsureCreated()
	log := audit.New(paths.AuditFile)
	return &App{
		Paths:    paths,
		Audit:    log,
		Cleanup:  cleanup.NewService(cleanup.ServiceOptions{Paths: paths, Audit: log}),
		Software: software.New(paths, log),
		Registry: registryclean.NewService(registryclean.ServiceOptions{
			Paths:      paths,
			Audit:      log,
			IsElevated: func() bool { return cleanup.CurrentEnvironment().IsElevated },
		}),
		Official:   officialsite.New(paths, log),
		Github:     githubreleases.New(paths, log),
		Toolchains: toolchain.New(paths, log),
		Deep:       deepclean.New(paths, log),
	}
}

type envelope struct {
	OK      bool    `json:"ok"`
	Command string  `json:"command"`
	Data    any     `json:"data,omitempty"`
	Error   *errObj `json:"error,omitempty"`
}

type errObj struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (a *App) Run(args []string, stdout io.Writer) int {
	if len(args) == 0 {
		return a.fail(stdout, "help", cleanup.NewError("INVALID_ARGUMENT", "missing command; run 'unistore help'"))
	}
	command := strings.ReplaceAll(strings.ToLower(args[0]), "_", "-")
	switch command {
	case "help", "--help", "-h", "/?":
		return a.ok(stdout, "help", helpData())
	case "version":
		return a.ok(stdout, "version", map[string]any{"name": "unistore", "version": Version})
	case "mcp":
		return a.fail(stdout, "mcp", cleanup.NewError("INVALID_ARGUMENT", "mcp is started by main, not the CLI dispatcher"))
	case "gui":
		return a.fail(stdout, "gui", cleanup.NewError("INVALID_ARGUMENT", "gui is started by main, not the CLI dispatcher"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	switch command {
	case "inventory":
		return a.inventory(stdout, args[1:])
	case "app":
		return a.app(stdout, args[1:])
	case "search":
		return a.search(ctx, stdout, args[1:])
	case "upgrades":
		return a.upgrades(ctx, stdout, args[1:])
	case "install":
		return a.install(ctx, stdout, args[1:])
	case "upgrade":
		return a.upgrade(ctx, stdout, args[1:])
	case "uninstall":
		return a.uninstall(ctx, stdout, args[1:])
	case "official-list":
		return a.ok(stdout, "official-list", map[string]any{"manifests": a.Official.List()})
	case "official-check":
		return a.officialCheck(ctx, stdout, args[1:])
	case "official-upgrade", "official-install":
		return a.officialUpgrade(ctx, stdout, args[1:])
	case "github-search":
		return a.githubSearch(ctx, stdout, args[1:])
	case "github-show":
		return a.githubShow(ctx, stdout, args[1:])
	case "github-install":
		return a.githubInstall(ctx, stdout, args[1:])
	case "github-upgrade":
		return a.githubUpgrade(ctx, stdout, args[1:])
	case "github-list":
		return a.githubList(stdout)
	case "toolchain-list":
		return a.toolchainList(ctx, stdout)
	case "toolchain-upgrade":
		return a.toolchainUpgrade(ctx, stdout, args[1:])
	case "duplicates-scan":
		return a.duplicatesScan(ctx, stdout, args[1:])
	case "duplicates-clean":
		return a.duplicatesClean(ctx, stdout, args[1:])
	case "empty-scan":
		return a.emptyScan(ctx, stdout, args[1:])
	case "empty-clean":
		return a.emptyClean(ctx, stdout, args[1:])
	case "recycle-empty":
		return a.recycleEmpty(ctx, stdout, args[1:])
	case "cleanup-categories":
		return a.ok(stdout, command, a.Cleanup.Categories())
	case "cleanup-scan":
		return a.cleanupScan(stdout, args[1:])
	case "cleanup-execute":
		return a.cleanupExecute(stdout, args[1:])
	case "cleanup-run":
		return a.cleanupRun(stdout, args[1:])
	case "cleanup-rules":
		return a.cleanupRules(stdout, args[1:])
	case "disk-usage":
		return a.diskUsage(stdout, args[1:])
	case "registry-scan":
		return a.registryScan(stdout, args[1:])
	case "registry-execute":
		return a.registryExecute(stdout, args[1:])
	case "registry-backups":
		return a.registryBackups(stdout, args[1:])
	case "registry-restore":
		return a.registryRestore(stdout, args[1:])
	case "service":
		return a.serviceCommand(stdout, args[1:])
	case "audit":
		return a.audit(stdout, args[1:])
	}
	return a.fail(stdout, command, cleanup.NewError("INVALID_ARGUMENT", "unknown command '"+args[0]+"'; run 'unistore help'"))
}

func (a *App) inventory(w io.Writer, args []string) int {
	fs := newFlags("inventory")
	query := fs.String("query", "", "filter by name/publisher")
	limit := fs.Int("limit", 0, "limit results")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "inventory", err)
	}
	apps, err := a.Software.List()
	if err != nil {
		return a.fail(w, "inventory", err)
	}
	filtered := make([]inventory.App, 0, len(apps))
	q := strings.ToLower(strings.TrimSpace(*query))
	for _, app := range apps {
		if q != "" && !strings.Contains(strings.ToLower(app.Name+" "+app.Publisher), q) {
			continue
		}
		filtered = append(filtered, app)
		if *limit > 0 && len(filtered) >= *limit {
			break
		}
	}
	return a.ok(w, "inventory", map[string]any{"apps": filtered, "count": len(filtered)})
}

func (a *App) app(w io.Writer, args []string) int {
	fs := newFlags("app")
	id := fs.String("id", "", "application id")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "app", err)
	}
	if *id == "" {
		return a.fail(w, "app", cleanup.NewError("INVALID_ARGUMENT", "缺少 --id"))
	}
	app, err := a.Software.Details(*id)
	if err != nil {
		return a.fail(w, "app", cleanup.NewError("NOT_FOUND", err.Error()))
	}
	return a.ok(w, "app", app)
}

func (a *App) search(ctx context.Context, w io.Writer, args []string) int {
	fs := newFlags("search")
	query := fs.String("query", "", "search text")
	limit := fs.Int("limit", 20, "max results")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "search", err)
	}
	if strings.TrimSpace(*query) == "" {
		return a.fail(w, "search", cleanup.NewError("INVALID_ARGUMENT", "缺少 --query"))
	}
	rows, err := a.Software.Search(ctx, *query, *limit)
	if err != nil {
		return a.fail(w, "search", cleanup.NewError("PACKAGE_SEARCH_FAILED", err.Error()))
	}
	return a.ok(w, "search", map[string]any{"packages": rows, "count": len(rows)})
}

func (a *App) upgrades(ctx context.Context, w io.Writer, args []string) int {
	fs := newFlags("upgrades")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "upgrades", err)
	}
	rows, err := a.Software.Upgrades(ctx)
	if err != nil {
		return a.fail(w, "upgrades", cleanup.NewError("PACKAGE_LIST_FAILED", err.Error()))
	}
	return a.ok(w, "upgrades", map[string]any{"packages": rows, "count": len(rows)})
}

func (a *App) install(ctx context.Context, w io.Writer, args []string) int {
	fs := newFlags("install")
	id := fs.String("id", "", "winget package id")
	version := fs.String("version", "", "exact version")
	source := fs.String("source", "", "winget source")
	scope := fs.String("scope", "", "user|machine (winget scope)")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "install", err)
	}
	if *id == "" {
		return a.fail(w, "install", cleanup.NewError("INVALID_ARGUMENT", "缺少 --id"))
	}
	result, err := a.Software.Install(ctx, *id, *version, *source, *scope)
	if err != nil {
		return a.fail(w, "install", err)
	}
	return a.ok(w, "install", result)
}

func (a *App) upgrade(ctx context.Context, w io.Writer, args []string) int {
	fs := newFlags("upgrade")
	id := fs.String("id", "", "winget package id")
	version := fs.String("version", "", "target version")
	source := fs.String("source", "", "winget source")
	scope := fs.String("scope", "", "user|machine (winget scope)")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "upgrade", err)
	}
	if *id == "" {
		return a.fail(w, "upgrade", cleanup.NewError("INVALID_ARGUMENT", "缺少 --id"))
	}
	result, err := a.Software.Upgrade(ctx, *id, *version, *source, *scope)
	if err != nil {
		return a.fail(w, "upgrade", err)
	}
	return a.ok(w, "upgrade", result)
}

func (a *App) uninstall(ctx context.Context, w io.Writer, args []string) int {
	fs := newFlags("uninstall")
	var appIDs stringList
	fs.Var(&appIDs, "app-id", "registry application id (repeatable for batch uninstall)")
	wingetID := fs.String("winget-id", "", "winget package id")
	silent := fs.Bool("silent", true, "silent uninstall when supported")
	noResidual := fs.Bool("no-residual-cleanup", false, "do not auto-scan/clean leftovers after uninstall")
	dryRun := fs.Bool("dry-run", false, "scan and report residual cleanup without deleting anything")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "uninstall", err)
	}
	if len(appIDs) == 0 && strings.TrimSpace(*wingetID) == "" {
		return a.fail(w, "uninstall", cleanup.NewError("INVALID_ARGUMENT", "需要 --app-id（可重复）或 --winget-id"))
	}
	result, err := a.Software.UninstallBatch(ctx, software.UninstallBatchRequest{
		AppIDs: appIDs, WingetID: *wingetID, Silent: *silent,
		SkipResidualCleanup: *noResidual, DryRunResiduals: *dryRun,
	})
	if err != nil {
		return a.fail(w, "uninstall", err)
	}
	return a.ok(w, "uninstall", result)
}

func (a *App) officialCheck(ctx context.Context, w io.Writer, args []string) int {
	fs := newFlags("official-check")
	id := fs.String("id", "pixpin", "official manifest id")
	channel := fs.String("channel", "stable", "stable|beta")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "official-check", err)
	}
	rel, err := a.Official.Check(ctx, *id, *channel)
	if err != nil {
		return a.fail(w, "official-check", cleanup.NewError("OFFICIAL_CHECK_FAILED", err.Error()))
	}
	return a.ok(w, "official-check", rel)
}

func (a *App) officialUpgrade(ctx context.Context, w io.Writer, args []string) int {
	fs := newFlags("official-upgrade")
	id := fs.String("id", "pixpin", "official manifest id")
	channel := fs.String("channel", "stable", "stable|beta")
	scope := fs.String("scope", "", "user|machine (default from manifest)")
	dryRun := fs.Bool("dry-run", false, "resolve and show the plan without downloading or installing")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "official-upgrade", err)
	}
	result, err := a.Official.Install(ctx, *id, *channel, *scope, *dryRun)
	if err != nil {
		return a.fail(w, "official-upgrade", cleanup.NewError("OFFICIAL_INSTALL_FAILED", err.Error()))
	}
	return a.ok(w, "official-upgrade", result)
}

func (a *App) cleanupScan(w io.Writer, args []string) int {
	fs := newFlags("cleanup-scan")
	var categories stringList
	fs.Var(&categories, "category", "build|ai|system|custom|all (repeatable)")
	var roots stringList
	fs.Var(&roots, "root", "scan root (repeatable)")
	minAge := fs.Int("min-age-days", -1, "only items older than N days")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "cleanup-scan", err)
	}
	req := cleanup.ScanRequest{Categories: categories, Roots: roots}
	if isFlagSet(fs, "min-age-days") {
		req.MinAgeDays = minAge
	}
	result, err := a.Cleanup.Scan(req)
	if err != nil {
		return a.fail(w, "cleanup-scan", err)
	}
	return a.ok(w, "cleanup-scan", result)
}

func (a *App) cleanupExecute(w io.Writer, args []string) int {
	fs := newFlags("cleanup-execute")
	scanID := fs.String("scan", "", "scan id")
	var items stringList
	fs.Var(&items, "item", "item id (repeatable)")
	mode := fs.String("mode", "recycle", "recycle|permanent")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "cleanup-execute", err)
	}
	result, err := a.Cleanup.Execute(*scanID, items, *mode)
	if err != nil {
		return a.fail(w, "cleanup-execute", err)
	}
	return a.ok(w, "cleanup-execute", result)
}

func (a *App) cleanupRun(w io.Writer, args []string) int {
	fs := newFlags("cleanup-run")
	var categories stringList
	fs.Var(&categories, "category", "build|ai|system|custom|all (repeatable)")
	var roots stringList
	fs.Var(&roots, "root", "scan root (repeatable)")
	minAge := fs.Int("min-age-days", -1, "only items older than N days")
	mode := fs.String("mode", "recycle", "recycle|permanent")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "cleanup-run", err)
	}
	req := cleanup.ScanRequest{Categories: categories, Roots: roots}
	if isFlagSet(fs, "min-age-days") {
		req.MinAgeDays = minAge
	}
	result, err := a.Cleanup.Run(req, *mode)
	if err != nil {
		return a.fail(w, "cleanup-run", err)
	}
	return a.ok(w, "cleanup-run", result)
}

func (a *App) cleanupRules(w io.Writer, args []string) int {
	if len(args) == 0 {
		return a.fail(w, "cleanup-rules", cleanup.NewError("INVALID_ARGUMENT", "用法：cleanup-rules list|add|remove|enable|disable"))
	}
	sub := strings.ToLower(args[0])
	rest := args[1:]
	switch sub {
	case "list":
		rules, err := a.Cleanup.ListRules()
		if err != nil {
			return a.fail(w, "cleanup-rules list", err)
		}
		return a.ok(w, "cleanup-rules list", map[string]any{"rules": rules})
	case "add":
		fs := newFlags("cleanup-rules add")
		name := fs.String("name", "", "rule name")
		pattern := fs.String("pattern", "", "path or glob pattern")
		minAge := fs.Int("min-age-days", 0, "minimum age in days")
		defaultSelected := fs.Bool("default-selected", false, "select matched items by default")
		reason := fs.String("reason", "", "reason shown to the user")
		if err := parse(fs, rest); err != nil {
			return a.fail(w, "cleanup-rules add", err)
		}
		rule, err := a.Cleanup.AddRule(*name, *pattern, *minAge, *defaultSelected, *reason)
		if err != nil {
			return a.fail(w, "cleanup-rules add", err)
		}
		return a.ok(w, "cleanup-rules add", rule)
	case "remove":
		fs := newFlags("cleanup-rules remove")
		id := fs.String("id", "", "rule id")
		if err := parse(fs, rest); err != nil {
			return a.fail(w, "cleanup-rules remove", err)
		}
		if err := a.Cleanup.RemoveRule(*id); err != nil {
			return a.fail(w, "cleanup-rules remove", err)
		}
		return a.ok(w, "cleanup-rules remove", map[string]any{"removed": *id})
	case "enable", "disable":
		fs := newFlags("cleanup-rules " + sub)
		id := fs.String("id", "", "rule id")
		if err := parse(fs, rest); err != nil {
			return a.fail(w, "cleanup-rules "+sub, err)
		}
		rule, err := a.Cleanup.SetRuleEnabled(*id, sub == "enable")
		if err != nil {
			return a.fail(w, "cleanup-rules "+sub, err)
		}
		return a.ok(w, "cleanup-rules "+sub, rule)
	}
	return a.fail(w, "cleanup-rules", cleanup.NewError("INVALID_ARGUMENT", "未知子命令："+sub))
}

func (a *App) diskUsage(w io.Writer, args []string) int {
	fs := newFlags("disk-usage")
	root := fs.String("root", "", "directory to analyze")
	limit := fs.Int("limit", 20, "top entries")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "disk-usage", err)
	}
	if *root == "" {
		return a.fail(w, "disk-usage", cleanup.NewError("INVALID_ARGUMENT", "缺少 --root"))
	}
	result, err := a.Cleanup.AnalyzeDisk(*root, *limit)
	if err != nil {
		return a.fail(w, "disk-usage", err)
	}
	return a.ok(w, "disk-usage", result)
}

func (a *App) audit(w io.Writer, args []string) int {
	fs := newFlags("audit")
	limit := fs.Int("limit", 50, "number of recent events")
	if err := parse(fs, args); err != nil {
		return a.fail(w, "audit", err)
	}
	if *limit < 1 || *limit > 500 {
		return a.fail(w, "audit", cleanup.NewError("INVALID_ARGUMENT", "limit 必须在 1..500"))
	}
	return a.ok(w, "audit", map[string]any{"events": a.Audit.Tail(*limit)})
}

func (a *App) ok(w io.Writer, command string, data any) int {
	writeJSON(w, envelope{OK: true, Command: command, Data: data})
	return 0
}

func (a *App) fail(w io.Writer, command string, err error) int {
	code := "INTERNAL_ERROR"
	exit := 13
	var domain *cleanup.Error
	if errors.As(err, &domain) {
		code = domain.Code
		exit = domain.Exit
	} else if err != nil {
		code = "ERROR"
	}
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	writeJSON(w, envelope{OK: false, Command: command, Error: &errObj{Code: code, Message: msg}})
	return exit
}

func writeJSON(w io.Writer, value any) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(value)
}

func newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func parse(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return cleanup.NewError("INVALID_ARGUMENT", err.Error())
	}
	if fs.NArg() > 0 {
		return cleanup.NewError("INVALID_ARGUMENT", "多余的参数："+strings.Join(fs.Args(), " "))
	}
	return nil
}

func isFlagSet(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

type helpCommand struct {
	Command string `json:"command"`
	Usage   string `json:"usage"`
}

func helpData() any {
	return map[string]any{
		"name":    "unistore",
		"summary": "Windows 软件管理与磁盘清理；人类 GUI + AI CLI/MCP 共用同一套能力。",
		"commands": []helpCommand{
			{"inventory", "[--query text] [--limit n]"},
			{"app", "--id APP_ID"},
			{"search", "--query text [--limit n]"},
			{"upgrades", ""},
			{"install", "--id WINGET_ID [--version V] [--source S]"},
			{"upgrade", "--id WINGET_ID [--version V]"},
			{"uninstall", "--app-id APP_ID [--app-id ...] | --winget-id WINGET_ID [--silent] [--no-residual-cleanup] [--dry-run]"},
			{"cleanup-categories", ""},
			{"cleanup-scan", "[--category build|ai|system|custom|all]... [--root PATH]... [--min-age-days N]"},
			{"cleanup-execute", "--scan SCAN_ID --item ITEM_ID... [--mode recycle|permanent]"},
			{"cleanup-run", "[--category ...] [--root ...] [--min-age-days N] [--mode recycle|permanent]"},
			{"cleanup-rules", "list | add --name N --pattern P [--min-age-days N] [--default-selected] [--reason R] | remove --id ID | enable --id ID | disable --id ID"},
			{"disk-usage", "--root PATH [--limit n]"},
			{"registry-scan", "[--category startup|uninstall|all]"},
			{"registry-execute", "--scan ID --item ID... (backup before delete; HKCU only in normal mode)"},
			{"registry-backups", ""},
			{"registry-restore", "--id BACKUP_ID"},
			{"audit", "[--limit n]"},
			{"mcp", "启动 stdio MCP 服务器"},
		},
		"notes": []string{
			"默认入口不带参数启动原生 GUI。",
			"cleanup-scan 只扫描并保存扫描记录；cleanup-execute 才执行删除。",
			"删除默认进回收站（--mode recycle），permanent 为永久删除。",
			"需要管理员权限的清理项在普通权限下不可选。",
		},
		"mcpTools": mcpToolNames(),
	}
}

func mcpToolNames() []string {
	return []string{
		"software_inventory", "software_details", "software_search", "software_upgrades",
		"software_install", "software_upgrade", "software_uninstall",
		"cleanup_categories", "cleanup_scan", "cleanup_execute", "cleanup_run",
		"cleanup_rules_list", "cleanup_rules_add", "cleanup_rules_remove", "cleanup_rules_set_enabled",
		"disk_usage", "audit_tail",
		"registry_scan", "registry_execute", "registry_backups", "registry_restore",
	}
}

var _ = fmt.Sprintf
var _ = packages.Package{}
