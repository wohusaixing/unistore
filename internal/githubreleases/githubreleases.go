// Package githubreleases implements a GitHub Releases software source: query
// releases, pick the best Windows portable zip asset, download and verify it,
// extract it safely and record the installed tag for upgrade checks.
package githubreleases

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"unistore/internal/audit"
	"unistore/internal/cleanup"
	"unistore/internal/config"
)

const defaultAPIBase = "https://api.github.com"

type Asset struct {
	ID                 int64  `json:"id,omitempty"`
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	URL                string `json:"url,omitempty"`
	BrowserDownloadURL string `json:"browser_download_url"`
	ContentType        string `json:"content_type,omitempty"`
	Digest             string `json:"digest,omitempty"`
}

type Release struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	HTMLURL     string    `json:"html_url"`
	PublishedAt time.Time `json:"published_at"`
	Prerelease  bool      `json:"prerelease"`
	Body        string    `json:"body,omitempty"`
	Assets      []Asset   `json:"assets"`
}

type Repo struct {
	FullName        string `json:"full_name"`
	HTMLURL         string `json:"html_url"`
	Description     string `json:"description"`
	StargazersCount int    `json:"stargazers_count"`
	Language        string `json:"language"`
	UpdatedAt       string `json:"updated_at"`
}

type AssetChoice struct {
	Asset  Asset  `json:"asset"`
	Kind   string `json:"kind,omitempty"` // zip | exe | msi
	Score  int    `json:"score"`
	Reason string `json:"reason,omitempty"`
}

type ShowResult struct {
	Repo        string      `json:"repo"`
	Tag         string      `json:"tag"`
	Name        string      `json:"name"`
	HTMLURL     string      `json:"htmlUrl"`
	Prerelease  bool        `json:"prerelease"`
	PublishedAt time.Time   `json:"publishedAt"`
	Choice      AssetChoice `json:"choice"`
	Assets      []Asset     `json:"assets"`
	Notes       []string    `json:"notes,omitempty"`
}

type Installed struct {
	Repo         string    `json:"repo"`
	Name         string    `json:"name"`
	Tag          string    `json:"tag"`
	Asset        string    `json:"asset"`
	AssetURL     string    `json:"assetUrl"`
	Kind         string    `json:"kind,omitempty"` // zip | exe | msi
	InstallDir   string    `json:"installDir"`
	DisplayName  string    `json:"displayName,omitempty"`
	Scope        string    `json:"scope"`
	Digest       string    `json:"digest,omitempty"`
	InstalledUTC time.Time `json:"installedUtc"`
	UpdatedUTC   time.Time `json:"updatedUtc"`
}

type InstallRequest struct {
	Repo      string `json:"repo"`
	Version   string `json:"version,omitempty"`   // tag; empty = latest
	Scope     string `json:"scope,omitempty"`     // user (default) | machine
	Dir       string `json:"dir,omitempty"`       // custom install directory (zip only)
	AssetKind string `json:"assetKind,omitempty"` // auto (default) | zip | exe | msi
	AssetName string `json:"assetName,omitempty"` // exact asset name override
	DryRun    bool   `json:"dryRun,omitempty"`
	Force     bool   `json:"force,omitempty"`
}

type InstallResult struct {
	Action            string `json:"action"`
	Repo              string `json:"repo"`
	Name              string `json:"name"`
	FromTag           string `json:"fromTag,omitempty"`
	ToTag             string `json:"toTag"`
	Asset             string `json:"asset"`
	AssetURL          string `json:"assetUrl"`
	Kind              string `json:"kind,omitempty"`
	InstallDir        string `json:"installDir"`
	Digest            string `json:"digest,omitempty"`
	Files             int    `json:"files,omitempty"`
	InstallerExitCode int    `json:"installerExitCode,omitempty"`
	Status            string `json:"status"` // verified | up-to-date | planned | failed
	Message           string `json:"message,omitempty"`
	DurationMS        int64  `json:"durationMs"`
}

type stateFile struct {
	Installed map[string]Installed `json:"installed"`
}

