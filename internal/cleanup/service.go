package cleanup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"unistore/internal/audit"
	"unistore/internal/config"
)

type ServiceOptions struct {
	Paths    config.Paths
	Audit    *audit.Log
	Env      func() Environment
	Now      func() time.Time
	Scanners []Scanner
	Deleter  Deleter
}

type Service struct {
	paths    config.Paths
	audit    *audit.Log
	env      func() Environment
	now      func() time.Time
	scanners []Scanner
	deleter  Deleter
	mu       sync.Mutex
}

func NewService(opts ServiceOptions) *Service {
	s := &Service{
		paths:    opts.Paths,
		audit:    opts.Audit,
		env:      opts.Env,
		now:      opts.Now,
		scanners: opts.Scanners,
		deleter:  opts.Deleter,
	}
	if s.paths.Root == "" {
		s.paths = config.DefaultPaths()
	}
	if s.audit == nil {
		s.audit = audit.New(s.paths.AuditFile)
	}
	if s.env == nil {
		s.env = CurrentEnvironment
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.scanners == nil {
		s.scanners = DefaultScanners()
	}
	if s.deleter == nil {
		s.deleter = FileSystemDeleter{}
	}
	_ = s.paths.EnsureCreated()
	return s
}

func (s *Service) Paths() config.Paths { return s.paths }

func (s *Service) Categories() []CategoryInfo {
	return []CategoryInfo{
		{CategoryBuild, "构建缓存", "Rust target、Node node_modules、.NET bin/obj、Python 缓存、CMake/Gradle/Maven 构建目录等可重建缓存", true, false},
		{CategoryAI, "AI 生成/绘图目录", "ComfyUI output/temp、Stable Diffusion WebUI outputs/tmp 等用户生成内容", false, false},
		{CategorySystem, "系统/磁盘清理", "TEMP 过期项、崩溃转储、浏览器缓存、缩略图缓存、Windows 更新缓存、错误报告等", true, true},
		{CategoryCustom, "自定义规则", "用户配置的路径/通配符清理规则（微信/QQ 等后续可添加）", false, false},
	}
}

func (s *Service) Scan(req ScanRequest) (ScanResult, error) {
	cats, err := NormalizeCategories(req.Categories)
	if err != nil {
		return ScanResult{}, err
	}
	cfg, err := config.Load(s.paths)
	if err != nil {
		return ScanResult{}, NewError("CONFIG_ERROR", "读取清理配置失败："+err.Error())
	}
	env := s.env()
	now := s.now().UTC()

	minAge := cfg.DefaultMinAgeDays
	if minAge < 0 {
		minAge = 0
	}
	if req.MinAgeDays != nil {
		if *req.MinAgeDays < 0 {
			return ScanResult{}, NewError("INVALID_ARGUMENT", "minAgeDays must be >= 0")
		}
		minAge = *req.MinAgeDays
	}

	var roots []string
	switch {
	case len(req.Roots) > 0:
		for _, r := range req.Roots {
			n, err := NormalizePath(r)
			if err != nil {
				return ScanResult{}, err
			}
			roots = append(roots, n)
		}
	case len(cfg.ScanRoots) > 0:
		for _, r := range cfg.ScanRoots {
			if n, err := NormalizePath(r); err == nil {
				roots = append(roots, n)
			}
		}
	default:
		fallback := env.UserProfile
		if fallback == "" {
			fallback = "C:\\"
		}
		n, _ := NormalizePath(fallback)
		roots = []string{n}
	}

	ctx := &ScanContext{
		Categories: cats,
		Roots:      roots,
		MinAgeDays: minAge,
		Now:        now,
		Config:     cfg,
		Env:        env,
	}

	catSet := map[Category]bool{}
	for _, c := range cats {
		catSet[c] = true
	}

	var items []Item
	var scanErrs []string
	byPath := map[string]int{}
	for _, scanner := range s.scanners {
		if !catSet[scanner.Category()] {
			continue
		}
		found, errs := scanner.Scan(ctx)
		scanErrs = append(scanErrs, errs...)
		for _, item := range found {
			key := strings.ToLower(item.Path)
			if idx, ok := byPath[key]; ok {
				if !items[idx].Selectable && item.Selectable {
					items[idx] = item
				}
				continue
			}
			byPath[key] = len(items)
			items = append(items, item)
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].SizeBytes != items[j].SizeBytes {
			return items[i].SizeBytes > items[j].SizeBytes
		}
		return strings.ToLower(items[i].Path) < strings.ToLower(items[j].Path)
	})

	result := ScanResult{
		ScanID:     newScanID(now),
		CreatedUTC: now,
		Roots:      roots,
		MinAgeDays: minAge,
		Categories: cats,
		Items:      items,
		TotalItems: len(items),
		Errors:     scanErrs,
	}
	if result.Items == nil {
		result.Items = []Item{}
	}
	for _, item := range items {
		result.TotalBytes += item.SizeBytes
		if item.Selectable {
			result.SelectableCount++
			result.SelectableBytes += item.SizeBytes
			if item.DefaultSelected {
				result.DefaultSelectedCount++
				result.DefaultSelectedBytes += item.SizeBytes
			}
		}
	}
	if err := writeJSONFile(s.paths.ScanFile(result.ScanID), result); err != nil {
		return ScanResult{}, NewError("IO_ERROR", "保存扫描记录失败："+err.Error())
	}
	s.appendAudit("cleanup.scan", "cleanup", fmt.Sprintf("扫描完成：%d 项，共 %s", result.TotalItems, FormatBytes(result.TotalBytes)),
		map[string]any{"scanId": result.ScanID, "categories": result.Categories, "items": result.TotalItems, "totalBytes": result.TotalBytes, "defaultSelected": result.DefaultSelectedCount})
	return result, nil
}

