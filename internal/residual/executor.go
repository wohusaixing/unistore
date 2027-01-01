package residual

import (
	"time"

	"unistore/internal/cleanup"
)

// RegistryStore is the subset of registryclean.Service needed by the residual
// cleaner: backup-and-delete with readback verification. Keeping it as an
// interface makes the executor testable without touching the real registry.
type RegistryStore interface {
	BackupAndDeleteKey(hive, keyPath string) (string, error)
	BackupAndDeleteValue(hive, keyPath, valueName string) (string, error)
}

type DeleteFunc func(path string, kind cleanup.ItemKind) cleanup.DeleteOutcome

type ExecutorOptions struct {
	Registry   RegistryStore
	Delete     DeleteFunc
	IsElevated bool
	Now        func() time.Time
}

type Executor struct {
	opts ExecutorOptions
}

func NewExecutor(opts ExecutorOptions) *Executor {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Delete == nil {
		opts.Delete = func(path string, kind cleanup.ItemKind) cleanup.DeleteOutcome {
			return (cleanup.FileSystemDeleter{}).Delete(path, kind, cleanup.ModeRecycle)
		}
	}
	return &Executor{opts: opts}
}

// Execute cleans the selected residual candidates. With autoClean=true the
// default-safe candidates are cleaned without a separate user action; review
// and blocked candidates are only reported. With autoClean=false only the
// explicitly selected IDs are processed. dryRun reports planned actions without
// deleting or backing up anything.
func (e *Executor) Execute(scan ScanResult, autoClean bool, selectedIDs []string, dryRun bool) CleanupResult {
	result := CleanupResult{
		GroupID: scan.GroupID, AppID: scan.AppID, AppName: scan.AppName,
		AutoClean: autoClean, DryRun: dryRun, StartedUTC: e.opts.Now().UTC(), Items: []ItemResult{},
	}
	selected := map[string]bool{}
	if autoClean {
		for _, c := range scan.Candidates {
			if c.DefaultSelected && !c.Blocked {
				selected[c.ID] = true
			}
		}
	} else {
		for _, id := range selectedIDs {
			selected[id] = true
		}
	}
	for _, c := range scan.Candidates {
		result.Scanned++
		item := ItemResult{
			CandidateID: c.ID, Kind: c.Kind, Category: c.Category, Name: c.Name,
			RegistryPath: c.RegistryPath, Path: c.Path, Confidence: c.Confidence,
			Evidence: c.Evidence, SizeBytes: c.SizeBytes,
		}
		if c.Blocked {
			item.Action = "skipped"
			item.Message = c.BlockedReason
			if item.Message == "" {
				item.Message = "受保护，不自动清理"
			}
			result.Skipped++
			result.Items = append(result.Items, item)
			continue
		}
		if !selected[c.ID] {
			item.Action = "skipped"
			if autoClean {
				item.Message = "非默认安全项，未自动清理；可在残余清理结果中人工复核"
			} else {
				item.Message = "未选择"
			}
			result.Skipped++
			result.Items = append(result.Items, item)
			continue
		}
		if dryRun {
			item.Action = "planned"
			item.Message = "演练：未执行清理"
			result.Items = append(result.Items, item)
			continue
		}
		switch c.Kind {
		case KindRegistryKey, KindRegistryValue:
			if c.RequiresElevation && !e.opts.IsElevated {
				item.Action = "skipped"
				item.Message = "需要管理员权限（HKLM），未自动清理；可通过管理员服务执行"
				result.Skipped++
				result.Items = append(result.Items, item)
				continue
			}
			if e.opts.Registry == nil {
				item.Action = "failed"
				item.Message = "注册表清理未配置"
				result.Failed++
				result.Items = append(result.Items, item)
				continue
			}
			var backupID string
			var err error
			if c.Kind == KindRegistryKey {
				backupID, err = e.opts.Registry.BackupAndDeleteKey(c.Hive, c.KeyPath)
			} else {
				backupID, err = e.opts.Registry.BackupAndDeleteValue(c.Hive, c.KeyPath, c.ValueName)
			}
			item.BackupID = backupID
			if err != nil {
				item.Action = "failed"
				item.Message = err.Error()
				if backupID != "" {
					item.Message += "（已备份 " + backupID + "，可用 registry-restore 恢复）"
				}
				result.Failed++
				result.Items = append(result.Items, item)
				continue
			}
			item.Action = "cleaned"
			item.Message = "已备份并删除；可用 registry-restore " + backupID + " 恢复"
			result.Cleaned++
			result.Items = append(result.Items, item)

		case KindFile, KindDirectory:
			kind := cleanup.KindFile
			if c.Kind == KindDirectory {
				kind = cleanup.KindDirectory
			}
			out := e.opts.Delete(c.Path, kind)
			switch out.Status {
			case "recycled":
				item.Action = "cleaned"
				item.Message = "已送入回收站（可从回收站恢复）"
				result.Cleaned++
			case "deleted":
				item.Action = "cleaned"
				item.Message = "已删除"
				result.Cleaned++
			case "not-found":
				item.Action = "skipped"
				item.Message = "路径已不存在"
				result.Skipped++
			default:
				item.Action = "failed"
				item.Message = out.Message
				if item.Message == "" {
					item.Message = "删除失败"
				}
				result.Failed++
			}
			result.Items = append(result.Items, item)

		default:
			item.Action = "failed"
			item.Message = "不支持的残留类型"
			result.Failed++
			result.Items = append(result.Items, item)
		}
	}
	result.CompletedUTC = e.opts.Now().UTC()
	return result
}