type Client struct {
	paths        config.Paths
	audit        *audit.Log
	http         *http.Client
	base         string
	token        string
	now          func() time.Time
	runInstaller func(ctx context.Context, path string, args []string, timeout time.Duration) (int, string, error)
	detectApp    func(repo string) (version, installDir, displayName string)
}

func New(paths config.Paths, log *audit.Log) *Client {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("UNISTORE_GITHUB_API")), "/")
	if base == "" {
		base = defaultAPIBase
	}
	token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	if token == "" {
		token = strings.TrimSpace(os.Getenv("GH_TOKEN"))
	}
	return &Client{
		paths: paths, audit: log, http: &http.Client{}, base: base, token: token, now: time.Now,
		runInstaller: defaultRunInstaller, detectApp: defaultDetectApp,
	}
}

var repoPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

func normalizeRepo(repo string) (string, error) {
	repo = strings.TrimSpace(repo)
	repo = strings.TrimPrefix(repo, "https://github.com/")
	repo = strings.TrimSuffix(repo, "/")
	if !repoPattern.MatchString(repo) {
		return "", fmt.Errorf("GitHub 仓库名必须是 owner/repo 形式：%q", repo)
	}
	return repo, nil
}

func repoName(repo string) string {
	if i := strings.LastIndex(repo, "/"); i >= 0 {
		return repo[i+1:]
	}
	return repo
}

func (c *Client) statePath() string {
	return filepath.Join(c.paths.Root, "sources", "github-installed.json")
}

func (c *Client) loadState() stateFile {
	st := stateFile{Installed: map[string]Installed{}}
	raw, err := os.ReadFile(c.statePath())
	if err == nil {
		_ = json.Unmarshal(raw, &st)
	}
	if st.Installed == nil {
		st.Installed = map[string]Installed{}
	}
	return st
}

func (c *Client) saveState(st stateFile) error {
	p := c.statePath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (c *Client) getJSON(ctx context.Context, apiPath string, out any) error {
	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, c.base+apiPath, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "UniStore/0.2")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("访问 GitHub API 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 600))
		text := strings.TrimSpace(string(body))
		switch resp.StatusCode {
		case http.StatusNotFound:
			return fmt.Errorf("GitHub 资源不存在: %s", apiPath)
		case http.StatusForbidden, http.StatusTooManyRequests:
			return fmt.Errorf("GitHub API 限流或拒绝（HTTP %d，可设置 GITHUB_TOKEN）: %s", resp.StatusCode, text)
		default:
			return fmt.Errorf("GitHub API HTTP %d: %s", resp.StatusCode, text)
		}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out); err != nil {
		return fmt.Errorf("解析 GitHub API 响应失败: %w", err)
	}
	return nil
}

// Search finds repositories by name/description/topics sorted by stars.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]Repo, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("缺少搜索关键词")
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	var out struct {
		Items []Repo `json:"items"`
	}
	apiPath := "/search/repositories?q=" + url.QueryEscape(query+" in:name,description,topics") +
		"&sort=stars&order=desc&per_page=" + strconv.Itoa(limit)
	if err := c.getJSON(ctx, apiPath, &out); err != nil {
		return nil, err
	}
	if out.Items == nil {
		out.Items = []Repo{}
	}
	return out.Items, nil
}

// Latest returns the latest non-prerelease release of a repository.
func (c *Client) Latest(ctx context.Context, repo string) (Release, error) {
	r, err := normalizeRepo(repo)
	if err != nil {
		return Release{}, err
	}
	var rel Release
	if err := c.getJSON(ctx, "/repos/"+r+"/releases/latest", &rel); err != nil {
		return Release{}, err
	}
	return rel, nil
}