var scanIDPattern = regexp.MustCompile(`^cs-[0-9a-z-]+$`)

func (s *Service) LoadScan(scanID string) (ScanResult, error) {
	if !scanIDPattern.MatchString(scanID) {
		return ScanResult{}, NewError("INVALID_ARGUMENT", "invalid scan id")
	}
	raw, err := os.ReadFile(s.paths.ScanFile(scanID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ScanResult{}, NewError("NOT_FOUND", "扫描记录不存在："+scanID)
		}
		return ScanResult{}, NewError("IO_ERROR", err.Error())
	}
	var result ScanResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return ScanResult{}, NewError("CORRUPT_STATE", "扫描记录损坏："+scanID)
	}
	if result.Items == nil {
		result.Items = []Item{}
	}
	return result, nil
}

func (s *Service) Execute(scanID string, itemIDs []string, modeRaw string) (ExecutionResult, error) {
	mode, err := ParseDeleteMode(modeRaw)
	if err != nil {
		return ExecutionResult{}, err
	}
	if len(itemIDs) == 0 {
		return ExecutionResult{}, NewError("INVALID_ARGUMENT", "至少需要选择一个待清理项（itemIds）")
	}
	scan, err := s.LoadScan(scanID)
	if err != nil {
		return ExecutionResult{}, err
	}
	env := s.env()
	started := s.now().UTC()
	byID := map[string]Item{}
	for _, item := range scan.Items {
		byID[item.ID] = item
	}

	result := ExecutionResult{ScanID: scanID, Mode: mode, StartedUTC: started, Items: []ItemResult{}}
	seen := map[string]bool{}
	for _, rawID := range itemIDs {
		id := strings.TrimSpace(rawID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		item, ok := byID[id]
		if !ok {
			result.Skipped++
			result.Items = append(result.Items, ItemResult{ID: id, Status: "skipped", Message: "不在扫描记录中"})
			continue
		}
		normalized, err := NormalizePath(item.Path)
		if err != nil {
			result.Skipped++
			result.Items = append(result.Items, ItemResult{ID: id, Path: item.Path, Name: item.Name, Status: "skipped", Message: "路径无效"})
			continue
		}
		if info, err := os.Lstat(normalized); err != nil {
			result.Skipped++
			msg := "路径已不存在"
			if !os.IsNotExist(err) {
				msg = "无法访问：" + err.Error()
			}
			result.Items = append(result.Items, ItemResult{ID: id, Path: normalized, Name: item.Name, Status: "skipped", Message: msg})
			continue
		} else if info.IsDir() {
			item.Kind = KindDirectory
		} else {
			item.Kind = KindFile
		}
		if protected, why := IsHardProtected(normalized, env); protected {
			result.Skipped++
			result.Items = append(result.Items, ItemResult{ID: id, Path: normalized, Name: item.Name, Status: "skipped", Message: why})
			continue
		}
		if isReparsePoint(normalized) {
			result.Skipped++
			result.Items = append(result.Items, ItemResult{ID: id, Path: normalized, Name: item.Name, Status: "skipped", Message: "重解析点/符号链接不会作为清理目标"})
			continue
		}
		if item.RequiresElevation && !env.IsElevated {
			result.Skipped++
			result.Items = append(result.Items, ItemResult{ID: id, Path: normalized, Name: item.Name, Status: "skipped", Message: "需要管理员权限（可通过一次性授权服务执行）"})
			continue
		}
		outcome := s.deleter.Delete(normalized, item.Kind, mode)
		ir := ItemResult{ID: id, Path: normalized, Name: item.Name, Size: item.SizeBytes, Success: outcome.Success, Status: outcome.Status, Message: outcome.Message}
		if outcome.Success {
			ir.Size = item.SizeBytes
			result.Succeeded++
			result.FreedBytes += item.SizeBytes
		} else {
			result.Failed++
		}
		result.Items = append(result.Items, ir)
	}
	result.CompletedUTC = s.now().UTC()
	_ = writeJSONFile(s.paths.ResultFile(scanID), result)
	s.appendAudit("cleanup.execute", "cleanup", fmt.Sprintf("执行清理：成功 %d，失败 %d，跳过 %d", result.Succeeded, result.Failed, result.Skipped),
		map[string]any{"scanId": scanID, "mode": mode, "succeeded": result.Succeeded, "failed": result.Failed, "skipped": result.Skipped, "freedBytes": result.FreedBytes})
	return result, nil
}

// Run scans and executes the default-selected safe items, all through the same validation path.
func (s *Service) Run(req ScanRequest, modeRaw string) (RunResult, error) {
	if _, err := ParseDeleteMode(modeRaw); err != nil {
		return RunResult{}, err
	}
	scan, err := s.Scan(req)
	if err != nil {
		return RunResult{}, err
	}
	var ids []string
	for _, item := range scan.Items {
		if item.Selectable && item.DefaultSelected {
			ids = append(ids, item.ID)
		}
	}
	if len(ids) == 0 {
		now := s.now().UTC()
		m, _ := ParseDeleteMode(modeRaw)
		return RunResult{Scan: scan, Execution: ExecutionResult{ScanID: scan.ScanID, Mode: m, StartedUTC: now, CompletedUTC: now, Items: []ItemResult{}}}, nil
	}
	exec, err := s.Execute(scan.ScanID, ids, modeRaw)
	if err != nil {
		return RunResult{}, err
	}
	return RunResult{Scan: scan, Execution: exec}, nil
}

// ---- Custom rules ----

func (s *Service) ListRules() ([]config.Rule, error) {
	cfg, err := config.Load(s.paths)
	if err != nil {
		return nil, NewError("CONFIG_ERROR", err.Error())
	}
	if cfg.Rules == nil {
		return []config.Rule{}, nil
	}
	return cfg.Rules, nil
}

func (s *Service) AddRule(name, pattern string, minAgeDays int, defaultSelected bool, reason string) (config.Rule, error) {
	name = strings.TrimSpace(name)
	pattern = strings.TrimSpace(pattern)
	if name == "" {
		return config.Rule{}, NewError("INVALID_ARGUMENT", "规则名称不能为空")
	}
	if pattern == "" {
		return config.Rule{}, NewError("INVALID_ARGUMENT", "规则路径/模式不能为空")
	}
	if minAgeDays < 0 {
		return config.Rule{}, NewError("INVALID_ARGUMENT", "minAgeDays 必须 >= 0")
	}
	expanded, err := ExpandPattern(pattern)
	if err != nil {
		return config.Rule{}, err
	}
	root, err := FixedRoot(expanded)
	if err != nil {
		return config.Rule{}, err
	}
	if protected, why := IsHardProtected(root, s.env()); protected {
		return config.Rule{}, NewError("PROTECTED", "不能为受保护位置添加清理规则："+why)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := config.Load(s.paths)
	if err != nil {
		return config.Rule{}, NewError("CONFIG_ERROR", err.Error())
	}
	for _, existing := range cfg.Rules {
		if strings.EqualFold(strings.TrimSpace(existing.Pattern), pattern) {
			return config.Rule{}, NewError("INVALID_ARGUMENT", "相同路径的清理规则已存在："+existing.ID)
		}
	}
	rule := config.Rule{ID: newRuleID(), Name: name, Pattern: pattern, MinAgeDays: minAgeDays, DefaultSelected: defaultSelected, Enabled: true, Reason: strings.TrimSpace(reason)}
	cfg.Rules = append(cfg.Rules, rule)
	if err := config.Save(s.paths, cfg); err != nil {
		return config.Rule{}, NewError("IO_ERROR", err.Error())
	}
	s.appendAudit("cleanup.rule.added", "cleanup", "新增清理规则："+rule.Name, map[string]any{"id": rule.ID, "pattern": rule.Pattern})
	return rule, nil
}

func (s *Service) RemoveRule(ruleID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := config.Load(s.paths)
	if err != nil {
		return NewError("CONFIG_ERROR", err.Error())
	}
	idx := -1
	for i, r := range cfg.Rules {
		if r.ID == ruleID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return NewError("NOT_FOUND", "规则不存在："+ruleID)
	}
	removed := cfg.Rules[idx]
	cfg.Rules = append(cfg.Rules[:idx], cfg.Rules[idx+1:]...)
	if err := config.Save(s.paths, cfg); err != nil {
		return NewError("IO_ERROR", err.Error())
	}
	s.appendAudit("cleanup.rule.removed", "cleanup", "删除清理规则："+removed.Name, map[string]any{"id": ruleID})
	return nil
}

func (s *Service) SetRuleEnabled(ruleID string, enabled bool) (config.Rule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := config.Load(s.paths)
	if err != nil {
		return config.Rule{}, NewError("CONFIG_ERROR", err.Error())
	}
	for i := range cfg.Rules {
		if cfg.Rules[i].ID == ruleID {
			cfg.Rules[i].Enabled = enabled
			if err := config.Save(s.paths, cfg); err != nil {
				return config.Rule{}, NewError("IO_ERROR", err.Error())
			}
			s.appendAudit("cleanup.rule.updated", "cleanup", fmt.Sprintf("规则 %s enabled=%v", cfg.Rules[i].Name, enabled), map[string]any{"id": ruleID, "enabled": enabled})
			return cfg.Rules[i], nil
		}
	}
	return config.Rule{}, NewError("NOT_FOUND", "规则不存在："+ruleID)
}

func (s *Service) appendAudit(event, kind, message string, data any) {
	if s.audit != nil {
		_ = s.audit.Append(event, kind, message, data)
	}
}

// FormatBytes formats a byte count in a compact human-readable form.
func FormatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func writeJSONFile(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
