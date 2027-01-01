package software

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"unistore/internal/audit"
	"unistore/internal/cleanup"
	"unistore/internal/config"
	"unistore/internal/inventory"
	"unistore/internal/packages"
	"unistore/internal/registryclean"
	"unistore/internal/residual"
)

type OperationResult struct {
	Action     string `json:"action"`
	Target     string `json:"target"`
	Status     string `json:"status"` // verified | unverified | failed
	Message    string `json:"message,omitempty"`
	ExitCode   int    `json:"exitCode,omitempty"`
	DurationMS int64  `json:"durationMs"`
}

type UninstallRequest struct {
	AppID    string `json:"appId,omitempty"`
	WingetID string `json:"wingetId,omitempty"`
	Silent   bool   `json:"silent"`
}

// UninstallBatchRequest uninstalls one or more applications in one flow. After
// each verified uninstall the high-confidence residuals of that application are
// scanned and cleaned automatically unless SkipResidualCleanup is set.
type UninstallBatchRequest struct {
	AppIDs              []string `json:"appIds,omitempty"`
	WingetID            string   `json:"wingetId,omitempty"`
	Silent              bool     `json:"silent"`
	SkipResidualCleanup bool     `json:"skipResidualCleanup,omitempty"`
	DryRunResiduals     bool     `json:"dryRunResiduals,omitempty"`
}

type UninstallOutcome struct {
	AppID     string                  `json:"appId,omitempty"`
	AppName   string                  `json:"appName,omitempty"`
	Uninstall OperationResult         `json:"uninstall"`
	Residual  *residual.CleanupResult `json:"residual,omitempty"`
}

type UninstallBatchResult struct {
	Action              string             `json:"action"`
	StartedUTC          time.Time          `json:"startedUtc"`
	CompletedUTC        time.Time          `json:"completedUtc"`
	AutoResidualCleanup bool               `json:"autoResidualCleanup"`
	Total               int                `json:"total"`
	Verified            int                `json:"verified"`
	Failed              int                `json:"failed"`
	ResidualCleaned     int                `json:"residualCleaned"`
	ResidualFailed      int                `json:"residualFailed"`
	Outcomes            []UninstallOutcome `json:"outcomes"`
}

type Service struct {
	paths    config.Paths
	audit    *audit.Log
	winget   *packages.Winget
	registry *registryclean.Service
}

func New(paths config.Paths, log *audit.Log) *Service {
	reg := registryclean.NewService(registryclean.ServiceOptions{
		Paths:      paths,
		Audit:      log,
		IsElevated: func() bool { return cleanup.CurrentEnvironment().IsElevated },
	})
	return &Service{paths: paths, audit: log, winget: packages.NewWinget(), registry: reg}
}

func (s *Service) WingetAvailable() bool { return s.winget.Available() }

func (s *Service) List() ([]inventory.App, error) {
	return inventory.List()
}

// WingetPackages lists installed packages known to winget. It is read-only and
// used to attribute installed registry entries to the winget source in the GUI.
func (s *Service) WingetPackages(ctx context.Context) ([]packages.Package, error) {
	if !s.winget.Available() {
		return nil, nil
	}
	return s.winget.List(ctx)
}

func (s *Service) Details(appID string) (inventory.App, error) {
	apps, err := inventory.List()
	if err != nil {
		return inventory.App{}, err
	}
	app, ok := inventory.Find(apps, appID)
	if !ok {
		return inventory.App{}, fmt.Errorf("未找到应用：%s", appID)
	}
	return app, nil
}

func (s *Service) Search(ctx context.Context, query string, limit int) ([]packages.Package, error) {
	rows, err := s.winget.Search(ctx, query)
	if err != nil {
		return nil, err
	}
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	return rows, nil
}

func (s *Service) Upgrades(ctx context.Context) ([]packages.Package, error) {
	return s.winget.Upgrades(ctx)
}