// ReleaseByTag returns one release, accepting either the exact tag or a tag
// with a leading "v" added.
func (c *Client) ReleaseByTag(ctx context.Context, repo, tag string) (Release, error) {
	r, err := normalizeRepo(repo)
	if err != nil {
		return Release{}, err
	}
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return c.Latest(ctx, r)
	}
	var rel Release
	err = c.getJSON(ctx, "/repos/"+r+"/releases/tags/"+url.PathEscape(tag), &rel)
	if err == nil {
		return rel, nil
	}
	alt := tag
	if strings.HasPrefix(strings.ToLower(tag), "v") {
		alt = tag[1:]
	} else {
		alt = "v" + tag
	}
	if alt != tag {
		if err2 := c.getJSON(ctx, "/repos/"+r+"/releases/tags/"+url.PathEscape(alt), &rel); err2 == nil {
			return rel, nil
		}
	}
	return Release{}, err
}

func (c *Client) resolveRelease(ctx context.Context, repo, version string) (Release, error) {
	if strings.TrimSpace(version) == "" {
		return c.Latest(ctx, repo)
	}
	return c.ReleaseByTag(ctx, repo, version)
}

// Show returns release metadata, assets and the best portable Windows zip asset.
func (c *Client) Show(ctx context.Context, repo, version string) (ShowResult, error) {
	r, err := normalizeRepo(repo)
	if err != nil {
		return ShowResult{}, err
	}
	rel, err := c.resolveRelease(ctx, r, version)
	if err != nil {
		return ShowResult{}, err
	}
	choice, err := SelectAsset(rel.Assets)
	if err != nil {
		return ShowResult{}, err
	}
	out := ShowResult{
		Repo: r, Tag: rel.TagName, Name: rel.Name, HTMLURL: rel.HTMLURL,
		Prerelease: rel.Prerelease, PublishedAt: rel.PublishedAt, Choice: choice,
		Assets: rel.Assets, Notes: []string{},
	}
	if choice.Asset.Digest == "" {
		out.Notes = append(out.Notes, "GitHub API 未提供该资产 digest；下载后会记录实际 SHA-256 但无法与官方哈希比对")
	}
	return out, nil
}

// SelectAsset picks the best Windows portable zip asset. Non-zip, 32-bit/ARM,
// non-Windows and symbol/source/checksum assets are rejected.
func selectZipAssetLegacy(assets []Asset) (AssetChoice, error) {
	best := AssetChoice{Score: -1}
	for _, asset := range assets {
		score, reasons := scoreAsset(asset.Name)
		if score < 0 {
			continue
		}
		if score > best.Score {
			best = AssetChoice{Asset: asset, Score: score, Reason: strings.Join(reasons, "；")}
		}
	}
	if best.Score < 0 {
		return AssetChoice{}, fmt.Errorf("没有找到适用于 Windows x64 的便携 zip 资产")
	}
	return best, nil
}

func scoreAsset(name string) (int, []string) {
	lower := strings.ToLower(strings.TrimSpace(name))
	if !strings.HasSuffix(lower, ".zip") {
		return -1, nil
	}
	reject := []string{
		"arm64", "aarch64", "armv7", "armhf", "arm-", "i686", "i386", "x86-32", "x86_32",
		"win32", "32bit", "32-bit", "ia32", "linux", "darwin", "macos", "osx", "freebsd",
		"android", "checksum", "sha256", "sha512", "symbols", "symbol", "debug", "source",
		"sources", "pdb", "sig", "asc",
	}
	for _, bad := range reject {
		if strings.Contains(lower, bad) {
			return -1, nil
		}
	}
	score := 10
	reasons := []string{"zip 便携包"}
	hasWindows := false
	for _, token := range []string{"windows", "win64", "win-", "_win", "pc-windows", "msvc"} {
		if strings.Contains(lower, token) {
			hasWindows = true
			break
		}
	}
	if hasWindows {
		score += 20
		reasons = append(reasons, "Windows 资产")
	} else {
		score -= 8
		reasons = append(reasons, "名称未标注 Windows")
	}
	if strings.Contains(lower, "x86_64") || strings.Contains(lower, "x64") || strings.Contains(lower, "amd64") ||
		strings.Contains(lower, "64bit") || strings.Contains(lower, "64-bit") || strings.Contains(lower, "win64") {
		score += 12
		reasons = append(reasons, "x64 资产")
	}
	if strings.Contains(lower, "msvc") {
		score += 2
		reasons = append(reasons, "MSVC 构建")
	}
	if strings.Contains(lower, "portable") || strings.Contains(lower, "standalone") {
		score++
		reasons = append(reasons, "便携/独立版")
	}
	return score, reasons
}

