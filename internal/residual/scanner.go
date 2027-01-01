package residual

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows/registry"

	"unistore/internal/inventory"
)

// Scanner finds leftovers of one uninstalled application. It is deliberately
// read-only: it only opens registry keys with READ access and never deletes.
type Scanner struct {
	Now             func() time.Time
	AppData         string
	LocalAppData    string
	ProgramData     string
	UserProfile     string
	Public          string
	WindowsDir      string
	ProgramFiles    string
	ProgramFilesX86 string
	SkipRegistry    bool // tests that only exercise filesystem scanning
}

// NewScanner builds a scanner using the current user's environment.
func NewScanner() *Scanner {
	env := func(key, fallback string) string {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return filepath.Clean(v)
		}
		return fallback
	}
	return &Scanner{
		Now:             time.Now,
		AppData:         env("APPDATA", ""),
		LocalAppData:    env("LOCALAPPDATA", ""),
		ProgramData:     env("ProgramData", `C:\ProgramData`),
		UserProfile:     env("USERPROFILE", ""),
		Public:          env("PUBLIC", `C:\Users\Public`),
		WindowsDir:      env("WINDIR", `C:\Windows`),
		ProgramFiles:    env("ProgramFiles", `C:\Program Files`),
		ProgramFilesX86: env("ProgramFiles(x86)", `C:\Program Files (x86)`),
	}
}

// Scan returns all residual candidates for an app that has just been uninstalled.
// remaining is the installed-app list after the uninstall and is used to protect
// paths/registry keys that other installed software still references.
func (s *Scanner) Scan(app inventory.App, remaining []inventory.App) ScanResult {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	result := ScanResult{
		GroupID: newGroupID(), AppID: app.ID, AppName: app.Name, Publisher: app.Publisher,
		ScannedUTC: now().UTC(), Candidates: []Candidate{}, Errors: []string{},
	}
	if strings.TrimSpace(app.Name) == "" {
		return result
	}
	seen := map[string]bool{}
	add := func(c Candidate) {
		key := string(c.Kind) + "|" + c.RegistryPath + "|" + c.Path + "|" + c.Hive + "|" + strings.ToLower(c.KeyPath) + "|" + c.ValueName
		if seen[key] {
			return
		}
		seen[key] = true
		if c.ID == "" {
			c.ID = candidateID(string(c.Kind), c.RegistryPath, c.Path, c.ValueName)
		}
		if c.AppName == "" {
			c.AppName = app.Name
		}
		if c.Evidence == nil {
			c.Evidence = []string{}
		}
		result.Candidates = append(result.Candidates, c)
	}
	if !s.SkipRegistry {
		s.scanRegistry(app, remaining, add)
	}
	s.scanFiles(app, remaining, add)
	sort.SliceStable(result.Candidates, func(i, j int) bool {
		a, b := result.Candidates[i], result.Candidates[j]
		if a.DefaultSelected != b.DefaultSelected {
			return a.DefaultSelected
		}
		if a.Category != b.Category {
			return a.Category < b.Category
		}
		return a.Name < b.Name
	})
	return result
}

// ---- name / path helpers ----

var nameReplacer = strings.NewReplacer(
	" ", "", "\t", "", "-", "", "_", "", ".", "",
	"（", "", "）", "", "(", "", ")", "",
	"™", "", "®", "", "版", "",
)

func normName(s string) string {
	return strings.ToLower(nameReplacer.Replace(strings.TrimSpace(s)))
}

func nameMatches(candidate, appName string) bool {
	c, a := normName(candidate), normName(appName)
	if c == "" || a == "" {
		return false
	}
	if c == a {
		return true
	}
	if len(a) >= 4 && strings.Contains(c, a) {
		return true
	}
	if len(c) >= 4 && strings.Contains(a, c) {
		return true
	}
	return false
}

