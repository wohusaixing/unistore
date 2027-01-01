// Package toolchain detects installed language toolchains and CLI tools, checks
// for newer versions through their official channels, and upgrades them using
// the tool's own updater (or winget for machine-wide runtimes).
package toolchain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"

	"unistore/internal/audit"
	"unistore/internal/config"
	"unistore/internal/githubreleases"
)

type Status struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Kind            string   `json:"kind"` // toolchain | package-manager | cli
	Installed       bool     `json:"installed"`
	Version         string   `json:"version,omitempty"`
	Path            string   `json:"path,omitempty"`
	Latest          string   `json:"latest,omitempty"`
	UpdateAvailable bool     `json:"updateAvailable"`
	Channel         string   `json:"channel,omitempty"`
	Scope           string   `json:"scope,omitempty"`
	UpgradeCommand  string   `json:"upgradeCommand,omitempty"`
	Evidence        []string `json:"evidence,omitempty"`
	CheckError      string   `json:"checkError,omitempty"`
}

type UpgradeResult struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	FromVersion string `json:"fromVersion,omitempty"`
	ToVersion   string `json:"toVersion,omitempty"`
	Status      string `json:"status"` // verified | up-to-date | unverified | failed
	Message     string `json:"message,omitempty"`
	Command     string `json:"command,omitempty"`
	ExitCode    int    `json:"exitCode,omitempty"`
	Output      string `json:"output,omitempty"`
	DurationMS  int64  `json:"durationMs"`
}

type def struct {
	ID, Name, Kind, Scope string
}

var order = []string{"rust", "go", "python", "pip", "uv", "node", "npm", "bun", "opencode", "claude"}

var defs = map[string]def{
	"rust":     {"rust", "Rust (rustc/rustup)", "toolchain", "user"},
	"go":       {"go", "Go", "toolchain", "machine"},
	"python":   {"python", "Python", "toolchain", "machine"},
	"pip":      {"pip", "pip", "package-manager", "user"},
	"uv":       {"uv", "uv", "toolchain", "user"},
	"node":     {"node", "Node.js", "toolchain", "machine"},
	"npm":      {"npm", "npm", "package-manager", "user"},
	"bun":      {"bun", "Bun", "toolchain", "user"},
	"opencode": {"opencode", "OpenCode", "cli", "user"},
	"claude":   {"claude", "Claude Code", "cli", "user"},
}

type runFunc func(ctx context.Context, timeout time.Duration, name string, args ...string) (string, int, error)

type Service struct {
	run            runFunc
	lookPath       func(string) (string, error)
	client         *http.Client
	github         *githubreleases.Client
	audit          *audit.Log
	now            func() time.Time
	disableNetwork bool
}

func New(paths config.Paths, log *audit.Log) *Service {
	return &Service{
		run:      defaultRun,
		lookPath: exec.LookPath,
		client:   &http.Client{},
		github:   githubreleases.New(paths, log),
		audit:    log,
		now:      time.Now,
	}
}

func defaultRun(ctx context.Context, timeout time.Duration, name string, args ...string) (string, int, error) {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	text := string(out)
	if err != nil {
		if cctx.Err() == context.DeadlineExceeded {
			return text, -2, fmt.Errorf("命令执行超时（%s）", name)
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return text, ee.ExitCode(), nil
		}
		return text, -1, err
	}
	return text, 0, nil
}

var versionPattern = regexp.MustCompile(`\d+\.\d+(?:\.\d+){0,2}`)

func parseVersion(s string) string {
	return versionPattern.FindString(s)
}

func compareVersions(a, b string) int {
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
	for _, p := range strings.FieldsFunc(v, func(r rune) bool { return r == '.' || r == '-' || r == '+' }) {
		n := 0
		for _, r := range p {
			if r < '0' || r > '9' {
				break
			}
			n = n*10 + int(r-'0')
		}
		out = append(out, n)
	}
	return out
}

func majorMinor(v string) string {
	parts := versionParts(v)
	if len(parts) < 2 {
		return strings.TrimSpace(v)
	}
	return fmt.Sprintf("%d.%d", parts[0], parts[1])
}

func (s *Service) runTool(ctx context.Context, timeout time.Duration, name string, args ...string) (string, int, error) {
	if s.run == nil {
		return defaultRun(ctx, timeout, name, args...)
	}
	return s.run(ctx, timeout, name, args...)
}

