// Package officialsite implements software sources described by a small
// manifest: version probe URL + regex, download URL template, silent installer
// arguments and a detector. Built-in manifests cover PixPin (stable/beta) and
// users can add their own manifests under sources/official-sites.json.
package officialsite

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"unistore/internal/audit"
	"unistore/internal/cleanup"
	"unistore/internal/config"
	"unistore/internal/inventory"
)

type Channel struct {
	VersionURL          string `json:"versionUrl"`
	VersionRegex        string `json:"versionRegex"`
	DownloadURLTemplate string `json:"downloadUrlTemplate"`
	SilentArgs          string `json:"silentArgs,omitempty"`
	Scope               string `json:"scope,omitempty"` // user | machine
	FileType            string `json:"fileType,omitempty"`
	SHA256              string `json:"sha256,omitempty"` // optional pinned digest
}

type Manifest struct {
	ID         string             `json:"id"`
	Name       string             `json:"name"`
	Homepage   string             `json:"homepage,omitempty"`
	Publisher  string             `json:"publisher,omitempty"`
	DetectName string             `json:"detectNameRegex,omitempty"`
	Channels   map[string]Channel `json:"channels"`
	Custom     bool               `json:"-"`
}

type Release struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Channel        string   `json:"channel"`
	Version        string   `json:"version"`
	CurrentVersion string   `json:"currentVersion,omitempty"`
	DownloadURL    string   `json:"downloadUrl"`
	Scope          string   `json:"scope,omitempty"`
	UpToDate       bool     `json:"upToDate"`
	Evidence       []string `json:"evidence,omitempty"`
}

type Result struct {
	Action            string `json:"action"`
	ID                string `json:"id"`
	Name              string `json:"name"`
	Channel           string `json:"channel"`
	FromVersion       string `json:"fromVersion,omitempty"`
	ToVersion         string `json:"toVersion"`
	DownloadURL       string `json:"downloadUrl"`
	SHA256            string `json:"sha256,omitempty"`
	Status            string `json:"status"` // verified | up-to-date | unverified | failed | planned
	Message           string `json:"message,omitempty"`
	InstallerExitCode int    `json:"installerExitCode,omitempty"`
	DurationMS        int64  `json:"durationMs"`
}

type Service struct {
	paths     config.Paths
	audit     *audit.Log
	client    *http.Client
	manifests map[string]Manifest
}

func New(paths config.Paths, log *audit.Log) *Service {
	s := &Service{paths: paths, audit: log, client: &http.Client{}, manifests: map[string]Manifest{}}
	s.resetManifests()
	return s
}

func (s *Service) resetManifests() {
	s.manifests = map[string]Manifest{}
	for _, m := range builtins() {
		s.manifests[m.ID] = m
	}
	s.loadCustom()
}

func builtins() []Manifest {
	return []Manifest{
		{
			ID: "pixpin", Name: "PixPin", Homepage: "https://pixpin.com/",
			Publisher: "Shenzhen Shendu Tujing Technology Co., Ltd.", DetectName: `(?i)pixpin`,
			Channels: map[string]Channel{
				"stable": {
					VersionURL:          "https://pixpin.com/download/",
					VersionRegex:        `PixPin_win_([0-9.]+)\.exe`,
					DownloadURLTemplate: "https://download.pixpinapp.com/PixPin_win_{version}.exe",
					SilentArgs:          "/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /SP- /CURRENTUSER",
					Scope:               "user", FileType: "inno",
				},
				"beta": {
					VersionURL:          "https://pixpin.com/docs/beta-changelog/instructions",
					VersionRegex:        `3\.[0-9]+\.[0-9]+\.[0-9]+`,
					DownloadURLTemplate: "https://download.pixpinapp.com/PixPin_win_{version}.exe",
					SilentArgs:          "/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /SP- /CURRENTUSER",
					Scope:               "user", FileType: "inno",
				},
			},
		},
	}
}

type customFile struct {
	Manifests []Manifest `json:"manifests"`
}

func (s *Service) loadCustom() {
	path := s.CustomPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var file customFile
	if json.Unmarshal(raw, &file) != nil {
		return
	}
	for _, m := range file.Manifests {
		m = normalizeCustomManifest(m)
		if m.ID == "" || m.Name == "" || len(m.Channels) == 0 {
			continue
		}
		s.manifests[m.ID] = m
	}
}