var genericNames = map[string]bool{
	"microsoft": true, "windows": true, "google": true, "apple": true, "mozilla": true,
	"python": true, "pythonsoftwarefoundation": true, "nodejs": true, "openjs": true,
	"jetbrains": true, "adobe": true, "intel": true, "nvidia": true, "realtek": true,
	"amd": true, "dell": true, "hp": true, "lenovo": true, "asus": true,
	"tencent": true, "alibaba": true, "baidu": true, "netease": true, "sogou": true,
	"kingsoft": true, "wps": true, "oracle": true, "vmware": true, "github": true,
	"git": true, "rust": true, "rustlang": true, "go": true, "golang": true,
	"dotnet": true, "commons": true, "common": true, "shared": true, "temp": true,
	"tmp": true, "programs": true, "program": true, "software": true, "system": true,
	"update": true, "updater": true, "setup": true, "install": true, "installer": true,
	"uninstall": true, "uninstaller": true, "unins000": true, "msiexec": true,
	"cmd": true, "rundll32": true, "powershell": true, "pwsh": true, "explorer": true,
	"microsoft corporation": true, "深圳市深度图景科技有限公司": true,
}

func genericName(s string) bool {
	n := normName(s)
	if n == "" || len([]rune(n)) < 2 {
		return true
	}
	return genericNames[n]
}

func publisherSafe(publisher string) bool {
	p := strings.TrimSpace(publisher)
	if p == "" || genericName(p) {
		return false
	}
	return len([]rune(normName(p))) >= 3
}

func expandPath(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = strings.Trim(s, `"`)
	s = os.ExpandEnv(s)
	if strings.HasPrefix(s, `\`) && len(s) > 1 && s[1] != '\\' {
		if drv := os.Getenv("SystemDrive"); drv != "" {
			s = drv + s
		}
	}
	return filepath.Clean(s)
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

func extractExe(command string) string {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return ""
	}
	if strings.HasPrefix(cmd, `"`) {
		if end := strings.Index(cmd[1:], `"`); end >= 0 {
			return expandPath(cmd[1 : 1+end])
		}
	}
	lower := strings.ToLower(cmd)
	if i := strings.Index(lower, ".exe"); i >= 0 {
		return expandPath(cmd[:i+4])
	}
	fields := strings.Fields(cmd)
	if len(fields) > 0 {
		return expandPath(fields[0])
	}
	return expandPath(cmd)
}

func stripIconSuffix(icon string) string {
	icon = strings.TrimSpace(icon)
	if strings.HasPrefix(icon, `"`) {
		if end := strings.Index(icon[1:], `"`); end >= 0 {
			return icon[1 : 1+end]
		}
	}
	if idx := strings.LastIndex(icon, ","); idx > 0 {
		tail := strings.TrimSpace(icon[idx+1:])
		if tail != "" && strings.Trim(tail, "0123456789-") == "" {
			return strings.TrimSpace(icon[:idx])
		}
	}
	return icon
}

// installDirOf returns the normalized InstallLocation from the registry entry.
func installDirOf(app inventory.App) string {
	loc := expandPath(app.InstallLocation)
	if loc == "" || loc == "." {
		return ""
	}
	return loc
}

func exeRefs(app inventory.App) []string {
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		base := strings.ToLower(filepath.Base(p))
		if !strings.HasSuffix(base, ".exe") || len(base) < 6 {
			return
		}
		// Generic uninstallers/updaters are shared by many products and cannot
		// identify this application on their own.
		switch base {
		case "unins000.exe", "uninstall.exe", "uninstaller.exe", "uninst.exe",
			"setup.exe", "update.exe", "updater.exe", "msiexec.exe",
			"cmd.exe", "rundll32.exe", "powershell.exe", "pwsh.exe":
			return
		}
		seen[base] = true
	}
	if exe := extractExe(app.UninstallString); exe != "" {
		add(exe)
	}
	if exe := extractExe(app.QuietUninstallString); exe != "" {
		add(exe)
	}
	if app.DisplayIcon != "" {
		add(stripIconSuffix(app.DisplayIcon))
	}
	if app.Name != "" {
		add(app.Name + ".exe")
	}
	out := make([]string, 0, len(seen))
	for b := range seen {
		out = append(out, b)
	}
	sort.Strings(out)
	return out
}