func (s *Service) pathOf(name string) string {
	if s.lookPath != nil {
		if p, err := s.lookPath(name); err == nil {
			return p
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

func (s *Service) auditLog(event, message string, data map[string]any) {
	if s.audit != nil {
		_ = s.audit.Append(event, "toolchain", message, data)
	}
}

func (s *Service) getJSON(ctx context.Context, rawURL string, out any) error {
	if s.disableNetwork {
		return errors.New("network disabled")
	}
	client := s.client
	if client == nil {
		client = http.DefaultClient
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "UniStore/0.2")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

// detect returns the installed version and executable path. A missing command
// is reported as ("", "", nil), not as an error.
func (s *Service) detect(ctx context.Context, id string) (string, string, error) {
	switch id {
	case "rust":
		out, code, err := s.runTool(ctx, 20*time.Second, "rustc", "--version")
		if err != nil || code != 0 {
			return "", "", nil
		}
		return parseVersion(out), s.pathOf("rustc"), nil
	case "go":
		out, code, err := s.runTool(ctx, 20*time.Second, "go", "version")
		if err != nil || code != 0 {
			return "", "", nil
		}
		return parseVersion(out), s.pathOf("go"), nil
	case "python":
		out, code, err := s.runTool(ctx, 20*time.Second, "python", "--version")
		if err != nil || code != 0 {
			return "", "", nil
		}
		return parseVersion(out), s.pathOf("python"), nil
	case "pip":
		out, code, err := s.runTool(ctx, 30*time.Second, "python", "-m", "pip", "--version")
		if err != nil || code != 0 {
			return "", "", nil
		}
		return parseVersion(out), s.pathOf("python"), nil
	case "uv":
		out, code, err := s.runTool(ctx, 20*time.Second, "uv", "--version")
		if err != nil || code != 0 {
			return "", "", nil
		}
		return parseVersion(out), s.pathOf("uv"), nil
	case "node":
		out, code, err := s.runTool(ctx, 20*time.Second, "node", "--version")
		if err != nil || code != 0 {
			return "", "", nil
		}
		return parseVersion(out), s.pathOf("node"), nil
	case "npm":
		out, code, err := s.runTool(ctx, 30*time.Second, "npm", "--version")
		if err != nil || code != 0 {
			return "", "", nil
		}
		return parseVersion(out), s.pathOf("npm"), nil
	case "bun":
		out, code, err := s.runTool(ctx, 20*time.Second, "bun", "--version")
		if err != nil || code != 0 {
			return "", "", nil
		}
		return parseVersion(out), s.pathOf("bun"), nil
	case "opencode":
		out, code, err := s.runTool(ctx, 20*time.Second, "opencode", "--version")
		if err != nil || code != 0 {
			return "", "", nil
		}
		return parseVersion(out), s.pathOf("opencode"), nil
	case "claude":
		out, code, err := s.runTool(ctx, 20*time.Second, "claude", "--version")
		if err != nil || code != 0 {
			return "", "", nil
		}
		return parseVersion(out), s.pathOf("claude"), nil
	}
	return "", "", fmt.Errorf("未知工具：%s", id)
}

func (s *Service) githubLatest(ctx context.Context, repo string) (string, string, error) {
	if s.disableNetwork || s.github == nil {
		return "", "", errors.New("network disabled")
	}
	rel, err := s.github.Latest(ctx, repo)
	if err != nil {
		return "", "", err
	}
	return parseVersion(rel.TagName), rel.HTMLURL, nil
}

var wingetShowVersionPattern = regexp.MustCompile(`(?im)^\s*(?:版本|version)\s*[:：]\s*([0-9][0-9A-Za-z.+_-]*)`)

// parseWingetShowVersion extracts the package version from `winget show`
// output (localized Chinese "版本:" or English "Version:").
func parseWingetShowVersion(out string) string {
	m := wingetShowVersionPattern.FindStringSubmatch(out)
	if len(m) < 2 {
		return ""
	}
	return parseVersion(m[1])
}

// wingetLatest asks winget for the version the winget source would install.
// Check and Upgrade use the same authority, so a tool is not reported as
// upgradable when `winget upgrade` has no newer package (e.g. Python 3.12.10
// vs an upstream/third-party list claiming 3.12.16).
func (s *Service) wingetLatest(ctx context.Context, id string) (string, []string, error) {
	out, code, err := s.runTool(ctx, 60*time.Second, "winget", "show", "--id", id, "--exact", "--accept-source-agreements", "--disable-interactivity")
	if err != nil {
		return "", nil, err
	}
	if code != 0 {
		return "", nil, fmt.Errorf("winget show %s 退出码 %d", id, code)
	}
	v := parseWingetShowVersion(out)
	if v == "" {
		return "", nil, fmt.Errorf("无法解析 winget show %s 的版本", id)
	}
	return v, []string{"winget show --id " + id + " --exact"}, nil
}

func (s *Service) latest(ctx context.Context, id, installed string) (string, []string, error) {
	var evidence []string
	var err error
	switch id {
	case "rust":
		out, code, rerr := s.runTool(ctx, 45*time.Second, "rustup", "check")
		if rerr != nil {
			return "", evidence, rerr
		}
		// rustup check exits with a non-zero status (e.g. 100) when updates are
		// available; the output is still valid and is what we parse below.
		evidence = append(evidence, fmt.Sprintf("rustup check (exit %d)", code))
		for _, line := range strings.Split(out, "\n") {
			lower := strings.ToLower(line)
			if !strings.Contains(lower, "stable") {
				continue
			}
			if idx := strings.Index(lower, "update available:"); idx >= 0 {
				if m := regexp.MustCompile(`update available:.*->\s*v?([0-9][0-9.]*)`).FindStringSubmatch(line); len(m) > 1 {
					evidence = append(evidence, strings.TrimSpace(line))
					return m[1], evidence, nil
				}
			}
			if strings.Contains(lower, "up to date") {
				evidence = append(evidence, strings.TrimSpace(line))
				return installed, evidence, nil
			}
		}
		return "", evidence, errors.New("无法解析 rustup check 输出")

	case "go":
		return s.wingetLatest(ctx, "GoLang.Go")

	case "python":
		return s.wingetLatest(ctx, "Python.Python."+majorMinor(installed))

	case "pip":
		if s.disableNetwork {
			return "", evidence, nil
		}
		var pypi struct {
			Info struct {
				Version string `json:"version"`
			} `json:"info"`
		}
		if err := s.getJSON(ctx, "https://pypi.org/pypi/pip/json", &pypi); err != nil {
			return "", evidence, err
		}
		evidence = append(evidence, "https://pypi.org/pypi/pip/json")
		return parseVersion(pypi.Info.Version), evidence, nil

	case "uv":
		if s.disableNetwork {
			return "", evidence, nil
		}
		var pypi struct {
			Info struct {
				Version string `json:"version"`
			} `json:"info"`
		}
		if err := s.getJSON(ctx, "https://pypi.org/pypi/uv/json", &pypi); err != nil {
			return "", evidence, err
		}
		evidence = append(evidence, "https://pypi.org/pypi/uv/json")
		return parseVersion(pypi.Info.Version), evidence, nil

	case "node":
		return s.wingetLatest(ctx, "OpenJS.NodeJS.LTS")

	case "npm":
		out, code, rerr := s.runTool(ctx, 60*time.Second, "npm", "view", "npm", "version")
		if rerr != nil {
			return "", evidence, rerr
		}
		if code != 0 {
			return "", evidence, fmt.Errorf("npm view 退出码 %d", code)
		}
		evidence = append(evidence, "npm view npm version")
		return parseVersion(out), evidence, nil

	case "bun":
		v, url, gerr := s.githubLatest(ctx, "oven-sh/bun")
		if gerr != nil {
			return "", evidence, gerr
		}
		evidence = append(evidence, "GitHub Releases "+url)
		return v, evidence, nil

	case "opencode":
		var lastErr error
		for _, repo := range []string{"anomalyco/opencode", "sst/opencode"} {
			v, url, gerr := s.githubLatest(ctx, repo)
			if gerr == nil {
				evidence = append(evidence, "GitHub Releases "+url)
				return v, evidence, nil
			}
			lastErr = gerr
		}
		return "", evidence, lastErr

	case "claude":
		if s.disableNetwork {
			return "", evidence, nil
		}
		var meta struct {
			Version string `json:"version"`
		}
		if err := s.getJSON(ctx, "https://registry.npmjs.org/@anthropic-ai/claude-code/latest", &meta); err != nil {
			return "", evidence, err
		}
		evidence = append(evidence, "https://registry.npmjs.org/@anthropic-ai/claude-code/latest")
		return parseVersion(meta.Version), evidence, nil
	}
	return "", evidence, err
}

func (s *Service) httpText(ctx context.Context, rawURL string) (string, error) {
	client := s.client
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "UniStore/0.2")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return string(raw), err
}

// Check returns the installed/latest status of one tool.
func (s *Service) Check(ctx context.Context, id string) Status {
	id = strings.ToLower(strings.TrimSpace(id))
	d, ok := defs[id]
	if !ok {
		return Status{ID: id, CheckError: "未知工具：" + id}
	}
	st := Status{ID: d.ID, Name: d.Name, Kind: d.Kind, Scope: d.Scope}
	version, path, err := s.detect(ctx, d.ID)
	if err != nil {
		st.CheckError = err.Error()
		return st
	}
	if version == "" {
		st.UpgradeCommand = upgradeCommand(d.ID, "")
		st.Evidence = []string{"未检测到可执行文件或命令"}
		return st
	}
	st.Installed = true
	st.Version = version
	st.Path = path
	latest, evidence, lerr := s.latest(ctx, d.ID, version)
	st.Evidence = evidence
	if latest != "" {
		st.Latest = latest
		st.UpdateAvailable = compareVersions(version, latest) < 0
	}
	if lerr != nil {
		st.CheckError = lerr.Error()
	}
	st.UpgradeCommand = upgradeCommand(d.ID, version)
	return st
}

// List checks every supported tool. Network/updater failures are reported in
// each status CheckError field rather than failing the whole list.
func (s *Service) List(ctx context.Context) []Status {
	out := make([]Status, 0, len(order))
	for _, id := range order {
		out = append(out, s.Check(ctx, id))
	}
	return out
}

func wingetUpgrade(id string) (string, []string, time.Duration) {
	return "winget", []string{"upgrade", "--id", id, "--exact", "--silent", "--accept-package-agreements", "--accept-source-agreements", "--disable-interactivity"}, 20 * time.Minute
}

func upgradeCommand(id, installed string) string {
	name, args, _ := upgradeSpec(id, installed)
	if name == "" {
		return ""
	}
	return strings.TrimSpace(name + " " + strings.Join(args, " "))
}

func upgradeSpec(id, installed string) (string, []string, time.Duration) {
	switch id {
	case "rust":
		return "rustup", []string{"update", "stable"}, 30 * time.Minute
	case "go":
		return wingetUpgrade("GoLang.Go")
	case "python":
		return wingetUpgrade("Python.Python." + majorMinor(installed))
	case "pip":
		return "python", []string{"-m", "pip", "install", "--upgrade", "pip"}, 10 * time.Minute
	case "uv":
		return "uv", []string{"self", "update"}, 10 * time.Minute
	case "node":
		return wingetUpgrade("OpenJS.NodeJS.LTS")
	case "npm":
		return "npm", []string{"install", "-g", "npm@latest"}, 15 * time.Minute
	case "bun":
		return "bun", []string{"upgrade"}, 20 * time.Minute
	case "opencode":
		return "opencode", []string{"upgrade"}, 20 * time.Minute
	case "claude":
		return "claude", []string{"update"}, 10 * time.Minute
	}
	return "", nil, 0
}

// Upgrade runs the tool's updater and verifies the installed version afterwards.
func (s *Service) Upgrade(ctx context.Context, id string) (UpgradeResult, error) {
	start := time.Now()
	id = strings.ToLower(strings.TrimSpace(id))
	before := s.Check(ctx, id)
	res := UpgradeResult{ID: id, Name: before.Name}
	if before.CheckError == "未知工具："+id || before.Name == "" {
		return res, fmt.Errorf("未知工具：%s（支持：%s）", id, strings.Join(order, ", "))
	}
	if !before.Installed {
		res.Status = "failed"
		res.Message = "未检测到该工具，无法升级"
		res.DurationMS = time.Since(start).Milliseconds()
		return res, nil
	}
	res.FromVersion = before.Version
	res.ToVersion = before.Version
	if before.Latest != "" && compareVersions(before.Version, before.Latest) >= 0 {
		res.Status = "up-to-date"
		res.Message = fmt.Sprintf("已是最新版本 %s", before.Version)
		res.DurationMS = time.Since(start).Milliseconds()
		return res, nil
	}
	name, args, timeout := upgradeSpec(id, before.Version)
	if name == "" {
		return res, fmt.Errorf("工具 %s 没有配置升级命令", id)
	}
	res.Command = strings.TrimSpace(name + " " + strings.Join(args, " "))
	out, code, err := s.runTool(ctx, timeout, name, args...)
	res.ExitCode = code
	res.Output = truncate(out, 1500)
	afterVersion, _, _ := s.detect(ctx, id)
	res.ToVersion = afterVersion
	switch {
	case err != nil:
		res.Status = "failed"
		res.Message = "升级命令执行失败：" + err.Error()
	case code != 0:
		res.Status = "failed"
		res.Message = fmt.Sprintf("升级命令退出码 %d：%s", code, truncate(out, 800))
	case afterVersion == "":
		res.Status = "unverified"
		res.Message = "升级命令退出 0，但无法重新检测版本"
	case before.Version != afterVersion:
		res.Status = "verified"
		res.Message = fmt.Sprintf("版本 %s -> %s，回读核验", before.Version, afterVersion)
	case before.Latest != "" && compareVersions(afterVersion, before.Latest) >= 0:
		res.Status = "verified"
		res.Message = fmt.Sprintf("已是目标版本 %s", afterVersion)
	default:
		res.Status = "unverified"
		res.Message = fmt.Sprintf("命令成功但版本仍为 %s（可能已是最新或需要管理员权限）", afterVersion)
	}
	res.DurationMS = time.Since(start).Milliseconds()
	s.auditLog("toolchain.upgrade", fmt.Sprintf("工具链升级 %s %s：%s -> %s %s", id, before.Name, before.Version, afterVersion, res.Status), map[string]any{
		"id": id, "from": before.Version, "to": afterVersion, "status": res.Status, "exitCode": code, "command": res.Command,
	})
	return res, nil
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}