func (s *Service) Install(ctx context.Context, id, version, source, scope string) (OperationResult, error) {
	start := time.Now()
	if strings.TrimSpace(id) == "" {
		return OperationResult{}, fmt.Errorf("缺少 winget 包 ID")
	}
	if !s.winget.Available() {
		return OperationResult{}, fmt.Errorf("未找到 winget，无法安装")
	}
	res, err := s.winget.Install(ctx, id, version, source, scope)
	result := OperationResult{Action: "install", Target: id, ExitCode: res.ExitCode}
	if err != nil {
		result.Status = "failed"
		result.Message = err.Error()
		result.DurationMS = time.Since(start).Milliseconds()
		s.log("software.install", id, result)
		return result, nil
	}
	installed, verr := s.winget.IsInstalled(ctx, id)
	switch {
	case !res.OK:
		result.Status = "failed"
		result.Message = "winget install 失败：" + summarize(res)
	case verr != nil:
		result.Status = "unverified"
		result.Message = "安装命令已结束，但无法回读 winget list：" + verr.Error()
	case installed:
		result.Status = "verified"
		result.Message = "已安装并在 winget 列表中核验"
	default:
		result.Status = "unverified"
		result.Message = "安装命令成功，但 winget 列表中未找到该包"
	}
	result.DurationMS = time.Since(start).Milliseconds()
	s.log("software.install", id, result)
	return result, nil
}

func (s *Service) Upgrade(ctx context.Context, id, version, source, scope string) (OperationResult, error) {
	start := time.Now()
	if strings.TrimSpace(id) == "" {
		return OperationResult{}, fmt.Errorf("缺少 winget 包 ID")
	}
	if !s.winget.Available() {
		return OperationResult{}, fmt.Errorf("未找到 winget，无法升级")
	}
	before, _ := s.winget.List(ctx)
	beforeVersion := ""
	for _, p := range before {
		if strings.EqualFold(p.ID, id) {
			beforeVersion = p.Version
			break
		}
	}
	res, err := s.winget.Upgrade(ctx, id, version, source, scope)
	result := OperationResult{Action: "upgrade", Target: id, ExitCode: res.ExitCode}
	if err != nil {
		result.Status = "failed"
		result.Message = err.Error()
		result.DurationMS = time.Since(start).Milliseconds()
		s.log("software.upgrade", id, result)
		return result, nil
	}
	after, lerr := s.winget.List(ctx)
	afterVersion := ""
	stillUpgradable := false
	for _, p := range after {
		if strings.EqualFold(p.ID, id) {
			afterVersion = p.Version
			stillUpgradable = strings.TrimSpace(p.Available) != "" && !strings.EqualFold(p.Available, "unknown")
			break
		}
	}
	switch {
	case !res.OK:
		result.Status = "failed"
		result.Message = "winget upgrade 失败：" + summarize(res)
	case lerr != nil:
		result.Status = "unverified"
		result.Message = "升级命令已结束，但无法回读版本：" + lerr.Error()
	case afterVersion == "":
		result.Status = "unverified"
		result.Message = "升级后未在 winget 列表中找到该包"
	case beforeVersion != "" && afterVersion == beforeVersion:
		result.Status = "unverified"
		result.Message = fmt.Sprintf("版本未变化（%s），可能已是最新或需要权限", afterVersion)
	case stillUpgradable:
		result.Status = "unverified"
		result.Message = fmt.Sprintf("版本 %s -> %s，但仍有可用更新", beforeVersion, afterVersion)
	default:
		result.Status = "verified"
		result.Message = fmt.Sprintf("版本 %s -> %s，已回读核验", beforeVersion, afterVersion)
	}
	result.DurationMS = time.Since(start).Milliseconds()
	s.log("software.upgrade", id, result)
	return result, nil
}