func normalizeCustomManifest(m Manifest) Manifest {
	m.ID = strings.ToLower(strings.TrimSpace(m.ID))
	m.Name = strings.TrimSpace(m.Name)
	m.Custom = true
	if m.DetectName == "" && m.Name != "" {
		m.DetectName = "(?i)" + regexp.QuoteMeta(m.Name)
	}
	return m
}

// CustomPath is the user-editable official-source manifest file.
func (s *Service) CustomPath() string {
	return filepath.Join(s.paths.Root, "sources", "official-sites.json")
}

// CustomJSON returns the current custom manifest JSON, or an empty template.
func (s *Service) CustomJSON() string {
	raw, err := os.ReadFile(s.CustomPath())
	if err == nil && strings.TrimSpace(string(raw)) != "" {
		return string(raw)
	}
	return "{\n  \"manifests\": []\n}\n"
}

func validateCustomJSON(raw string) (customFile, error) {
	var file customFile
	if strings.TrimSpace(raw) == "" {
		return file, nil
	}
	if err := json.Unmarshal([]byte(raw), &file); err != nil {
		return file, fmt.Errorf("JSON 格式错误：%w", err)
	}
	seen := map[string]bool{}
	for i := range file.Manifests {
		m := &file.Manifests[i]
		m.ID = strings.ToLower(strings.TrimSpace(m.ID))
		m.Name = strings.TrimSpace(m.Name)
		if m.ID == "" {
			return file, fmt.Errorf("第 %d 个 manifest 缺少 id", i+1)
		}
		if seen[m.ID] {
			return file, fmt.Errorf("manifest id 重复：%s", m.ID)
		}
		seen[m.ID] = true
		if m.Name == "" {
			return file, fmt.Errorf("manifest %s 缺少 name", m.ID)
		}
		if len(m.Channels) == 0 {
			return file, fmt.Errorf("manifest %s 没有 channels", m.ID)
		}
		if m.DetectName != "" {
			if _, err := regexp.Compile(m.DetectName); err != nil {
				return file, fmt.Errorf("manifest %s 的 detectNameRegex 无效：%w", m.ID, err)
			}
		}
		for name, ch := range m.Channels {
			if strings.TrimSpace(ch.VersionURL) == "" || strings.TrimSpace(ch.VersionRegex) == "" || strings.TrimSpace(ch.DownloadURLTemplate) == "" {
				return file, fmt.Errorf("manifest %s 的渠道 %s 缺少 versionUrl/versionRegex/downloadUrlTemplate", m.ID, name)
			}
			if _, err := regexp.Compile(ch.VersionRegex); err != nil {
				return file, fmt.Errorf("manifest %s 渠道 %s 的 versionRegex 无效：%w", m.ID, name, err)
			}
		}
	}
	return file, nil
}