func (c *Client) auditLog(event, message string, data map[string]any) {
	if c.audit != nil {
		_ = c.audit.Append(event, "github", message, data)
	}
}

func (c *Client) cacheDir(repo, tag string) string {
	safe := strings.ReplaceAll(repo, "/", "_")
	safeTag := regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(tag, "_")
	return filepath.Join(c.paths.Root, "cache", "github", safe, safeTag)
}

func (c *Client) defaultInstallDir(scope, repo string) string {
	if strings.EqualFold(scope, "machine") {
		base := strings.TrimSpace(os.Getenv("ProgramFiles"))
		if base == "" {
			base = `C:\Program Files`
		}
		return filepath.Join(base, repoName(repo))
	}
	base := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
	if base == "" {
		if home, err := os.UserHomeDir(); err == nil {
			base = filepath.Join(home, "AppData", "Local")
		}
	}
	return filepath.Join(base, "Programs", repoName(repo))
}

// Install downloads, verifies, extracts and records a GitHub release zip.
func (c *Client) installLegacy(ctx context.Context, req InstallRequest) (InstallResult, error) {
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
	choice, err := SelectAsset(rel.Assets)
	if err != nil {
		return InstallResult{}, err
	}
	dir := strings.TrimSpace(req.Dir)
	if dir == "" {
		dir = c.defaultInstallDir(scope, repo)
	}
	dir = filepath.Clean(dir)
	if unsafeInstallDir(dir) {
		return InstallResult{}, fmt.Errorf("拒绝安装到受保护目录：%s", dir)
	}
	res := InstallResult{
		Action: "github_install", Repo: repo, Name: repoName(repo), ToTag: rel.TagName,
		Asset: choice.Asset.Name, AssetURL: choice.Asset.BrowserDownloadURL, InstallDir: dir, Status: "planned",
	}
	state := c.loadState()
	existing, installed := state.Installed[strings.ToLower(repo)]
	if installed && dirExists(existing.InstallDir) && !req.Force {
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
		res.Message = "演练：未下载、未解压，将安装 " + rel.TagName + " 到 " + dir
		res.DurationMS = time.Since(start).Milliseconds()
		return res, nil
	}
	cache := c.cacheDir(repo, rel.TagName)
	if err := os.MkdirAll(cache, 0o755); err != nil {
		return InstallResult{}, err
	}
	zipPath := filepath.Join(cache, filepath.Base(choice.Asset.Name))
	digest, err := c.download(ctx, choice.Asset.BrowserDownloadURL, zipPath)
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
		res.Message = "GitHub 资产 digest 与下载内容不一致，拒绝解压执行"
		res.DurationMS = time.Since(start).Milliseconds()
		c.auditLog("github.digest_mismatch", "GitHub 资产校验失败："+repo, map[string]any{"repo": repo, "tag": rel.TagName, "want": want, "got": digest})
		return res, nil
	}
	workRoot := filepath.Join(c.paths.Root, "cache", "github", "work")
	if err := os.MkdirAll(workRoot, 0o755); err != nil {
		return InstallResult{}, err
	}
	staging, err := os.MkdirTemp(workRoot, "stage-*")
	if err != nil {
		return InstallResult{}, err
	}
	defer os.RemoveAll(staging)
	files, err := extractZip(zipPath, staging)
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
	now := c.now().UTC()
	if !installed {
		existing = Installed{Repo: repo, InstalledUTC: now}
	}
	existing.Repo = repo
	existing.Name = repoName(repo)
	existing.Tag = rel.TagName
	existing.Asset = choice.Asset.Name
	existing.AssetURL = choice.Asset.BrowserDownloadURL
	existing.InstallDir = dir
	existing.Scope = scope
	existing.Digest = digest
	if existing.InstalledUTC.IsZero() {
		existing.InstalledUTC = now
	}
	existing.UpdatedUTC = now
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
	c.auditLog("github.install", fmt.Sprintf("GitHub 安装 %s %s", repo, rel.TagName), map[string]any{
		"repo": repo, "tag": rel.TagName, "asset": choice.Asset.Name, "dir": dir, "sha256": digest, "files": files, "scope": scope,
	})
	return res, nil
}