func appNameVariants(name string) []string {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	out := []string{name}
	if idx := strings.LastIndex(name, " ("); idx > 0 && strings.HasSuffix(name, ")") {
		if v := strings.TrimSpace(name[:idx]); v != "" && v != name {
			out = append(out, v)
		}
	}
	if strings.HasSuffix(strings.ToLower(name), " (x64)") || strings.HasSuffix(strings.ToLower(name), " (x86)") {
		// already handled above
	}
	return out
}

func remainingSharesName(remaining []inventory.App, name string) bool {
	for _, r := range remaining {
		if nameMatches(r.Name, name) {
			return true
		}
	}
	return false
}

func remainingSharesPublisher(remaining []inventory.App, publisher string) bool {
	p := normName(publisher)
	if p == "" {
		return false
	}
	for _, r := range remaining {
		if normName(r.Publisher) == p {
			return true
		}
	}
	return false
}

// pathProtectedByRemaining reports whether path overlaps any still-installed
// application's install directory or executable directory.
func pathProtectedByRemaining(path string, remaining []inventory.App) (bool, string) {
	for _, r := range remaining {
		dirs := []string{}
		if loc := installDirOf(r); loc != "" {
			dirs = append(dirs, loc)
		}
		if icon := stripIconSuffix(r.DisplayIcon); icon != "" {
			dirs = append(dirs, filepath.Dir(expandPath(icon)))
		}
		for _, d := range dirs {
			if pathWithin(path, d) {
				return true, "位于其他已安装软件 " + r.Name + " 的目录内"
			}
			if pathWithin(d, path) {
				return true, "包含其他已安装软件 " + r.Name + " 的目录"
			}
		}
	}
	return false, ""
}

func (s *Scanner) protectedRoots() []string {
	roots := []string{
		s.WindowsDir, s.ProgramFiles, s.ProgramFilesX86, s.ProgramData,
		s.AppData, s.LocalAppData, s.UserProfile, s.Public,
	}
	if s.UserProfile != "" {
		roots = append(roots, filepath.Join(s.UserProfile, "Desktop"))
	}
	if s.AppData != "" {
		roots = append(roots, filepath.Join(s.AppData, "Microsoft", "Windows", "Start Menu"))
	}
	if s.LocalAppData != "" {
		roots = append(roots, filepath.Join(s.LocalAppData, "Programs"))
	}
	out := make([]string, 0, len(roots))
	for _, r := range roots {
		if strings.TrimSpace(r) != "" {
			out = append(out, filepath.Clean(r))
		}
	}
	return out
}

func (s *Scanner) dangerousPath(path string) (bool, string) {
	clean := filepath.Clean(path)
	if clean == "." || clean == "" {
		return true, "路径为空"
	}
	if filepath.Dir(clean) == clean || len(clean) <= 3 {
		return true, "不能删除磁盘根目录"
	}
	for _, root := range s.protectedRoots() {
		if pathWithin(clean, root) && !pathWithin(clean, root+string(filepath.Separator)) {
			return true, "路径是受保护目录本身或其父目录：" + root
		}
	}
	if s.WindowsDir != "" && pathWithin(clean, s.WindowsDir) {
		return true, "位于 Windows 系统目录内"
	}
	if s.ProgramFiles != "" && strings.EqualFold(clean, s.ProgramFiles) {
		return true, "不能删除 Program Files 根目录"
	}
	return false, ""
}

// ---- registry scanning ----

func hiveRoot(hive string) registry.Key {
	if strings.EqualFold(hive, "HKLM") {
		return registry.LOCAL_MACHINE
	}
	return registry.CURRENT_USER
}

func registryKeyExists(hive, path string) bool {
	k, err := registry.OpenKey(hiveRoot(hive), path, registry.READ)
	if err != nil {
		return false
	}
	k.Close()
	return true
}

func registryDefaultString(hive, path string) (string, bool) {
	k, err := registry.OpenKey(hiveRoot(hive), path, registry.READ)
	if err != nil {
		return "", false
	}
	defer k.Close()
	v, _, err := k.GetStringValue("")
	if err != nil {
		return "", false
	}
	return v, true
}