// SaveCustomJSON validates, atomically writes and reloads the custom official
// source manifests without restarting UniStore.
func (s *Service) SaveCustomJSON(raw string) error {
	file, err := validateCustomJSON(raw)
	if err != nil {
		return err
	}
	file.Manifests = append([]Manifest(nil), file.Manifests...)
	out, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	path := s.CustomPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(out, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	s.resetManifests()
	return nil
}

func (s *Service) List() []Manifest {
	out := make([]Manifest, 0, len(s.manifests))
	for _, m := range s.manifests {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Service) manifest(id string) (Manifest, error) {
	m, ok := s.manifests[strings.ToLower(strings.TrimSpace(id))]
	if !ok {
		return Manifest{}, fmt.Errorf("未知官方站点软件源：%s", id)
	}
	return m, nil
}

func (s *Service) latest(ctx context.Context, m Manifest, channel string) (Release, error) {
	channel = strings.ToLower(strings.TrimSpace(channel))
	if channel == "" {
		channel = "stable"
	}
	ch, ok := m.Channels[channel]
	if !ok {
		return Release{}, fmt.Errorf("%s 没有 %s 通道", m.Name, channel)
	}
	if ch.VersionURL == "" || ch.VersionRegex == "" || ch.DownloadURLTemplate == "" {
		return Release{}, fmt.Errorf("%s/%s 的 manifest 不完整", m.ID, channel)
	}
	vctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(vctx, http.MethodGet, ch.VersionURL, nil)
	if err != nil {
		return Release{}, err
	}
	req.Header.Set("User-Agent", "UniStore/0.2 (+https://github.com/)")
	resp, err := s.client.Do(req)
	if err != nil {
		return Release{}, fmt.Errorf("读取版本页面失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return Release{}, fmt.Errorf("版本页面返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return Release{}, err
	}
	re, err := regexp.Compile(ch.VersionRegex)
	if err != nil {
		return Release{}, fmt.Errorf("manifest 版本正则无效: %w", err)
	}
	match := re.FindStringSubmatch(string(body))
	if len(match) == 0 {
		return Release{}, fmt.Errorf("版本页面未匹配到版本号（%s）", ch.VersionURL)
	}
	version := match[0]
	if len(match) > 1 && strings.TrimSpace(match[1]) != "" {
		version = match[1]
	}
	version = strings.TrimSpace(version)
	if version == "" {
		return Release{}, fmt.Errorf("版本页面匹配到空版本号")
	}
	url := strings.ReplaceAll(ch.DownloadURLTemplate, "{version}", version)
	url = strings.ReplaceAll(url, "{channel}", channel)
	scope := ch.Scope
	if scope == "" {
		scope = "user"
	}
	return Release{
		ID: m.ID, Name: m.Name, Channel: channel, Version: version,
		DownloadURL: url, Scope: scope,
		Evidence: []string{"版本页面: " + ch.VersionURL, "匹配规则: " + ch.VersionRegex},
	}, nil
}

// Check reports the latest official version and the currently installed version.
func (s *Service) Check(ctx context.Context, id, channel string) (Release, error) {
	m, err := s.manifest(id)
	if err != nil {
		return Release{}, err
	}
	rel, err := s.latest(ctx, m, channel)
	if err != nil {
		return Release{}, err
	}
	rel.CurrentVersion = installedVersion(m)
	rel.UpToDate = rel.CurrentVersion != "" && compareVersion(rel.CurrentVersion, rel.Version) >= 0
	return rel, nil
}

// Install downloads the official installer, verifies its SHA-256 (when pinned),
// runs it silently, and verifies the installed version from the registry.
func (s *Service) Install(ctx context.Context, id, channel, scope string, dryRun bool) (Result, error) {
	start := time.Now()
	m, err := s.manifest(id)
	if err != nil {
		return Result{}, err
	}
	rel, err := s.Check(ctx, m.ID, channel)
	if err != nil {
		return Result{}, err
	}
	if strings.TrimSpace(scope) == "" {
		scope = rel.Scope
	}
	scope = strings.ToLower(scope)
	res := Result{
		Action: "official_upgrade", ID: m.ID, Name: m.Name, Channel: rel.Channel,
		FromVersion: rel.CurrentVersion, ToVersion: rel.Version, DownloadURL: rel.DownloadURL,
		Status: "planned", DurationMS: 0,
	}
	if rel.UpToDate {
		res.Status = "up-to-date"
		res.Message = fmt.Sprintf("已是最新版本 %s", rel.CurrentVersion)
		res.DurationMS = time.Since(start).Milliseconds()
		return res, nil
	}
	if dryRun {
		res.Message = "演练：未下载、未安装"
		res.DurationMS = time.Since(start).Milliseconds()
		return res, nil
	}
	if scope == "machine" && !isElevated() {
		res.Status = "failed"
		res.Message = "该源要求所有用户安装，但当前进程没有管理员权限"
		res.DurationMS = time.Since(start).Milliseconds()
		return res, nil
	}
	cache := filepath.Join(s.paths.Root, "cache", "official")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		return Result{}, err
	}
	name := sanitize(m.ID + "-" + rel.Version + filepath.Ext(rel.DownloadURL))
	installer := filepath.Join(cache, name)
	digest, err := s.download(ctx, rel.DownloadURL, installer)
	if err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		res.DurationMS = time.Since(start).Milliseconds()
		s.log("official.download_failed", m, res)
		return res, nil
	}
	res.SHA256 = digest
	ch := m.Channels[rel.Channel]
	if ch.SHA256 != "" && !strings.EqualFold(ch.SHA256, digest) {
		res.Status = "failed"
		res.Message = "SHA-256 与 manifest 不匹配，拒绝执行"
		res.DurationMS = time.Since(start).Milliseconds()
		s.log("official.hash_mismatch", m, res)
		return res, nil
	}
	args := strings.Fields(ch.SilentArgs)
	code, output, runErr := runInstaller(ctx, installer, args)
	res.InstallerExitCode = code
	after := installedVersion(m)
	detail := truncate(output, 600)
	if after != "" && compareVersion(after, rel.Version) >= 0 {
		res.Status = "verified"
		res.Message = fmt.Sprintf("版本 %s -> %s，注册表回读核验", showVersion(res.FromVersion), after)
		if code != 0 || runErr != nil {
			res.Message += fmt.Sprintf("（安装器退出码 %d，但目标版本已安装成功）", code)
		}
	} else if runErr != nil {
		res.Status = "failed"
		res.Message = "安装器执行失败：" + runErr.Error() + " " + detail
	} else if code != 0 {
		res.Status = "failed"
		res.Message = fmt.Sprintf("安装器退出码 %d：%s", code, detail)
	} else {
		res.Status = "unverified"
		res.Message = fmt.Sprintf("安装器退出 0，但注册表版本为 %s，未达到目标 %s", showVersion(after), rel.Version)
	}
	res.DurationMS = time.Since(start).Milliseconds()
	s.log("official.install", m, res)
	return res, nil
}

func (s *Service) download(ctx context.Context, url, dest string) (string, error) {
	dctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(dctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "UniStore/0.2")
	resp, err := s.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载安装包失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("下载安装包返回 HTTP %d", resp.StatusCode)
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
		return "", fmt.Errorf("写入安装包失败: %w", err)
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return "", closeErr
	}
	if n < 1024 {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("下载内容过小（%d 字节），拒绝执行", n)
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Service) log(event string, m Manifest, res Result) {
	if s.audit == nil {
		return
	}
	_ = s.audit.Append(event, "official", fmt.Sprintf("%s %s：%s -> %s %s", m.Name, res.Channel, showVersion(res.FromVersion), showVersion(res.ToVersion), res.Status), map[string]any{
		"id": m.ID, "channel": res.Channel, "from": res.FromVersion, "to": res.ToVersion,
		"status": res.Status, "exitCode": res.InstallerExitCode, "sha256": res.SHA256,
	})
}

func installedVersion(m Manifest) string {
	apps, err := inventory.List()
	if err != nil {
		return ""
	}
	var match *regexp.Regexp
	if m.DetectName != "" {
		match, _ = regexp.Compile(m.DetectName)
	}
	best := ""
	for _, app := range apps {
		if match != nil {
			if !match.MatchString(app.Name) {
				continue
			}
		} else if !strings.Contains(strings.ToLower(app.Name), strings.ToLower(m.Name)) {
			continue
		}
		if compareVersion(app.Version, best) > 0 {
			best = app.Version
		}
	}
	return best
}

func compareVersion(a, b string) int {
	pa, pb := versionParts(a), versionParts(b)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
	}
	return 0
}