// Upgrade brings an installed GitHub-source app to the latest release.
func (c *Client) Upgrade(ctx context.Context, repo string) (InstallResult, error) {
	r, err := normalizeRepo(repo)
	if err != nil {
		return InstallResult{}, err
	}
	st := c.loadState()
	inst, ok := st.Installed[strings.ToLower(r)]
	if !ok {
		return InstallResult{Action: "github_upgrade", Repo: r, Name: repoName(r), Status: "failed", Message: "该仓库没有通过 GitHub 源安装，请先使用 github-install"}, nil
	}
	fromTag := inst.Tag
	res, err := c.Install(ctx, InstallRequest{Repo: inst.Repo, Scope: inst.Scope, Dir: inst.InstallDir, AssetKind: inst.Kind})
	if err != nil {
		return InstallResult{}, err
	}
	res.Action = "github_upgrade"
	res.FromTag = fromTag
	return res, nil
}

// List returns recorded GitHub-source installs whose directory still exists.
func (c *Client) List() []Installed {
	st := c.loadState()
	out := make([]Installed, 0, len(st.Installed))
	for _, inst := range st.Installed {
		// zip installs are only usable while their extraction directory exists;
		// exe/msi installs are tracked by tag because the installer chooses the
		// real install location (recorded when it can be detected).
		if inst.Kind == "" || inst.Kind == "zip" {
			if inst.InstallDir != "" && !dirExists(inst.InstallDir) {
				continue
			}
		}
		out = append(out, inst)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Repo) < strings.ToLower(out[j].Repo) })
	return out
}

func (c *Client) download(ctx context.Context, rawURL, dest string, accepts ...string) (string, error) {
	if strings.TrimSpace(rawURL) == "" {
		return "", errors.New("资产缺少下载地址")
	}
	dctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(dctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "UniStore/0.2")
	if len(accepts) > 0 {
		req.Header.Set("Accept", accepts[0])
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("下载返回 HTTP %d", resp.StatusCode)
	}
	tmp := dest + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), resp.Body)
	closeErr := f.Close()
	if err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("写入下载文件失败: %w", err)
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return "", closeErr
	}
	if n < 64 {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("下载文件过小（%d 字节）", n)
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func normalizeDigest(digest string) string {
	digest = strings.TrimSpace(digest)
	digest = strings.TrimPrefix(strings.ToLower(digest), "sha256:")
	if len(digest) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return ""
	}
	return digest
}

func shortDigest(digest string) string {
	if len(digest) > 16 {
		return digest[:16] + "…"
	}
	return digest
}

