package githubreleases

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"unistore/internal/cleanup"
)

// Install downloads a GitHub release asset and installs it:
//   - zip: portable extraction into %LOCALAPPDATA%\Programs\<repo> (or --dir)
//   - exe: silent installer run (Inno/NSIS/Squirrel heuristics, or explicit args)
//   - msi: msiexec /i <file> /qn /norestart
//
// exe/msi installs are verified by matching the installed application in the
// registry inventory and recording its version in the GitHub source state.
func (c *Client) Install(ctx context.Context, req InstallRequest) (InstallResult, error) {
	start := time.Now()
	repo, err := normalizeRepo(req.Repo)
	if err != nil {
		return InstallResult{}, err
	}
	scope := strings.ToLower(strings.TrimSpace(req.Scope))
	if scope == "" {
		scope = "user"
	}
	if scope != "user" && scope != "machine" {
		return InstallResult{}, fmt.Errorf("scope 只能是 user 或 machine")
	}
	if scope == "machine" && !cleanup.CurrentEnvironment().IsElevated {
		return InstallResult{Action: "github_install", Repo: repo, Name: repoName(repo), Status: "failed", Message: "machine scope 需要管理员权限；当前未提权", DurationMS: time.Since(start).Milliseconds()}, nil
	}
	rel, err := c.resolveRelease(ctx, repo, req.Version)
	if err != nil {
		return InstallResult{}, err
	}
	if strings.TrimSpace(rel.TagName) == "" {
		return InstallResult{}, errors.New("GitHub release 缺少 tag_name")
	}
	choice, err := selectAsset(rel.Assets, req.AssetKind, req.AssetName)
	if err != nil {
		return InstallResult{}, err
	}
	kind := choice.Kind
	if kind == "" {
		kind = assetKind(choice.Asset.Name)
	}
	dir := ""
	if kind == "zip" {
		dir = strings.TrimSpace(req.Dir)
		if dir == "" {
			dir = c.defaultInstallDir(scope, repo)
		}
		dir = filepath.Clean(dir)
		if unsafeInstallDir(dir) {
			return InstallResult{}, fmt.Errorf("拒绝安装到受保护目录：%s", dir)
		}
	}
	res := InstallResult{
		Action: "github_install", Repo: repo, Name: repoName(repo), ToTag: rel.TagName,
		Kind: kind, Asset: choice.Asset.Name, AssetURL: choice.Asset.BrowserDownloadURL,
		InstallDir: dir, Status: "planned",
	}
	state := c.loadState()
	existing, installed := state.Installed[strings.ToLower(repo)]
	if installed && stateUsable(existing) && !req.Force {
		res.FromTag = existing.Tag
		if req.Version != "" && strings.EqualFold(existing.Tag, rel.TagName) {
			res.Status = "up-to-date"
			res.Message = "已安装所请求的版本 " + existing.Tag
			res.DurationMS = time.Since(start).Milliseconds()
			return res, nil
		}
		if req.Version == "" && compareTag(existing.Tag, rel.TagName) >= 0 {
			res.Status = "up-to-date"
			res.Message = fmt.Sprintf("已是最新版本 %s（最新 release %s）", existing.Tag, rel.TagName)
			res.DurationMS = time.Since(start).Milliseconds()
			return res, nil
		}
	}
	if req.DryRun {
		if kind == "zip" {
			res.Message = "演练：未下载、未解压，将安装 " + rel.TagName + " 到 " + dir
		} else {
			res.Message = fmt.Sprintf("演练：未下载、未执行安装器，将用 %s 安装 %s（scope=%s）", kind, rel.TagName, scope)
		}
		res.DurationMS = time.Since(start).Milliseconds()
		return res, nil
	}
	cache := c.cacheDir(repo, rel.TagName)
	if err := os.MkdirAll(cache, 0o755); err != nil {
		return InstallResult{}, err
	}
	assetPath := filepath.Join(cache, filepath.Base(choice.Asset.Name))
	digest, err := c.downloadAsset(ctx, choice.Asset, assetPath)
	if err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		res.DurationMS = time.Since(start).Milliseconds()
		c.auditLog("github.install_failed", "下载 GitHub 资产失败："+repo, map[string]any{"repo": repo, "tag": rel.TagName, "error": err.Error()})
		return res, nil
	}
	res.Digest = digest
	if want := normalizeDigest(choice.Asset.Digest); want != "" && !strings.EqualFold(want, digest) {
		res.Status = "failed"
		res.Message = "GitHub 资产 digest 与下载内容不一致，拒绝执行"
		res.DurationMS = time.Since(start).Milliseconds()
		c.auditLog("github.digest_mismatch", "GitHub 资产校验失败："+repo, map[string]any{"repo": repo, "tag": rel.TagName, "want": want, "got": digest})
		return res, nil
	}
	now := c.now().UTC()
	if kind == "zip" {
		workRoot := filepath.Join(c.paths.Root, "cache", "github", "work")
		if err := os.MkdirAll(workRoot, 0o755); err != nil {
			return InstallResult{}, err
		}
		staging, err := os.MkdirTemp(workRoot, "stage-*")
		if err != nil {
			return InstallResult{}, err
		}
		defer os.RemoveAll(staging)
		files, err := extractZip(assetPath, staging)
		if err != nil {
			res.Status = "failed"
			res.Message = "解压失败：" + err.Error()
			res.DurationMS = time.Since(start).Milliseconds()
			return res, nil
		}
		src := staging
		if entries, rerr := os.ReadDir(staging); rerr == nil && len(entries) == 1 && entries[0].IsDir() {
			src = filepath.Join(staging, entries[0].Name())
		}
		if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			return InstallResult{}, err
		}
		backup := ""
		if _, statErr := os.Lstat(dir); statErr == nil {
			backup = dir + ".unistore-old-" + strconv.FormatInt(c.now().UnixNano(), 10)
			if err := os.Rename(dir, backup); err != nil {
				return InstallResult{}, fmt.Errorf("无法替换现有安装目录: %w", err)
			}
		}
		if err := os.Rename(src, dir); err != nil {
			if backup != "" {
				_ = os.Rename(backup, dir)
			}
			res.Status = "failed"
			res.Message = "写入安装目录失败：" + err.Error()
			res.DurationMS = time.Since(start).Milliseconds()
			return res, nil
		}
		if backup != "" {
			_ = os.RemoveAll(backup)
		}
		res.Files = files
		res.InstallDir = dir
		if !dirExists(dir) {
			res.Status = "failed"
			res.Message = "解压完成但安装目录不存在"
			res.DurationMS = time.Since(start).Milliseconds()
			return res, nil
		}
		existing = mergeInstalled(existing, repo, rel.TagName, choice, "zip", dir, "", scope, digest, now)
		state.Installed[strings.ToLower(repo)] = existing
		if err := c.saveState(state); err != nil {
			res.Status = "failed"
			res.Message = "解压完成但保存安装状态失败：" + err.Error()
			res.DurationMS = time.Since(start).Milliseconds()
			return res, nil
		}
		res.Status = "verified"
		res.Message = fmt.Sprintf("已安装 %s -> %s（%d 个文件）；SHA-256 %s", showTag(res.FromTag), rel.TagName, files, shortDigest(digest))
		if normalizeDigest(choice.Asset.Digest) == "" {
			res.Message += "（GitHub 未提供官方 digest，仅记录实际哈希）"
		}
		res.DurationMS = time.Since(start).Milliseconds()
		c.auditLog("github.install", fmt.Sprintf("GitHub 安装 %s %s (zip)", repo, rel.TagName), map[string]any{
			"repo": repo, "tag": rel.TagName, "asset": choice.Asset.Name, "kind": "zip", "dir": dir, "sha256": digest, "files": files, "scope": scope,
		})
		return res, nil
	}

	// exe / msi installer
	cmdName, args := installerCommand(assetPath, kind, scope)
	code, output, runErr := c.runInstaller(ctx, cmdName, args, 20*time.Minute)
	res.InstallerExitCode = code
	afterVersion, afterDir, afterName := c.detectApp(repo)
	res.InstallDir = afterDir
	detail := truncateOutput(output, 600)
	switch {
	case runErr != nil:
		res.Status = "failed"
		res.Message = "安装器执行失败：" + runErr.Error()
	case !installerSuccessCode(code):
		res.Status = "failed"
		res.Message = fmt.Sprintf("安装器退出码 %d：%s", code, detail)
	default:
		existing = mergeInstalled(existing, repo, rel.TagName, choice, kind, afterDir, afterName, scope, digest, now)
		state.Installed[strings.ToLower(repo)] = existing
		if err := c.saveState(state); err != nil {
			res.Status = "unverified"
			res.Message = "安装器执行成功但保存状态失败：" + err.Error()
		} else if afterVersion != "" {
			res.Status = "verified"
			res.Message = fmt.Sprintf("安装器（%s）退出 %d；注册表回读 %s %s", kind, code, afterName, afterVersion)
			if code != 0 {
				res.Message += "（非零退出码但应用已安装）"
			}
		} else {
			res.Status = "unverified"
			res.Message = fmt.Sprintf("安装器退出 %d，但未在注册表清单中匹配到 %s，无法回读版本", code, repoName(repo))
		}
	}
	res.DurationMS = time.Since(start).Milliseconds()
	c.auditLog("github.install", fmt.Sprintf("GitHub 安装 %s %s (%s)", repo, rel.TagName, kind), map[string]any{
		"repo": repo, "tag": rel.TagName, "asset": choice.Asset.Name, "kind": kind, "dir": res.InstallDir, "sha256": digest, "status": res.Status, "exitCode": code, "scope": scope,
	})
	return res, nil
}