func (s *Service) Uninstall(ctx context.Context, req UninstallRequest) (OperationResult, error) {
	start := time.Now()
	result := OperationResult{Action: "uninstall", Target: req.AppID}
	if req.AppID == "" && req.WingetID == "" {
		return OperationResult{}, fmt.Errorf("需要 appId 或 wingetId")
	}

	apps, _ := inventory.List()
	var app inventory.App
	var appFound bool
	if req.AppID != "" {
		app, appFound = inventory.Find(apps, req.AppID)
		if !appFound {
			return OperationResult{}, fmt.Errorf("未找到应用：%s", req.AppID)
		}
		result.Target = app.Name
	}

	wingetID := strings.TrimSpace(req.WingetID)
	if wingetID == "" && s.winget.Available() && appFound {
		if listed, err := s.winget.List(ctx); err == nil {
			for _, p := range listed {
				if strings.EqualFold(strings.TrimSpace(p.Name), strings.TrimSpace(app.Name)) {
					wingetID = p.ID
					break
				}
			}
		}
	}

	if wingetID != "" {
		res, err := s.winget.Uninstall(ctx, wingetID, req.Silent)
		result.ExitCode = res.ExitCode
		if err != nil {
			result.Status = "failed"
			result.Message = err.Error()
		} else if !res.OK {
			result.Status = "failed"
			result.Message = "winget uninstall 失败：" + summarize(res)
		} else {
			gone, verifyErr := s.verifyUninstalled(ctx, req.AppID, wingetID)
			switch {
			case verifyErr != nil:
				result.Status = "unverified"
				result.Message = "卸载命令已结束，但无法回读状态：" + verifyErr.Error()
			case gone:
				result.Status = "verified"
				result.Message = "已卸载并回读核验（winget " + wingetID + "）"
			default:
				result.Status = "unverified"
				result.Message = "卸载命令成功，但应用仍然存在（winget " + wingetID + "）"
			}
		}
		result.DurationMS = time.Since(start).Milliseconds()
		s.log("software.uninstall", result.Target, result)
		return result, nil
	}

	if !appFound {
		return OperationResult{}, fmt.Errorf("没有匹配的 winget 包，且未提供可用的注册表应用")
	}
	command := strings.TrimSpace(app.QuietUninstallString)
	if command == "" {
		command = strings.TrimSpace(app.UninstallString)
	}
	if command == "" {
		result.Status = "failed"
		result.Message = "该应用没有可用的卸载命令"
		result.DurationMS = time.Since(start).Milliseconds()
		s.log("software.uninstall", result.Target, result)
		return result, nil
	}
	code, output, err := runCommand(ctx, command, 15*time.Minute)
	result.ExitCode = code
	if err != nil {
		result.Status = "failed"
		result.Message = err.Error()
	} else if code != 0 {
		result.Status = "failed"
		result.Message = fmt.Sprintf("卸载命令退出码 %d：%s", code, truncate(output, 2000))
	} else {
		gone, verifyErr := s.verifyUninstalled(ctx, req.AppID, "")
		switch {
		case verifyErr != nil:
			result.Status = "unverified"
			result.Message = "卸载命令已结束，但无法回读状态：" + verifyErr.Error()
		case gone:
			result.Status = "verified"
			result.Message = "已通过注册表卸载命令卸载并核验"
		default:
			result.Status = "unverified"
			result.Message = "卸载命令退出 0，但应用仍出现在已安装列表中"
		}
	}
	result.DurationMS = time.Since(start).Milliseconds()
	s.log("software.uninstall", result.Target, result)
	return result, nil
}

// UninstallBatch uninstalls each target sequentially and, for every verified
// uninstall, automatically scans and cleans that application's high-confidence
// residual files and registry entries in the same operation.
func (s *Service) UninstallBatch(ctx context.Context, req UninstallBatchRequest) (UninstallBatchResult, error) {
	result := UninstallBatchResult{
		Action: "uninstall_batch", StartedUTC: time.Now().UTC(),
		AutoResidualCleanup: !req.SkipResidualCleanup, Outcomes: []UninstallOutcome{},
	}
	ids := make([]string, 0, len(req.AppIDs))
	seen := map[string]bool{}
	for _, id := range req.AppIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[strings.ToLower(id)] {
			continue
		}
		seen[strings.ToLower(id)] = true
		ids = append(ids, id)
	}
	wingetID := strings.TrimSpace(req.WingetID)
	if len(ids) == 0 && wingetID == "" {
		return result, fmt.Errorf("至少需要一个 appId 或 wingetId")
	}
	appsBefore, _ := inventory.List()
	if len(ids) > 0 {
		for _, id := range ids {
			outcome := UninstallOutcome{AppID: id}
			app, ok := inventory.Find(appsBefore, id)
			if !ok {
				outcome.Uninstall = OperationResult{Action: "uninstall", Target: id, Status: "failed", Message: "未找到应用：" + id}
				result.record(outcome)
				continue
			}
			outcome.AppName = app.Name
			res, err := s.Uninstall(ctx, UninstallRequest{AppID: id, Silent: req.Silent})
			if err != nil {
				res = OperationResult{Action: "uninstall", Target: app.Name, Status: "failed", Message: err.Error()}
			}
			outcome.Uninstall = res
			if res.Status == "verified" && !req.SkipResidualCleanup {
				outcome.Residual = s.cleanupResiduals(app, req.DryRunResiduals)
			}
			result.record(outcome)
		}
	} else {
		outcome := UninstallOutcome{}
		var app inventory.App
		var appFound bool
		if s.winget.Available() {
			if list, err := s.winget.List(ctx); err == nil {
				for _, p := range list {
					if strings.EqualFold(strings.TrimSpace(p.ID), wingetID) {
						outcome.AppName = p.Name
						app, appFound = inventory.FindByName(appsBefore, p.Name)
						break
					}
				}
			}
		}
		res, err := s.Uninstall(ctx, UninstallRequest{WingetID: wingetID, Silent: req.Silent})
		if err != nil {
			res = OperationResult{Action: "uninstall", Target: wingetID, Status: "failed", Message: err.Error()}
		}
		outcome.Uninstall = res
		if res.Status == "verified" && !req.SkipResidualCleanup && appFound {
			outcome.Residual = s.cleanupResiduals(app, req.DryRunResiduals)
		}
		result.record(outcome)
	}
	result.CompletedUTC = time.Now().UTC()
	if s.audit != nil {
		_ = s.audit.Append("software.uninstall_batch", "software", fmt.Sprintf("批量卸载：共 %d，成功 %d，失败 %d，自动清理残留 %d 项", result.Total, result.Verified, result.Failed, result.ResidualCleaned), map[string]any{
			"total": result.Total, "verified": result.Verified, "failed": result.Failed,
			"autoResidualCleanup": result.AutoResidualCleanup,
			"residualCleaned":     result.ResidualCleaned, "residualFailed": result.ResidualFailed,
		})
	}
	return result, nil
}