func showTag(tag string) string {
	if strings.TrimSpace(tag) == "" {
		return "(未安装)"
	}
	return tag
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// compareTag compares two release tags. Numeric dot-separated components are
// compared as numbers; a leading "v" is ignored; non-numeric suffixes are
// compared lexically as a last resort.
func compareTag(a, b string) int {
	na, sa := splitTag(a)
	nb, sb := splitTag(b)
	n := len(na)
	if len(nb) > n {
		n = len(nb)
	}
	for i := 0; i < n; i++ {
		var x, y int
		if i < len(na) {
			x = na[i]
		}
		if i < len(nb) {
			y = nb[i]
		}
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
	}
	if sa == sb {
		return 0
	}
	// A release without a pre-release suffix is newer than the same version
	// with a suffix (v1.0.0 > v1.0.0-beta).
	if sa == "" {
		return 1
	}
	if sb == "" {
		return -1
	}
	return strings.Compare(sa, sb)
}

func splitTag(tag string) ([]int, string) {
	tag = strings.TrimSpace(tag)
	tag = strings.TrimPrefix(strings.TrimPrefix(tag, "v"), "V")
	main := tag
	suffix := ""
	for i, r := range tag {
		if (r < '0' || r > '9') && r != '.' {
			main = tag[:i]
			suffix = tag[i:]
			break
		}
	}
	var nums []int
	for _, p := range strings.Split(main, ".") {
		n, _ := strconv.Atoi(p)
		nums = append(nums, n)
	}
	return nums, strings.ToLower(suffix)
}

func unsafeInstallDir(dir string) bool {
	clean := filepath.Clean(dir)
	if clean == "." || clean == "" || filepath.Dir(clean) == clean || len(clean) <= 3 {
		return true
	}
	env := func(k, fallback string) string {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return filepath.Clean(v)
		}
		return fallback
	}
	protected := []string{
		env("WINDIR", `C:\Windows`), env("ProgramFiles", `C:\Program Files`),
		env("ProgramFiles(x86)", `C:\Program Files (x86)`), env("ProgramData", `C:\ProgramData`),
		env("LOCALAPPDATA", ""), env("APPDATA", ""), env("USERPROFILE", ""), env("PUBLIC", ""),
	}
	if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
		protected = append(protected, filepath.Join(local, "Programs"))
	}
	for _, p := range protected {
		if p == "" {
			continue
		}
		// Target equal to or an ancestor of a protected directory is unsafe.
		if pathWithin(p, clean) {
			return true
		}
	}
	win := env("WINDIR", `C:\Windows`)
	return pathWithin(clean, win)
}

func pathWithin(child, parent string) bool {
	if strings.TrimSpace(child) == "" || strings.TrimSpace(parent) == "" {
		return false
	}
	p := strings.ToLower(filepath.Clean(parent))
	c := strings.ToLower(filepath.Clean(child))
	if p == c {
		return true
	}
	rel, err := filepath.Rel(p, c)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// extractZip extracts a zip archive into dest with zip-slip, symlink and size
// protections. It returns the number of extracted files.
func extractZip(zipPath, dest string) (int, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return 0, fmt.Errorf("不是有效的 zip 文件: %w", err)
	}
	defer zr.Close()
	if len(zr.File) > 20000 {
		return 0, errors.New("zip 条目过多，拒绝解压")
	}
	dest = filepath.Clean(dest)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return 0, err
	}
	var total uint64
	files := 0
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		clean := path.Clean(name)
		if clean == "." || clean == "" {
			continue
		}
		if strings.HasPrefix(clean, "/") || clean == ".." || strings.HasPrefix(clean, "../") {
			return 0, fmt.Errorf("zip 条目包含非法路径: %q", f.Name)
		}
		target := filepath.Join(dest, filepath.FromSlash(clean))
		if !pathWithin(target, dest) {
			return 0, fmt.Errorf("zip 条目越出目标目录: %q", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return 0, err
			}
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return 0, fmt.Errorf("zip 包含符号链接，拒绝解压: %q", f.Name)
		}
		if f.UncompressedSize64 > 512<<20 {
			return 0, fmt.Errorf("zip 条目过大，拒绝解压: %q", f.Name)
		}
		total += f.UncompressedSize64
		if total > 4<<30 {
			return 0, errors.New("zip 解压后总大小超过 4GB，拒绝解压")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return 0, err
		}
		rc, err := f.Open()
		if err != nil {
			return 0, err
		}
		mode := f.Mode().Perm()
		if mode == 0 {
			mode = 0o644
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode|0o600)
		if err != nil {
			rc.Close()
			return 0, err
		}
		_, copyErr := io.Copy(out, io.LimitReader(rc, int64(f.UncompressedSize64)+1))
		closeErr := out.Close()
		rc.Close()
		if copyErr != nil {
			return 0, copyErr
		}
		if closeErr != nil {
			return 0, closeErr
		}
		files++
	}
	if files == 0 {
		return 0, errors.New("zip 中没有文件")
	}
	return files, nil
}