func (s *Scanner) scanRegistry(app inventory.App, remaining []inventory.App, add func(Candidate)) {
	installDir := installDirOf(app)
	exes := exeRefs(app)

	// 1. Leftover uninstall entry.
	hive, uninstallPath := uninstallPhysicalKey(app)
	if registryKeyExists(hive, uninstallPath) && !remainingHasRegistry(remaining, hive, uninstallPath) {
		add(Candidate{
			Kind: KindRegistryKey, Category: "uninstall_entry",
			Name: "无效卸载项残留: " + app.Name,
			Hive: hive, KeyPath: uninstallPath, RegistryPath: hive + `\` + uninstallPath,
			Confidence: ConfidenceVeryGood, DefaultSelected: true,
			RequiresElevation: hive == "HKLM",
			Evidence:          []string{"卸载完成后该软件的卸载注册表项仍然存在", "位置: " + hive + `\` + uninstallPath},
		})
	}

	// 2. Vendor / application keys under Software (64-bit and WOW6432Node).
	hives := []string{"HKCU"}
	if strings.EqualFold(app.Scope, "machine") || registryKeyExists("HKLM", "Software") {
		// Scan HKLM too: many per-user apps leave HKLM keys behind. They are
		// marked RequiresElevation and will not be deleted without elevation.
		hives = append(hives, "HKLM")
	}
	for _, h := range hives {
		for _, base := range []string{`Software`, `Software\WOW6432Node`} {
			s.scanTopLevelKey(app, remaining, h, base, add)
		}
	}

	// 3. Run / RunOnce values referencing the removed app.
	runLocations := []struct{ hive, path string }{
		{"HKCU", `Software\Microsoft\Windows\CurrentVersion\Run`},
		{"HKCU", `Software\Microsoft\Windows\CurrentVersion\RunOnce`},
		{"HKLM", `Software\Microsoft\Windows\CurrentVersion\Run`},
		{"HKLM", `Software\Microsoft\Windows\CurrentVersion\RunOnce`},
		{"HKLM", `Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Run`},
		{"HKLM", `Software\WOW6432Node\Microsoft\Windows\CurrentVersion\RunOnce`},
	}
	for _, loc := range runLocations {
		s.scanStartupValues(app, loc.hive, loc.path, installDir, exes, add)
	}

	// 4. App Paths referencing a missing executable or the removed install dir.
	for _, h := range hives {
		s.scanAppPaths(app, h, `Software\Microsoft\Windows\CurrentVersion\App Paths`, installDir, exes, add)
		s.scanRegisteredApplications(app, h, `Software\Classes\Applications`, installDir, exes, add)
	}
}

func uninstallPhysicalKey(app inventory.App) (string, string) {
	hive := "HKCU"
	if strings.EqualFold(app.Scope, "machine") {
		hive = "HKLM"
	}
	p := strings.Trim(strings.TrimSpace(app.RegistryKey), `\`)
	if app.Architecture == "32" && !strings.Contains(strings.ToLower(p), "wow6432node") {
		if len(p) >= len(`Software\`) && strings.EqualFold(p[:len(`Software\`)], `Software\`) {
			p = `Software\WOW6432Node\` + p[len(`Software\`):]
		}
	}
	return hive, p
}

func remainingHasRegistry(remaining []inventory.App, hive, path string) bool {
	for _, r := range remaining {
		rh, rp := uninstallPhysicalKey(r)
		if strings.EqualFold(rh, hive) && strings.EqualFold(rp, path) {
			return true
		}
	}
	return false
}

func (s *Scanner) scanTopLevelKey(app inventory.App, remaining []inventory.App, hive, base string, add func(Candidate)) {
	key, err := registry.OpenKey(hiveRoot(hive), base, registry.READ)
	if err != nil {
		return
	}
	names, err := key.ReadSubKeyNames(-1)
	key.Close()
	if err != nil {
		return
	}
	for _, name := range names {
		matchApp := nameMatches(name, app.Name)
		matchPublisher := publisherSafe(app.Publisher) && normName(name) == normName(app.Publisher)
		if !matchApp && !matchPublisher {
			continue
		}
		// Exact application-name key is the strongest signal. A publisher key is
		// only safe when no other installed app shares that publisher.
		if matchPublisher && !matchApp && remainingSharesPublisher(remaining, app.Publisher) {
			add(Candidate{
				Kind: KindRegistryKey, Category: "vendor_key",
				Name: "发布者注册表键（其他同发布者软件仍在使用）: " + name,
				Hive: hive, KeyPath: base + `\` + name, RegistryPath: hive + `\` + base + `\` + name,
				Confidence: ConfidenceQuestionable, DefaultSelected: false, Blocked: true,
				BlockedReason:     "仍有其他已安装软件属于同一发布者",
				RequiresElevation: hive == "HKLM",
				Evidence:          []string{"键名等于发布者 " + app.Publisher, "其他已安装软件仍属于该发布者"},
			})
			continue
		}
		confidence := ConfidenceVeryGood
		evidence := []string{"顶层键名与应用名称匹配: " + name}
		if matchPublisher && !matchApp {
			confidence = ConfidenceGood
			evidence = []string{"顶层键名与发布者匹配: " + app.Publisher, "没有其他已安装软件属于该发布者"}
		}
		if remainingSharesName(remaining, name) {
			add(Candidate{
				Kind: KindRegistryKey, Category: "vendor_key",
				Name: "应用注册表键（同名软件仍在安装）: " + name,
				Hive: hive, KeyPath: base + `\` + name, RegistryPath: hive + `\` + base + `\` + name,
				Confidence: ConfidenceQuestionable, DefaultSelected: false, Blocked: true,
				BlockedReason:     "仍有同名软件处于已安装状态",
				RequiresElevation: hive == "HKLM",
				Evidence:          evidence,
			})
			continue
		}
		add(Candidate{
			Kind: KindRegistryKey, Category: "vendor_key",
			Name: "应用/发布者注册表键残留: " + name,
			Hive: hive, KeyPath: base + `\` + name, RegistryPath: hive + `\` + base + `\` + name,
			Confidence: confidence, DefaultSelected: true,
			RequiresElevation: hive == "HKLM", Evidence: evidence,
		})
	}
}

func (s *Scanner) scanStartupValues(app inventory.App, hive, path, installDir string, exes []string, add func(Candidate)) {
	key, err := registry.OpenKey(hiveRoot(hive), path, registry.READ)
	if err != nil {
		return
	}
	names, err := key.ReadValueNames(-1)
	if err != nil {
		key.Close()
		return
	}
	for _, name := range names {
		data, _, err := key.GetStringValue(name)
		if err != nil || strings.TrimSpace(data) == "" {
			continue
		}
		matched, strong, evidence := referencesApp(data, installDir, exes)
		if !matched {
			continue
		}
		confidence := ConfidenceGood
		if strong {
			confidence = ConfidenceVeryGood
		}
		add(Candidate{
			Kind: KindRegistryValue, Category: "startup",
			Name: "开机启动项残留: " + name,
			Hive: hive, KeyPath: path, ValueName: name, ValueData: truncateText(data, 300),
			RegistryPath: hive + `\` + path + `\` + name,
			Confidence:   confidence, DefaultSelected: true,
			RequiresElevation: hive == "HKLM",
			Evidence:          evidence,
		})
	}
	key.Close()
}

func referencesApp(data, installDir string, exes []string) (bool, bool, []string) {
	lower := strings.ToLower(data)
	var evidence []string
	strong := false
	if installDir != "" && len(installDir) > 3 && strings.Contains(lower, strings.ToLower(installDir)) {
		evidence = append(evidence, "启动数据指向已卸载软件的安装目录: "+installDir)
		strong = true
	}
	for _, exe := range exes {
		if strings.Contains(lower, exe) {
			evidence = append(evidence, "启动数据引用了该软件的可执行文件: "+exe)
		}
	}
	return len(evidence) > 0, strong, evidence
}

func (s *Scanner) scanAppPaths(app inventory.App, hive, base, installDir string, exes []string, add func(Candidate)) {
	key, err := registry.OpenKey(hiveRoot(hive), base, registry.READ)
	if err != nil {
		return
	}
	names, err := key.ReadSubKeyNames(-1)
	key.Close()
	if err != nil {
		return
	}
	for _, name := range names {
		if !strings.HasSuffix(strings.ToLower(name), ".exe") {
			continue
		}
		matchExe := containsString(exes, strings.ToLower(name))
		if !matchExe && !nameMatches(name, app.Name) {
			continue
		}
		full := base + `\` + name
		target, _ := registryDefaultString(hive, full)
		targetExe := extractExe(target)
		if targetExe == "" {
			targetExe = extractExe(`"` + target + `"`)
		}
		if targetExe != "" {
			if info, err := os.Stat(targetExe); err == nil && !info.IsDir() {
				// Target still exists and is not in the removed install dir.
				if installDir == "" || !pathWithin(targetExe, installDir) {
					continue
				}
			}
		}
		evidence := []string{"App Paths 项匹配该软件: " + name}
		if target != "" {
			evidence = append(evidence, "指向的可执行文件不存在: "+target)
		}
		confidence := ConfidenceGood
		if matchExe {
			confidence = ConfidenceVeryGood
		}
		add(Candidate{
			Kind: KindRegistryKey, Category: "app_path",
			Name: "App Paths 残留: " + name,
			Hive: hive, KeyPath: full, RegistryPath: hive + `\` + full, ValueData: truncateText(target, 200),
			Confidence: confidence, DefaultSelected: true,
			RequiresElevation: hive == "HKLM", Evidence: evidence,
		})
	}
}

func (s *Scanner) scanRegisteredApplications(app inventory.App, hive, base, installDir string, exes []string, add func(Candidate)) {
	key, err := registry.OpenKey(hiveRoot(hive), base, registry.READ)
	if err != nil {
		return
	}
	names, err := key.ReadSubKeyNames(-1)
	key.Close()
	if err != nil {
		return
	}
	for _, name := range names {
		if !strings.HasSuffix(strings.ToLower(name), ".exe") {
			continue
		}
		if !containsString(exes, strings.ToLower(name)) {
			continue
		}
		full := base + `\` + name
		cmd, _ := registryDefaultString(hive, full+`\shell\open\command`)
		targetExe := extractExe(cmd)
		if targetExe == "" {
			continue
		}
		if info, err := os.Stat(targetExe); err == nil && !info.IsDir() {
			if installDir == "" || !pathWithin(targetExe, installDir) {
				continue
			}
		}
		add(Candidate{
			Kind: KindRegistryKey, Category: "file_association",
			Name: "文件关联注册表残留: Applications\\" + name,
			Hive: hive, KeyPath: full, RegistryPath: hive + `\` + full, ValueData: truncateText(cmd, 200),
			Confidence: ConfidenceVeryGood, DefaultSelected: true,
			RequiresElevation: hive == "HKLM",
			Evidence:          []string{"Applications 项匹配该软件可执行文件: " + name, "打开命令指向不存在的文件: " + cmd},
		})
	}
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if strings.EqualFold(item, value) {
			return true
		}
	}
	return false
}

// ---- filesystem scanning ----

type dirCandidate struct {
	path       string
	name       string
	category   string
	confidence Confidence
	evidence   []string
}

func (s *Scanner) scanFiles(app inventory.App, remaining []inventory.App, add func(Candidate)) {
	installDir := installDirOf(app)
	if installDir != "" {
		if info, err := os.Lstat(installDir); err == nil && info.IsDir() {
			blocked := false
			blockedReason := ""
			evidence := []string{"注册表 InstallLocation 指向的目录在卸载后仍存在: " + installDir}
			if bad, why := s.dangerousPath(installDir); bad {
				blocked, blockedReason = true, why
				evidence = append(evidence, "保护: "+why)
			} else if protected, why := pathProtectedByRemaining(installDir, remaining); protected {
				blocked, blockedReason = true, why
				evidence = append(evidence, "保护: "+why)
			}
			items, size := dirStats(installDir)
			evidence = append(evidence, "包含 "+itoa(items)+" 个文件/目录，约 "+humanSize(size))
			confidence := ConfidenceGood
			leafMatch := false
			for _, v := range appNameVariants(app.Name) {
				if nameMatches(filepath.Base(installDir), v) {
					leafMatch = true
					break
				}
			}
			if leafMatch {
				confidence = ConfidenceVeryGood
				evidence = append(evidence, "目录名与应用名称匹配")
			}
			add(Candidate{
				Kind: KindDirectory, Category: "install_dir",
				Name: "安装目录残留: " + installDir, Path: installDir,
				SizeBytes: size, Confidence: confidence,
				DefaultSelected: !blocked, Blocked: blocked, BlockedReason: blockedReason,
				Evidence: evidence,
			})
		}
	}

	// User data / cache directories named after the application.
	type baseDir struct {
		base     string
		category string
	}
	bases := []baseDir{
		{s.AppData, "appdata"},
		{s.LocalAppData, "localappdata"},
		{s.ProgramData, "programdata"},
	}
	if s.LocalAppData != "" {
		bases = append(bases,
			baseDir{filepath.Join(s.LocalAppData, "Programs"), "programs"},
			baseDir{filepath.Join(s.LocalAppData, "Temp"), "temp"},
		)
	}
	for _, b := range bases {
		if strings.TrimSpace(b.base) == "" {
			continue
		}
		for _, variant := range appNameVariants(app.Name) {
			p := filepath.Join(b.base, variant)
			if _, err := os.Lstat(p); err != nil {
				continue
			}
			blocked, blockedReason, evidence, size := s.evaluateDir(p, "目录名与应用名称匹配: "+variant, remaining)
			add(Candidate{
				Kind: KindDirectory, Category: b.category,
				Name: b.category + " 残留: " + p, Path: p, SizeBytes: size,
				Confidence: ConfidenceVeryGood, DefaultSelected: !blocked,
				Blocked: blocked, BlockedReason: blockedReason, Evidence: evidence,
			})
		}
	}

	// Publisher directories under Roaming/Local AppData.
	if publisherSafe(app.Publisher) && !remainingSharesPublisher(remaining, app.Publisher) {
		for _, base := range []struct{ path, category string }{
			{filepath.Join(s.AppData, app.Publisher), "publisher_appdata"},
			{filepath.Join(s.LocalAppData, app.Publisher), "publisher_localappdata"},
		} {
			if strings.TrimSpace(base.path) == "" || strings.TrimSpace(s.AppData) == "" {
				continue
			}
			if _, err := os.Lstat(base.path); err != nil {
				continue
			}
			blocked, blockedReason, evidence, size := s.evaluateDir(base.path, "目录名与发布者匹配: "+app.Publisher, remaining)
			evidence = append(evidence, "没有其他已安装软件属于同一发布者")
			add(Candidate{
				Kind: KindDirectory, Category: base.category,
				Name: "发布者数据目录残留: " + base.path, Path: base.path, SizeBytes: size,
				Confidence: ConfidenceGood, DefaultSelected: !blocked,
				Blocked: blocked, BlockedReason: blockedReason, Evidence: evidence,
			})
		}
	}

	s.scanShortcuts(app, installDir, add)
}

func (s *Scanner) evaluateDir(path, matchEvidence string, remaining []inventory.App) (bool, string, []string, int64) {
	evidence := []string{matchEvidence}
	blocked := false
	blockedReason := ""
	if bad, why := s.dangerousPath(path); bad {
		blocked, blockedReason = true, why
		evidence = append(evidence, "保护: "+why)
	} else if protected, why := pathProtectedByRemaining(path, remaining); protected {
		blocked, blockedReason = true, why
		evidence = append(evidence, "保护: "+why)
	}
	items, size := dirStats(path)
	evidence = append(evidence, "包含 "+itoa(items)+" 个文件/目录，约 "+humanSize(size))
	return blocked, blockedReason, evidence, size
}

func (s *Scanner) scanShortcuts(app inventory.App, installDir string, add func(Candidate)) {
	roots := []string{}
	if s.AppData != "" {
		roots = append(roots, filepath.Join(s.AppData, "Microsoft", "Windows", "Start Menu", "Programs"))
	}
	if s.ProgramData != "" {
		roots = append(roots, filepath.Join(s.ProgramData, "Microsoft", "Windows", "Start Menu", "Programs"))
	}
	if s.UserProfile != "" {
		roots = append(roots, filepath.Join(s.UserProfile, "Desktop"))
	}
	if s.Public != "" {
		roots = append(roots, filepath.Join(s.Public, "Desktop"))
	}
	exes := exeRefs(app)
	installLower := strings.ToLower(installDir)
	for _, root := range roots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		rootDepth := strings.Count(filepath.Clean(root), string(filepath.Separator))
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			depth := strings.Count(filepath.Clean(path), string(filepath.Separator))
			if d.IsDir() {
				if depth-rootDepth >= 4 {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(strings.ToLower(d.Name()), ".lnk") {
				return nil
			}
			raw, rerr := os.ReadFile(path)
			if rerr != nil {
				return nil
			}
			nameMatch := false
			for _, v := range appNameVariants(app.Name) {
				if nameMatches(strings.TrimSuffix(d.Name(), filepath.Ext(d.Name())), v) {
					nameMatch = true
					break
				}
			}
			// The folder containing the shortcut may also carry the app name.
			dirMatch := false
			for _, v := range appNameVariants(app.Name) {
				if nameMatches(filepath.Base(filepath.Dir(path)), v) {
					dirMatch = true
					break
				}
			}
			refMatch, strongRef := lnkReferencesApp(raw, installLower, exes)
			if !nameMatch && !dirMatch && !refMatch {
				return nil
			}
			evidence := []string{}
			confidence := ConfidenceGood
			switch {
			case strongRef:
				confidence = ConfidenceVeryGood
				evidence = append(evidence, "快捷方式内容指向已卸载软件的安装目录")
			case refMatch:
				confidence = ConfidenceVeryGood
				evidence = append(evidence, "快捷方式内容引用了已卸载软件的可执行文件")
			}
			if nameMatch {
				evidence = append(evidence, "快捷方式名称与应用匹配: "+d.Name())
			}
			if dirMatch {
				evidence = append(evidence, "所在文件夹与应用匹配: "+filepath.Base(filepath.Dir(path)))
			}
			info, _ := d.Info()
			var size int64
			if info != nil {
				size = info.Size()
			}
			add(Candidate{
				Kind: KindFile, Category: "shortcut",
				Name: "快捷方式残留: " + d.Name(), Path: path, SizeBytes: size,
				Confidence: confidence, DefaultSelected: true, Evidence: evidence,
			})
			return nil
		})
	}
}

func lnkReferencesApp(raw []byte, installLower string, exes []string) (bool, bool) {
	if len(raw) == 0 {
		return false, false
	}
	ascii := strings.ToLower(string(raw))
	// .lnk stores strings as ANSI and UTF-16LE. Convert the raw bytes as UTF-16LE
	// (ignoring odd length) so non-ASCII install paths can be matched too.
	wide := ""
	if len(raw) >= 2 {
		u16 := make([]uint16, 0, len(raw)/2)
		for i := 0; i+1 < len(raw); i += 2 {
			u16 = append(u16, uint16(raw[i])|uint16(raw[i+1])<<8)
		}
		wide = strings.ToLower(string(utf16.Decode(u16)))
	}
	contains := func(needle string) bool {
		if needle == "" {
			return false
		}
		return strings.Contains(ascii, needle) || strings.Contains(wide, needle)
	}
	if installLower != "" && len(installLower) > 3 && (contains(installLower) || contains(filepath.Base(installLower))) {
		return true, true
	}
	for _, exe := range exes {
		if contains(exe) {
			return true, false
		}
	}
	return false, false
}

func dirStats(path string) (int, int64) {
	count := 0
	var size int64
	rootDepth := strings.Count(filepath.Clean(path), string(filepath.Separator))
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if count > 5000 {
			return fs.SkipAll
		}
		if strings.Count(filepath.Clean(p), string(filepath.Separator))-rootDepth > 8 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			if info, ierr := d.Info(); ierr == nil {
				size += info.Size()
				count++
			}
		}
		return nil
	})
	return count, size
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	buf := [20]byte{}
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return itoa(int(n)) + " B"
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	units := "KMGTPE"
	value := float64(n) / float64(div)
	whole := int64(value)
	frac := int64((value - float64(whole)) * 10)
	if frac < 0 {
		frac = -frac
	}
	return itoa(int(whole)) + "." + itoa(int(frac)) + " " + string(units[exp]) + "B"
}

func truncateText(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