func (r *UninstallBatchResult) record(outcome UninstallOutcome) {
	r.Total++
	if outcome.Uninstall.Status == "verified" {
		r.Verified++
	} else {
		r.Failed++
	}
	if outcome.Residual != nil {
		r.ResidualCleaned += outcome.Residual.Cleaned
		r.ResidualFailed += outcome.Residual.Failed
	}
	r.Outcomes = append(r.Outcomes, outcome)
}

// cleanupResiduals scans the leftovers of an app after its verified uninstall
// and removes only the default-safe candidates (files to the Recycle Bin,
// registry entries with backup). Review/blocked candidates are reported only.
func (s *Service) cleanupResiduals(app inventory.App, dryRun bool) *residual.CleanupResult {
	appsAfter, _ := inventory.List()
	scan := residual.NewScanner().Scan(app, appsAfter)
	exec := residual.NewExecutor(residual.ExecutorOptions{
		Registry:   s.registry,
		IsElevated: cleanup.CurrentEnvironment().IsElevated,
	})
	out := exec.Execute(scan, true, nil, dryRun)
	if s.audit != nil {
		_ = s.audit.Append("software.residual_cleanup", "software", fmt.Sprintf("卸载后残留清理 %s：清理 %d，跳过 %d，失败 %d", app.Name, out.Cleaned, out.Skipped, out.Failed), map[string]any{
			"appId": app.ID, "appName": app.Name, "groupId": out.GroupID, "dryRun": dryRun,
			"cleaned": out.Cleaned, "skipped": out.Skipped, "failed": out.Failed, "scanned": out.Scanned,
		})
	}
	return &out
}

func (s *Service) verifyUninstalled(ctx context.Context, appID, wingetID string) (bool, error) {
	if appID != "" {
		apps, err := inventory.List()
		if err != nil {
			return false, err
		}
		_, ok := inventory.Find(apps, appID)
		return !ok, nil
	}
	if wingetID != "" && s.winget.Available() {
		installed, err := s.winget.IsInstalled(ctx, wingetID)
		if err != nil {
			return false, err
		}
		return !installed, nil
	}
	return true, nil
}

func (s *Service) log(event, target string, result OperationResult) {
	if s.audit == nil {
		return
	}
	_ = s.audit.Append(event, "software", fmt.Sprintf("%s %s：%s", result.Action, target, result.Status), map[string]any{
		"action": result.Action, "target": target, "status": result.Status,
		"exitCode": result.ExitCode, "message": result.Message, "durationMs": result.DurationMS,
	})
}

func runCommand(ctx context.Context, command string, timeout time.Duration) (int, string, error) {
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "cmd.exe", "/d", "/s", "/c", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	text := string(out)
	if err != nil {
		if errors.Is(cctx.Err(), context.DeadlineExceeded) {
			return -2, text, fmt.Errorf("卸载命令执行超时")
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), text, nil
		}
		return -1, text, err
	}
	return 0, text, nil
}

func summarize(res packages.Result) string {
	text := strings.TrimSpace(res.Stdout)
	if text == "" {
		text = strings.TrimSpace(res.Stderr)
	}
	return truncate(text, 2000)
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}