func versionParts(v string) []int {
	v = strings.TrimSpace(strings.TrimPrefix(v, "v"))
	var out []int
	for _, part := range strings.FieldsFunc(v, func(r rune) bool { return r == '.' || r == '-' || r == '+' }) {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil {
			out = append(out, 0)
			continue
		}
		out = append(out, n)
	}
	return out
}

func runInstaller(ctx context.Context, path string, args []string) (int, string, error) {
	rctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(rctx, path, args...)
	cmd.Dir = filepath.Dir(path)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	text := string(out)
	if err != nil {
		if rctx.Err() == context.DeadlineExceeded {
			return -2, text, fmt.Errorf("安装器执行超时")
		}
		var exitErr *exec.ExitError
		if ok := asExitError(err, &exitErr); ok {
			return exitErr.ExitCode(), text, nil
		}
		return -1, text, err
	}
	return 0, text, nil
}

func asExitError(err error, target **exec.ExitError) bool {
	if e, ok := err.(*exec.ExitError); ok {
		*target = e
		return true
	}
	return false
}

func isElevated() bool {
	return cleanup.CurrentEnvironment().IsElevated
}

func sanitize(s string) string {
	return regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(s, "_")
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

func showVersion(v string) string {
	if strings.TrimSpace(v) == "" {
		return "(未安装)"
	}
	return v
}
