package cli

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"

	"unistore/internal/cleanup"
	"unistore/internal/privileged"
	"unistore/internal/registryclean"
)

func (a *App) serviceCommand(w io.Writer, args []string) int {
	if len(args) == 0 {
		return a.ok(w, "service", map[string]any{
			"commands": []string{"status", "call", "registry-scan", "registry-execute", "registry-backups", "registry-restore", "residual-delete", "residual-restore", "residual-backups", "cleanup-scan", "cleanup-execute"},
			"note":     "一次性管理员服务；安装：scripts\\install-service.ps1（管理员，仅一次）",
		})
	}
	client := privileged.NewClient()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	sub := strings.ToLower(args[0])
	switch sub {
	case "status":
		return a.ok(w, "service status", client.Status(ctx))
	case "call":
		fs := newFlags("service call")
		action := fs.String("action", "", "privileged action")
		payload := fs.String("payload", "", "JSON payload")
		if err := parse(fs, args[1:]); err != nil {
			return a.fail(w, "service call", err)
		}
		var p any
		if strings.TrimSpace(*payload) != "" {
			if err := json.Unmarshal([]byte(*payload), &p); err != nil {
				return a.fail(w, "service call", cleanup.NewError("INVALID_ARGUMENT", "payload 不是有效 JSON: "+err.Error()))
			}
		}
		var result json.RawMessage
		if err := client.Call(ctx, *action, p, &result); err != nil {
			return a.fail(w, "service call", cleanup.NewError("SERVICE_ERROR", err.Error()))
		}
		return a.ok(w, "service call", result)
	case "registry-scan":
		fs := newFlags("service registry-scan")
		var categories stringList
		fs.Var(&categories, "category", "startup|uninstall|all (repeatable)")
		if err := parse(fs, args[1:]); err != nil {
			return a.fail(w, "service registry-scan", err)
		}
		var result registryclean.ScanResult
		if err := client.Call(ctx, "registry_scan", privileged.RegistryScanRequest{Categories: categories}, &result); err != nil {
			return a.fail(w, "service registry-scan", cleanup.NewError("SERVICE_ERROR", err.Error()))
		}
		return a.ok(w, "service registry-scan", result)
	case "registry-execute":
		fs := newFlags("service registry-execute")
		scanID := fs.String("scan", "", "registry scan id")
		var items stringList
		fs.Var(&items, "item", "candidate id (repeatable)")
		if err := parse(fs, args[1:]); err != nil {
			return a.fail(w, "service registry-execute", err)
		}
		var result registryclean.ExecutionResult
		if err := client.Call(ctx, "registry_execute", privileged.RegistryExecuteRequest{ScanID: *scanID, ItemIDs: items}, &result); err != nil {
			return a.fail(w, "service registry-execute", cleanup.NewError("SERVICE_ERROR", err.Error()))
		}
		return a.ok(w, "service registry-execute", result)
	case "registry-backups":
		if err := parse(newFlags("service registry-backups"), args[1:]); err != nil {
			return a.fail(w, "service registry-backups", err)
		}
		var result []registryclean.BackupInfo
		if err := client.Call(ctx, "registry_backups", nil, &result); err != nil {
			return a.fail(w, "service registry-backups", cleanup.NewError("SERVICE_ERROR", err.Error()))
		}
		return a.ok(w, "service registry-backups", map[string]any{"backups": result})
	case "registry-restore":
		fs := newFlags("service registry-restore")
		id := fs.String("id", "", "backup id")
		if err := parse(fs, args[1:]); err != nil {
			return a.fail(w, "service registry-restore", err)
		}
		var result registryclean.ItemResult
		if err := client.Call(ctx, "registry_restore", privileged.RegistryRestoreRequest{BackupID: *id}, &result); err != nil {
			return a.fail(w, "service registry-restore", cleanup.NewError("SERVICE_ERROR", err.Error()))
		}
		return a.ok(w, "service registry-restore", result)
	case "residual-delete":
		fs := newFlags("service residual-delete")
		hive := fs.String("hive", "HKCU", "HKCU|HKLM")
		kind := fs.String("kind", "key", "key|value")
		keyPath := fs.String("key", "", "registry key path")
		valueName := fs.String("value", "", "registry value name for --kind value (empty = default value)")
		if err := parse(fs, args[1:]); err != nil {
			return a.fail(w, "service residual-delete", err)
		}
		if strings.TrimSpace(*keyPath) == "" {
			return a.fail(w, "service residual-delete", cleanup.NewError("INVALID_ARGUMENT", "缺少 --key"))
		}
		var result privileged.ResidualRegistryDeleteResult
		if err := client.Call(ctx, "residual_registry_delete", privileged.ResidualRegistryDeleteRequest{Hive: *hive, KeyPath: *keyPath, Kind: *kind, ValueName: *valueName}, &result); err != nil {
			return a.fail(w, "service residual-delete", cleanup.NewError("SERVICE_ERROR", err.Error()))
		}
		return a.ok(w, "service residual-delete", result)
	case "residual-restore":
		fs := newFlags("service residual-restore")
		id := fs.String("id", "", "backup id")
		if err := parse(fs, args[1:]); err != nil {
			return a.fail(w, "service residual-restore", err)
		}
		if strings.TrimSpace(*id) == "" {
			return a.fail(w, "service residual-restore", cleanup.NewError("INVALID_ARGUMENT", "缺少 --id"))
		}
		var result registryclean.ItemResult
		if err := client.Call(ctx, "residual_registry_restore", privileged.RegistryRestoreRequest{BackupID: *id}, &result); err != nil {
			return a.fail(w, "service residual-restore", cleanup.NewError("SERVICE_ERROR", err.Error()))
		}
		return a.ok(w, "service residual-restore", result)
	case "residual-backups":
		if err := parse(newFlags("service residual-backups"), args[1:]); err != nil {
			return a.fail(w, "service residual-backups", err)
		}
		var result []registryclean.BackupInfo
		if err := client.Call(ctx, "residual_registry_backups", nil, &result); err != nil {
			return a.fail(w, "service residual-backups", cleanup.NewError("SERVICE_ERROR", err.Error()))
		}
		return a.ok(w, "service residual-backups", map[string]any{"backups": result})
	case "cleanup-scan":
		fs := newFlags("service cleanup-scan")
		minAge := fs.Int("min-age-days", -1, "minimum age in days")
		if err := parse(fs, args[1:]); err != nil {
			return a.fail(w, "service cleanup-scan", err)
		}
		req := privileged.CleanupScanRequest{}
		if isFlagSet(fs, "min-age-days") {
			req.MinAgeDays = minAge
		}
		var result cleanup.ScanResult
		if err := client.Call(ctx, "cleanup_scan", req, &result); err != nil {
			return a.fail(w, "service cleanup-scan", cleanup.NewError("SERVICE_ERROR", err.Error()))
		}
		return a.ok(w, "service cleanup-scan", result)
	case "cleanup-execute":
		fs := newFlags("service cleanup-execute")
		scanID := fs.String("scan", "", "cleanup scan id")
		var items stringList
		fs.Var(&items, "item", "item id (repeatable)")
		mode := fs.String("mode", "recycle", "recycle|permanent")
		if err := parse(fs, args[1:]); err != nil {
			return a.fail(w, "service cleanup-execute", err)
		}
		var result cleanup.ExecutionResult
		if err := client.Call(ctx, "cleanup_execute", privileged.CleanupExecuteRequest{ScanID: *scanID, ItemIDs: items, Mode: *mode}, &result); err != nil {
			return a.fail(w, "service cleanup-execute", cleanup.NewError("SERVICE_ERROR", err.Error()))
		}
		return a.ok(w, "service cleanup-execute", result)
	}
	return a.fail(w, "service", cleanup.NewError("INVALID_ARGUMENT", "未知 service 子命令: "+sub))
}
