package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"unistore/internal/cleanup"
	"unistore/internal/cli"
	"unistore/internal/githubreleases"
	"unistore/internal/inventory"
	"unistore/internal/privileged"
	"unistore/internal/registryclean"
	"unistore/internal/software"
)

const protocolVersion = "2025-06-18"

type Server struct {
	app *cli.App
	in  io.Reader
	out io.Writer
}

func New(app *cli.App, in io.Reader, out io.Writer) *Server {
	return &Server{app: app, in: in, out: out}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func (s *Server) Serve(ctx context.Context) error {
	scanner := bufio.NewScanner(s.in)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	enc := json.NewEncoder(s.out)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "Parse error"}})
			continue
		}
		if len(req.ID) == 0 {
			continue // notification
		}
		resp := s.handle(ctx, req)
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func (s *Server) handle(ctx context.Context, req rpcRequest) rpcResponse {
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "unistore", "version": "0.1.0"},
			"instructions":    "UniStore: Windows software manager and disk cleaner. Tools can inventory and modify this machine: install/upgrade/uninstall via winget or registry uninstallers, and scan/execute cleanup of build caches, AI output directories, system caches and custom rules. Cleanup uses cleanup_scan then cleanup_execute (or cleanup_run for default-safe items); deletions go to the Recycle Bin unless mode=permanent. Items requiring administrator rights are reported as unselectable until the elevated service is available. All functions are audited.",
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": tools()}
	case "tools/call":
		result, err := s.callTool(ctx, req.Params)
		if err != nil {
			var domain *cleanup.Error
			code := "TOOL_ERROR"
			message := err.Error()
			if errors.As(err, &domain) {
				code = domain.Code
				message = domain.Message
			}
			payload := map[string]any{"error": map[string]any{"code": code, "message": message}}
			text, _ := json.Marshal(payload)
			resp.Result = map[string]any{
				"content":           []map[string]any{{"type": "text", "text": string(text)}},
				"structuredContent": payload,
				"isError":           true,
			}
			return resp
		}
		raw, _ := json.MarshalIndent(result, "", "  ")
		resp.Result = map[string]any{
			"content":           []map[string]any{{"type": "text", "text": string(raw)}},
			"structuredContent": result,
			"isError":           false,
		}
	default:
		resp.Error = &rpcError{Code: -32601, Message: "Method not found: " + req.Method}
	}
	return resp
}

func (s *Server) callTool(ctx context.Context, rawParams json.RawMessage) (any, error) {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return nil, cleanup.NewError("INVALID_ARGUMENT", "tools/call requires name and arguments")
	}
	if params.Name == "" {
		return nil, cleanup.NewError("INVALID_ARGUMENT", "tools/call requires params.name")
	}
	args := params.Arguments
	if len(args) == 0 || string(args) == "null" {
		args = []byte("{}")
	}
	opCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()

	switch params.Name {
	case "software_inventory":
		var a struct {
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		apps, err := s.app.Software.List()
		if err != nil {
			return nil, err
		}
		filtered := make([]inventory.App, 0, len(apps))
		q := strings.ToLower(strings.TrimSpace(a.Query))
		for _, app := range apps {
			if q != "" && !strings.Contains(strings.ToLower(app.Name+" "+app.Publisher), q) {
				continue
			}
			filtered = append(filtered, app)
			if a.Limit > 0 && len(filtered) >= a.Limit {
				break
			}
		}
		return map[string]any{"apps": filtered, "count": len(filtered)}, nil

	case "software_details":
		var a struct {
			AppID string `json:"app_id"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		app, err := s.app.Software.Details(a.AppID)
		if err != nil {
			return nil, cleanup.NewError("NOT_FOUND", err.Error())
		}
		return app, nil

	case "software_search":
		var a struct {
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.Query) == "" {
			return nil, cleanup.NewError("INVALID_ARGUMENT", "query is required")
		}
		if a.Limit <= 0 {
			a.Limit = 20
		}
		rows, err := s.app.Software.Search(opCtx, a.Query, a.Limit)
		if err != nil {
			return nil, cleanup.NewError("PACKAGE_SEARCH_FAILED", err.Error())
		}
		return map[string]any{"packages": rows, "count": len(rows)}, nil

	case "software_upgrades":
		rows, err := s.app.Software.Upgrades(opCtx)
		if err != nil {
			return nil, cleanup.NewError("PACKAGE_LIST_FAILED", err.Error())
		}
		return map[string]any{"packages": rows, "count": len(rows)}, nil

	case "software_install":
		var a struct {
			ID      string `json:"id"`
			Version string `json:"version"`
			Source  string `json:"source"`
			Scope   string `json:"scope"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.ID) == "" {
			return nil, cleanup.NewError("INVALID_ARGUMENT", "id is required")
		}
		return s.app.Software.Install(opCtx, a.ID, a.Version, a.Source, a.Scope)

	case "software_upgrade":
		var a struct {
			ID      string `json:"id"`
			Version string `json:"version"`
			Source  string `json:"source"`
			Scope   string `json:"scope"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.ID) == "" {
			return nil, cleanup.NewError("INVALID_ARGUMENT", "id is required")
		}
		return s.app.Software.Upgrade(opCtx, a.ID, a.Version, a.Source, a.Scope)

	case "software_uninstall":
		var a struct {
			AppID               string   `json:"app_id"`
			AppIDs              []string `json:"app_ids"`
			WingetID            string   `json:"winget_id"`
			Silent              *bool    `json:"silent"`
			AutoResidualCleanup *bool    `json:"auto_residual_cleanup"`
			DryRun              bool     `json:"dry_run"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		silent := true
		if a.Silent != nil {
			silent = *a.Silent
		}
		appIDs := append([]string{}, a.AppIDs...)
		if strings.TrimSpace(a.AppID) != "" {
			appIDs = append(appIDs, a.AppID)
		}
		if len(appIDs) == 0 && strings.TrimSpace(a.WingetID) == "" {
			return nil, cleanup.NewError("INVALID_ARGUMENT", "app_id, app_ids or winget_id is required")
		}
		skipResidual := a.AutoResidualCleanup != nil && !*a.AutoResidualCleanup
		return s.app.Software.UninstallBatch(opCtx, software.UninstallBatchRequest{
			AppIDs: appIDs, WingetID: a.WingetID, Silent: silent,
			SkipResidualCleanup: skipResidual, DryRunResiduals: a.DryRun,
		})

	case "github_search":
		var a struct {
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.Query) == "" {
			return nil, cleanup.NewError("INVALID_ARGUMENT", "query is required")
		}
		if a.Limit <= 0 {
			a.Limit = 10
		}
		repos, err := s.app.Github.Search(opCtx, a.Query, a.Limit)
		if err != nil {
			return nil, cleanup.NewError("GITHUB_SEARCH_FAILED", err.Error())
		}
		return map[string]any{"repositories": repos, "count": len(repos)}, nil

	case "github_show":
		var a struct {
			Repo    string `json:"repo"`
			Version string `json:"version"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.Repo) == "" {
			return nil, cleanup.NewError("INVALID_ARGUMENT", "repo is required (owner/name)")
		}
		res, err := s.app.Github.Show(opCtx, a.Repo, a.Version)
		if err != nil {
			return nil, cleanup.NewError("GITHUB_SHOW_FAILED", err.Error())
		}
		return res, nil

	case "github_install":
		var a struct {
			Repo      string `json:"repo"`
			Version   string `json:"version"`
			Scope     string `json:"scope"`
			Dir       string `json:"dir"`
			AssetKind string `json:"asset_kind"`
			AssetName string `json:"asset_name"`
			DryRun    bool   `json:"dry_run"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.Repo) == "" {
			return nil, cleanup.NewError("INVALID_ARGUMENT", "repo is required (owner/name)")
		}
		res, err := s.app.Github.Install(opCtx, githubreleases.InstallRequest{Repo: a.Repo, Version: a.Version, Scope: a.Scope, Dir: a.Dir, AssetKind: a.AssetKind, AssetName: a.AssetName, DryRun: a.DryRun})
		if err != nil {
			return nil, cleanup.NewError("GITHUB_INSTALL_FAILED", err.Error())
		}
		return res, nil

	case "github_upgrade":
		var a struct {
			Repo string `json:"repo"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.Repo) == "" {
			return nil, cleanup.NewError("INVALID_ARGUMENT", "repo is required (owner/name)")
		}
		res, err := s.app.Github.Upgrade(opCtx, a.Repo)
		if err != nil {
			return nil, cleanup.NewError("GITHUB_UPGRADE_FAILED", err.Error())
		}
		return res, nil

	case "github_list":
		installed := s.app.Github.List()
		return map[string]any{"installed": installed, "count": len(installed)}, nil

	case "toolchain_list":
		rows := s.app.Toolchains.List(opCtx)
		return map[string]any{"toolchains": rows, "count": len(rows)}, nil

	case "toolchain_upgrade":
		var a struct {
			ID string `json:"id"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.ID) == "" {
			return nil, cleanup.NewError("INVALID_ARGUMENT", "id is required")
		}
		res, err := s.app.Toolchains.Upgrade(opCtx, a.ID)
		if err != nil {
			return nil, cleanup.NewError("TOOLCHAIN_UPGRADE_FAILED", err.Error())
		}
		return res, nil

	case "official_list":
		return map[string]any{"manifests": s.app.Official.List()}, nil

	case "official_check":
		var a struct {
			ID      string `json:"id"`
			Channel string `json:"channel"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.ID) == "" {
			a.ID = "pixpin"
		}
		if strings.TrimSpace(a.Channel) == "" {
			a.Channel = "stable"
		}
		rel, err := s.app.Official.Check(opCtx, a.ID, a.Channel)
		if err != nil {
			return nil, cleanup.NewError("OFFICIAL_CHECK_FAILED", err.Error())
		}
		return rel, nil

	case "official_upgrade":
		var a struct {
			ID      string `json:"id"`
			Channel string `json:"channel"`
			Scope   string `json:"scope"`
			DryRun  bool   `json:"dry_run"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.ID) == "" {
			a.ID = "pixpin"
		}
		if strings.TrimSpace(a.Channel) == "" {
			a.Channel = "stable"
		}
		res, err := s.app.Official.Install(opCtx, a.ID, a.Channel, a.Scope, a.DryRun)
		if err != nil {
			return nil, cleanup.NewError("OFFICIAL_INSTALL_FAILED", err.Error())
		}
		return res, nil

	case "duplicates_scan":
		var a struct {
			Root     string `json:"root"`
			MinSize  int64  `json:"min_size"`
			MaxFiles int    `json:"max_files"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.Root) == "" {
			return nil, cleanup.NewError("INVALID_ARGUMENT", "root is required")
		}
		res, err := s.app.Deep.ScanDuplicates(a.Root, a.MinSize, a.MaxFiles)
		if err != nil {
			return nil, cleanup.NewError("DUPLICATES_SCAN_FAILED", err.Error())
		}
		return res, nil

	case "duplicates_clean":
		var a struct {
			ScanID   string   `json:"scan_id"`
			GroupIDs []string `json:"group_ids"`
			Mode     string   `json:"mode"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.ScanID) == "" {
			return nil, cleanup.NewError("INVALID_ARGUMENT", "scan_id is required")
		}
		res, err := s.app.Deep.CleanDuplicates(a.ScanID, a.GroupIDs, a.Mode)
		if err != nil {
			return nil, cleanup.NewError("DUPLICATES_CLEAN_FAILED", err.Error())
		}
		return res, nil

	case "empty_scan":
		var a struct {
			Root string `json:"root"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.Root) == "" {
			return nil, cleanup.NewError("INVALID_ARGUMENT", "root is required")
		}
		res, err := s.app.Deep.ScanEmpty(a.Root)
		if err != nil {
			return nil, cleanup.NewError("EMPTY_SCAN_FAILED", err.Error())
		}
		return res, nil

	case "empty_clean":
		var a struct {
			ScanID  string   `json:"scan_id"`
			ItemIDs []string `json:"item_ids"`
			Mode    string   `json:"mode"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.ScanID) == "" {
			return nil, cleanup.NewError("INVALID_ARGUMENT", "scan_id is required")
		}
		res, err := s.app.Deep.CleanEmpty(a.ScanID, a.ItemIDs, a.Mode)
		if err != nil {
			return nil, cleanup.NewError("EMPTY_CLEAN_FAILED", err.Error())
		}
		return res, nil

	case "recycle_empty":
		var a struct {
			DryRun bool `json:"dry_run"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		res, err := s.app.Deep.EmptyRecycleBin(a.DryRun)
		if err != nil {
			return nil, cleanup.NewError("RECYCLE_EMPTY_FAILED", err.Error())
		}
		return res, nil

	case "cleanup_categories":
		return s.app.Cleanup.Categories(), nil

	case "cleanup_scan":
		var a struct {
			Categories stringListArg `json:"categories"`
			Roots      []string      `json:"roots"`
			MinAgeDays *int          `json:"min_age_days"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		return s.app.Cleanup.Scan(cleanup.ScanRequest{Categories: a.Categories, Roots: a.Roots, MinAgeDays: a.MinAgeDays})

	case "cleanup_execute":
		var a struct {
			ScanID  string   `json:"scan_id"`
			ItemIDs []string `json:"item_ids"`
			Mode    string   `json:"mode"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		return s.app.Cleanup.Execute(a.ScanID, a.ItemIDs, a.Mode)

	case "cleanup_run":
		var a struct {
			Categories stringListArg `json:"categories"`
			Roots      []string      `json:"roots"`
			MinAgeDays *int          `json:"min_age_days"`
			Mode       string        `json:"mode"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		return s.app.Cleanup.Run(cleanup.ScanRequest{Categories: a.Categories, Roots: a.Roots, MinAgeDays: a.MinAgeDays}, a.Mode)

	case "cleanup_rules_list":
		rules, err := s.app.Cleanup.ListRules()
		if err != nil {
			return nil, err
		}
		return map[string]any{"rules": rules}, nil

	case "cleanup_rules_add":
		var a struct {
			Name            string `json:"name"`
			Pattern         string `json:"pattern"`
			MinAgeDays      int    `json:"min_age_days"`
			DefaultSelected bool   `json:"default_selected"`
			Reason          string `json:"reason"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		return s.app.Cleanup.AddRule(a.Name, a.Pattern, a.MinAgeDays, a.DefaultSelected, a.Reason)

	case "cleanup_rules_remove":
		var a struct {
			RuleID string `json:"rule_id"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if err := s.app.Cleanup.RemoveRule(a.RuleID); err != nil {
			return nil, err
		}
		return map[string]any{"removed": a.RuleID}, nil

	case "cleanup_rules_set_enabled":
		var a struct {
			RuleID  string `json:"rule_id"`
			Enabled bool   `json:"enabled"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		return s.app.Cleanup.SetRuleEnabled(a.RuleID, a.Enabled)

	case "disk_usage":
		var a struct {
			Root  string `json:"root"`
			Limit int    `json:"limit"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.Root) == "" {
			return nil, cleanup.NewError("INVALID_ARGUMENT", "root is required")
		}
		return s.app.Cleanup.AnalyzeDisk(a.Root, a.Limit)

	case "registry_scan":
		var a struct {
			Categories stringListArg `json:"categories"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		return s.app.Registry.Scan(registryclean.ScanRequest{Categories: a.Categories})

	case "registry_execute":
		var a struct {
			ScanID  string   `json:"scan_id"`
			ItemIDs []string `json:"item_ids"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		return s.app.Registry.Execute(a.ScanID, a.ItemIDs)

	case "registry_backups":
		backups, err := s.app.Registry.ListBackups()
		if err != nil {
			return nil, err
		}
		return map[string]any{"backups": backups}, nil

	case "registry_restore":
		var a struct {
			BackupID string `json:"backup_id"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		return s.app.Registry.Restore(a.BackupID)

	case "service_status":
		return privileged.NewClient().Status(opCtx), nil

	case "service_call":
		var a struct {
			Action  string          `json:"action"`
			Payload json.RawMessage `json:"payload"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if strings.TrimSpace(a.Action) == "" {
			return nil, cleanup.NewError("INVALID_ARGUMENT", "action is required")
		}
		var result json.RawMessage
		if err := privileged.NewClient().Call(opCtx, a.Action, a.Payload, &result); err != nil {
			return nil, cleanup.NewError("SERVICE_ERROR", err.Error())
		}
		return result, nil

	case "audit_tail":
		var a struct {
			Limit int `json:"limit"`
		}
		if err := decodeArgs(args, &a); err != nil {
			return nil, err
		}
		if a.Limit <= 0 {
			a.Limit = 50
		}
		if a.Limit > 500 {
			return nil, cleanup.NewError("INVALID_ARGUMENT", "limit must be 1..500")
		}
		return map[string]any{"events": s.app.Audit.Tail(a.Limit)}, nil
	}
	return nil, cleanup.NewError("UNKNOWN_TOOL", "unknown tool: "+params.Name)
}

func decodeArgs(raw json.RawMessage, target any) error {
	if err := json.Unmarshal(raw, target); err != nil {
		return cleanup.NewError("INVALID_ARGUMENT", "invalid tool arguments: "+err.Error())
	}
	return nil
}

type stringListArg []string

func (s *stringListArg) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if strings.HasPrefix(trimmed, `"`) {
		var one string
		if err := json.Unmarshal(data, &one); err != nil {
			return err
		}
		*s = []string{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(data, &many); err != nil {
		return err
	}
	*s = many
	return nil
}

func tools() []map[string]any {
	return []map[string]any{
		tool("software_inventory", "List installed applications from Windows Uninstall registry keys (64/32-bit, machine/user). Read-only.", props{
			"query": str("Filter by name/publisher"),
			"limit": intProp("Maximum results"),
		}, nil, readOnly()),
		tool("software_details", "Full registry metadata for one installed application id.", props{
			"app_id": str("Application id from software_inventory"),
		}, []string{"app_id"}, readOnly()),
		tool("software_search", "Search packages via winget. Read-only.", props{
			"query": str("Search text"),
			"limit": intProp("Maximum results (default 20)"),
		}, []string{"query"}, readOnlyOpenWorld()),
		tool("software_upgrades", "List winget packages with an available upgrade. Read-only.", props{}, nil, readOnlyOpenWorld()),
		tool("software_install", "Install a winget package (exact id). Verifies with winget list afterwards and audits the action.", props{
			"id":      str("Exact winget package id"),
			"version": str("Exact version (optional)"),
			"source":  str("Winget source (optional)"),
		}, []string{"id"}, destructiveOpenWorld()),
		tool("software_upgrade", "Upgrade a winget package (exact id), verifies the version afterwards and audits the action.", props{
			"id":      str("Exact winget package id"),
			"version": str("Target version (optional)"),
		}, []string{"id"}, destructiveOpenWorld()),
		tool("software_uninstall", "Uninstall one or more applications, then automatically scan and clean that application's high-confidence leftover files and registry entries in the same call. Uses winget when available, then the registry uninstall command. Each uninstall is verified; residual files go to the Recycle Bin and registry entries are backed up before deletion. Review/blocked leftovers are reported but not deleted.", props{
			"app_id":                str("Registry application id (single)"),
			"app_ids":               stringArrayProp("Registry application ids for batch uninstall"),
			"winget_id":             str("Winget package id"),
			"silent":                boolProp("Request silent uninstall (default true)"),
			"auto_residual_cleanup": boolProp("Automatically clean default-safe leftovers (default true)"),
			"dry_run":               boolProp("Scan and report residual cleanup without deleting anything"),
		}, nil, destructiveOpenWorld()),
		tool("github_search", "Search GitHub repositories sorted by stars (read-only network access).", props{
			"query": str("Search text"),
			"limit": intProp("Maximum results (default 10, max 50)"),
		}, []string{"query"}, readOnlyOpenWorld()),
		tool("github_show", "Show the latest or a specific GitHub release, its assets and the selected Windows x64 portable zip asset. Read-only network access.", props{
			"repo":    str("GitHub repository owner/name"),
			"version": str("Release tag (optional, default latest)"),
		}, []string{"repo"}, readOnlyOpenWorld()),
		tool("github_install", "Install a Windows x64 release asset from GitHub: portable zip is extracted to %LOCALAPPDATA%\\Programs\\<repo> (or dir); .exe installers run silently (Inno/NSIS/Squirrel heuristics); .msi runs via msiexec /qn. Auto prefers zip, then exe, then msi; use asset_kind or asset_name to override. Verifies SHA-256 when GitHub provides a digest, records state, and audits.", props{
			"repo":       str("GitHub repository owner/name"),
			"version":    str("Release tag (optional, default latest)"),
			"scope":      str("user (default) or machine"),
			"dir":        str("Custom install directory for zip assets (optional)"),
			"asset_kind": str("Asset kind: auto (default), zip, exe, msi"),
			"asset_name": str("Exact asset filename override (optional)"),
			"dry_run":    boolProp("Resolve release/asset and show the plan without installing"),
		}, []string{"repo"}, destructiveOpenWorld()),
		tool("github_upgrade", "Upgrade a GitHub-source application recorded by github_install to the latest release, replacing the install dir and verifying extracted files.", props{
			"repo": str("GitHub repository owner/name"),
		}, []string{"repo"}, destructiveOpenWorld()),
		tool("github_list", "List applications installed through the GitHub Releases source. Read-only.", props{}, nil, readOnly()),
		tool("toolchain_list", "Detect installed language toolchains and CLI tools (Rust/rustup, Go, Python, pip, uv, Node/npm, Bun, OpenCode, Claude Code), check latest versions from official channels and report whether an upgrade is available. Read-only network access.", props{}, nil, readOnlyOpenWorld()),
		tool("toolchain_upgrade", "Run a tool's official updater (rustup update stable; python -m pip install --upgrade pip; npm install -g npm@latest; bun upgrade; opencode upgrade; claude update; winget for Go/Python/Node runtimes), then re-detect and verify the installed version.", props{
			"id": str("Tool id: rust, go, python, pip, uv, node, npm, bun, opencode, claude"),
		}, []string{"id"}, destructiveOpenWorld()),
		tool("official_list", "List official-site software source manifests (built-in PixPin + custom sources/official-sites.json). Read-only.", props{}, nil, readOnly()),
		tool("official_check", "Check the latest version from an official-site manifest (for example PixPin stable/beta) and compare it with the installed version. Read-only network access.", props{
			"id":      str("Manifest id (default pixpin)"),
			"channel": str("Channel: stable (default) or beta"),
		}, nil, readOnlyOpenWorld()),
		tool("official_upgrade", "Download and silently run the official installer from a manifest, then verify the installed version. Scope user (default from manifest) or machine (requires elevation). Current built-in manifest: PixPin stable/beta.", props{
			"id":      str("Manifest id (default pixpin)"),
			"channel": str("Channel: stable (default) or beta"),
			"scope":   str("user or machine (default from manifest)"),
			"dry_run": boolProp("Resolve and plan without downloading or installing"),
		}, nil, destructiveOpenWorld()),
		tool("duplicates_scan", "Find duplicate files under a directory by size and SHA-256 and save the scan. Read-only.", props{
			"root":      str("Directory to scan"),
			"min_size":  intProp("Minimum file size in bytes (default 1024)"),
			"max_files": intProp("Maximum files to consider (default 200000)"),
		}, []string{"root"}, readOnly()),
		tool("duplicates_clean", "Delete duplicates in selected groups, keeping the first file of each group. Mode recycle (default) or permanent. Requires a scan_id from duplicates_scan.", props{
			"scan_id":   str("Duplicate scan id"),
			"group_ids": stringArrayProp("Group ids to clean (empty = all groups)"),
			"mode":      str("recycle (default) or permanent"),
		}, []string{"scan_id"}, destructive()),
		tool("empty_scan", "Find empty directories and zero-byte files under a directory and save the scan. Read-only.", props{
			"root": str("Directory to scan"),
		}, []string{"root"}, readOnly()),
		tool("empty_clean", "Delete selected empty directories and zero-byte files. Mode recycle (default) or permanent. Requires a scan_id from empty_scan.", props{
			"scan_id":  str("Empty scan id"),
			"item_ids": stringArrayProp("Item ids to clean (empty = all items)"),
			"mode":     str("recycle (default) or permanent"),
		}, []string{"scan_id"}, destructive()),
		tool("recycle_empty", "Empty the Windows Recycle Bin on all drives. Use dry_run=true to only show the plan. Destructive and not recoverable.", props{
			"dry_run": boolProp("Only report the planned action"),
		}, nil, destructive()),
		tool("cleanup_categories", "List cleanup categories and their default selection policy. Read-only.", props{}, nil, readOnly()),
		tool("cleanup_scan", "Scan for cleanup candidates (build caches, AI output directories, system caches, custom rules) and save the scan. Does not delete anything. Read-only.", props{
			"categories":   stringArrayProp("Categories: build, ai, system, custom, all"),
			"roots":        stringArrayProp("Directories to scan (default: configured roots, else the user profile)"),
			"min_age_days": intProp("Only include items older than N days (default from config)"),
		}, nil, readOnly()),
		tool("cleanup_execute", "Delete selected items from a saved scan. Paths are revalidated (exists, not a reparse point, not protected, elevation) before deletion. Mode recycle (default) or permanent.", props{
			"scan_id":  str("Scan id from cleanup_scan"),
			"item_ids": stringArrayProp("Item ids to delete"),
			"mode":     str("recycle (default) or permanent"),
		}, []string{"scan_id", "item_ids"}, destructive()),
		tool("cleanup_run", "Scan and execute the default-selected safe items in one call. AI output/custom items are not default-selected and are not touched.", props{
			"categories":   stringArrayProp("Categories: build, ai, system, custom, all"),
			"roots":        stringArrayProp("Directories to scan"),
			"min_age_days": intProp("Only include items older than N days"),
			"mode":         str("recycle (default) or permanent"),
		}, nil, destructive()),
		tool("cleanup_rules_list", "List custom cleanup rules. Read-only.", props{}, nil, readOnly()),
		tool("cleanup_rules_add", "Add a custom cleanup rule (absolute path or glob with * ? **, %ENV% supported).", props{
			"name":             str("Rule name"),
			"pattern":          str("Path or glob pattern"),
			"min_age_days":     intProp("Only match items older than N days"),
			"default_selected": boolProp("Select matched items by default"),
			"reason":           str("Reason shown to the user"),
		}, []string{"name", "pattern"}, destructive()),
		tool("cleanup_rules_remove", "Remove a custom cleanup rule.", props{
			"rule_id": str("Rule id"),
		}, []string{"rule_id"}, destructive()),
		tool("cleanup_rules_set_enabled", "Enable or disable a custom cleanup rule.", props{
			"rule_id": str("Rule id"),
			"enabled": boolProp("Enabled state"),
		}, []string{"rule_id", "enabled"}, destructive()),
		tool("disk_usage", "Read-only disk usage analysis: largest immediate children and largest files under a directory.", props{
			"root":  str("Directory to analyze"),
			"limit": intProp("Top N entries (default 20, max 200)"),
		}, []string{"root"}, readOnly()),
		tool("audit_tail", "Return recent audit events. Read-only.", props{
			"limit": intProp("Number of events (1..500, default 50)"),
		}, nil, readOnly()),
		tool("service_status", "Check whether the one-time-installed UniStorePrivileged service is running. Read-only.", props{}, nil, readOnly()),
		tool("service_call", "Call the privileged service installed once with scripts/install-service.ps1. Actions: registry_scan, registry_execute, registry_backups, registry_restore, cleanup_scan (machine system locations only), cleanup_execute, ping.", props{
			"action":  str("Privileged action name"),
			"payload": map[string]any{"type": "object", "description": "Action payload (see registry_scan/execute/cleanup payload shapes)"},
		}, []string{"action"}, destructive()),
		tool("registry_scan", "Scan the Windows registry for dead startup values (Run/RunOnce pointing to missing programs) and orphaned uninstall entries. Saves the scan; deletes nothing. Read-only.", props{
			"categories": stringArrayProp("startup, uninstall, or all"),
		}, nil, readOnly()),
		tool("registry_execute", "Delete selected registry scan candidates. Each item is backed up first; HKLM items require elevation and are skipped in normal mode. Startup values and orphaned uninstall keys (HKCU) are supported.", props{
			"scan_id":  str("Registry scan id"),
			"item_ids": stringArrayProp("Candidate ids to delete"),
		}, []string{"scan_id", "item_ids"}, destructive()),
		tool("registry_backups", "List registry backups created by registry_execute. Read-only.", props{}, nil, readOnly()),
		tool("registry_restore", "Restore a registry backup when the original value/key is still absent; refuses to overwrite existing data.", props{
			"backup_id": str("Backup id from registry_backups"),
		}, []string{"backup_id"}, destructive()),
	}
}

type props map[string]any

func str(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func intProp(description string) map[string]any {
	return map[string]any{"type": "integer", "description": description}
}

func boolProp(description string) map[string]any {
	return map[string]any{"type": "boolean", "description": description}
}

func stringArrayProp(description string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": description}
}

func tool(name, description string, properties props, required []string, annotations map[string]any) map[string]any {
	schema := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return map[string]any{
		"name":        name,
		"description": description,
		"inputSchema": schema,
		"annotations": annotations,
	}
}

func readOnly() map[string]any {
	return map[string]any{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false}
}

func readOnlyOpenWorld() map[string]any {
	return map[string]any{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": true}
}

func destructive() map[string]any {
	return map[string]any{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false, "openWorldHint": false}
}

func destructiveOpenWorld() map[string]any {
	return map[string]any{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false, "openWorldHint": true}
}

var _ = fmt.Sprintf
