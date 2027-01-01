package cleanup

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"unistore/internal/config"
)

func DefaultScanners() []Scanner {
	return []Scanner{
		&BuildCacheScanner{},
		&AIGenerationScanner{},
		&SystemDiskScanner{},
		&CustomRuleScanner{},
	}
}

var systemSkipDirs = map[string]bool{
	".git": true, ".hg": true, ".svn": true, "appdata": true, "windows": true,
	"program files": true, "program files (x86)": true, "programdata": true,
	"$recycle.bin": true, "system volume information": true, ".venv": true, "venv": true,
	".cache": true, ".idea": true, ".vs": true, ".vscode": true,
}

// ---------------------------------------------------------------------------
// Build cache scanner
// ---------------------------------------------------------------------------

type BuildCacheScanner struct{}

func (s *BuildCacheScanner) ID() string         { return "build-cache" }
func (s *BuildCacheScanner) Category() Category { return CategoryBuild }
func (s *BuildCacheScanner) Name() string       { return "构建缓存" }

func (s *BuildCacheScanner) Scan(ctx *ScanContext) ([]Item, []string) {
	var items []Item
	seen := map[string]bool{}
	for _, root := range ctx.Roots {
		WalkDirectories(root, 8, func(dir string, depth int) bool {
			name := filepath.Base(dir)
			if name == "." || name == dir {
				return false
			}
			lower := strings.ToLower(name)
			if systemSkipDirs[lower] {
				return true
			}
			defaultSelected, risk, reason, evidence, ok := matchBuildArtifact(dir, lower)
			if ok {
				key := strings.ToLower(dir)
				if !seen[key] {
					seen[key] = true
					items = append(items, CreateItem(ctx.Env, s.ID(), s.Category(), dir, defaultSelected, risk, reason, evidence, false))
				}
				return true
			}
			return lower == "node_modules"
		})
	}
	return items, nil
}

func matchBuildArtifact(dir, lowerName string) (bool, Risk, string, []string, bool) {
	parent := filepath.Dir(dir)
	emit := func(reason, evidence string) (bool, Risk, string, []string, bool) {
		return true, RiskLow, reason, []string{evidence, "可重建的构建/依赖缓存，默认勾选"}, true
	}
	switch lowerName {
	case "__pycache__":
		return emit("Python 字节码缓存（__pycache__），可自动重建", "目录名 __pycache__，由 Python 解释器生成")
	case ".pytest_cache", ".mypy_cache", ".ruff_cache":
		return emit("Python 工具缓存（"+lowerName+"），可自动重建", "目录 "+lowerName+" 是 Python 检查/测试工具缓存")
	case "node_modules":
		if existsFile(filepath.Join(parent, "package.json")) {
			return emit("Node.js 依赖目录（node_modules），可通过 npm/yarn/pnpm install 重新安装", "父目录存在 package.json")
		}
	case "target":
		if existsFile(filepath.Join(parent, "Cargo.toml")) {
			return emit("Rust 构建目录（target），可通过 cargo build 重新生成", "父目录存在 Cargo.toml")
		}
		if existsFile(filepath.Join(parent, "pom.xml")) {
			return emit("Maven 构建目录（target），可通过 mvn package 重新生成", "父目录存在 pom.xml")
		}
	case "bin", "obj":
		if hasGlobFile(parent, "*.csproj") || hasGlobFile(parent, "*.sln") || hasGlobFile(parent, "*.fsproj") || hasGlobFile(parent, "*.vbproj") {
			return emit(".NET 构建输出目录（"+lowerName+"），可通过 dotnet build 重新生成", "父目录存在 .NET 项目/解决方案文件")
		}
	case "cmakefiles":
		if existsFile(filepath.Join(parent, "CMakeCache.txt")) {
			return emit("CMake 中间构建目录（CMakeFiles），可重新配置生成", "父目录存在 CMakeCache.txt")
		}
	case "build":
		if existsFile(filepath.Join(dir, "CMakeCache.txt")) {
			return emit("CMake 构建目录（含 CMakeCache.txt），可重新配置生成", "目录内存在 CMakeCache.txt")
		}
	case ".gradle":
		if existsFile(filepath.Join(parent, "build.gradle")) || existsFile(filepath.Join(parent, "build.gradle.kts")) ||
			existsFile(filepath.Join(parent, "settings.gradle")) || existsFile(filepath.Join(parent, "settings.gradle.kts")) {
			return emit("Gradle 项目缓存（.gradle），可重新下载/生成", "父目录存在 Gradle 构建脚本")
		}
	default:
		if strings.HasPrefix(lowerName, "cmake-build-") && existsFile(filepath.Join(dir, "CMakeCache.txt")) {
			return emit("CMake 构建目录（含 CMakeCache.txt），可重新配置生成", "目录内存在 CMakeCache.txt")
		}
	}
	return false, "", "", nil, false
}

func existsFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func existsDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func hasGlobFile(dir, pattern string) bool {
	matches, err := filepath.Glob(filepath.Join(dir, pattern))
	return err == nil && len(matches) > 0
}

// ---------------------------------------------------------------------------
// AI generation directory scanner
// ---------------------------------------------------------------------------

type AIGenerationScanner struct{}

func (s *AIGenerationScanner) ID() string         { return "ai-generated" }
func (s *AIGenerationScanner) Category() Category { return CategoryAI }
func (s *AIGenerationScanner) Name() string       { return "AI 生成/绘图目录" }

func (s *AIGenerationScanner) Scan(ctx *ScanContext) ([]Item, []string) {
	var items []Item
	seen := map[string]bool{}
	for _, root := range ctx.Roots {
		WalkDirectories(root, 7, func(dir string, depth int) bool {
			name := filepath.Base(dir)
			if name == "." || name == dir {
				return false
			}
			lower := strings.ToLower(name)
			if systemSkipDirs[lower] || lower == "node_modules" {
				return true
			}
			add := func(sub, reason string) {
				candidate := filepath.Join(dir, sub)
				if !existsDir(candidate) {
					return
				}
				key := strings.ToLower(candidate)
				if seen[key] {
					return
				}
				seen[key] = true
				items = append(items, CreateItem(ctx.Env, s.ID(), s.Category(), candidate, false, RiskMedium, reason,
					[]string{"识别到 AI 应用目录：" + dir, "用户内容，默认不勾选，需在确认清单中显式选择"}, false))
			}
			isComfy := strings.Contains(lower, "comfyui") ||
				(existsDir(filepath.Join(dir, "custom_nodes")) && existsFile(filepath.Join(dir, "main.py")))
			if isComfy {
				add("output", "AI 生成输出目录（ComfyUI output）；可能是用户的生成作品，默认不勾选")
				add("temp", "AI 生成临时目录（ComfyUI temp）；可能含预览/中间结果，默认不勾选")
				add("outputs", "AI 生成输出目录（ComfyUI outputs）；可能是用户的生成作品，默认不勾选")
				return true
			}
			isSD := strings.Contains(lower, "stable-diffusion-webui") || strings.Contains(lower, "sd-webui") ||
				(existsFile(filepath.Join(dir, "launch.py")) && existsDir(filepath.Join(dir, "outputs")))
			if isSD {
				add("outputs", "AI 生成输出目录（Stable Diffusion WebUI outputs）；可能是用户的生成作品，默认不勾选")
				add("tmp", "AI 生成临时目录（Stable Diffusion WebUI tmp），默认不勾选")
				return true
			}
			return false
		})
	}
	return items, nil
}

// ---------------------------------------------------------------------------
// System / disk cleanup scanner
// ---------------------------------------------------------------------------

type SystemDiskScanner struct{}

func (s *SystemDiskScanner) ID() string         { return "system-disk" }
func (s *SystemDiskScanner) Category() Category { return CategorySystem }
func (s *SystemDiskScanner) Name() string       { return "系统/磁盘清理" }

func (s *SystemDiskScanner) Scan(ctx *ScanContext) ([]Item, []string) {
	var items []Item
	seen := map[string]bool{}
	env := ctx.Env
	cutoff := ctx.Cutoff()

	add := func(path string, defaultSelected bool, risk Risk, reason string, evidence []string, requiresElevation bool) {
		if !existsDir(path) && !existsFile(path) {
			return
		}
		normalized, err := NormalizePath(path)
		if err != nil {
			return
		}
		key := strings.ToLower(normalized)
		if seen[key] {
			return
		}
		seen[key] = true
		items = append(items, CreateItem(env, s.ID(), s.Category(), normalized, defaultSelected, risk, reason, evidence, requiresElevation))
	}

	addThumbnailCaches := func(localAppData string) {
		explorerDir := filepath.Join(localAppData, "Microsoft", "Windows", "Explorer")
		entries, err := os.ReadDir(explorerDir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := strings.ToLower(entry.Name())
			if strings.HasPrefix(name, "thumbcache_") || strings.HasPrefix(name, "iconcache_") {
				add(filepath.Join(explorerDir, entry.Name()), true, RiskLow,
					"资源管理器缩略图/图标缓存，可重建", []string{"Windows Explorer 缓存文件"}, false)
			}
		}
	}

	addChromiumCaches := func(userData, browser string) {
		entries, err := os.ReadDir(userData)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			profileName := entry.Name()
			if !strings.EqualFold(profileName, "Default") && !strings.HasPrefix(strings.ToLower(profileName), "profile ") {
				continue
			}
			profile := filepath.Join(userData, profileName)
			for _, cacheName := range []string{"Cache", "Code Cache", "GPUCache", filepath.Join("Service Worker", "CacheStorage")} {
				add(filepath.Join(profile, cacheName), true, RiskLow,
					browser+" 浏览器缓存（"+cacheName+"）；关闭浏览器后清理更完整",
					[]string{browser + " 用户配置 " + profileName + " 的缓存目录"}, false)
			}
		}
	}

	addFirefoxCache := func(profilesDir string) {
		entries, err := os.ReadDir(profilesDir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if entry.IsDir() {
				add(filepath.Join(profilesDir, entry.Name(), "cache2"), true, RiskLow,
					"Firefox 浏览器缓存（cache2）；关闭浏览器后清理更完整",
					[]string{"Firefox 配置目录缓存"}, false)
			}
		}
	}

	addChildrenOlderThan := func(directory string, requiresElevation bool, label string) {
		if directory == "" || !existsDir(directory) {
			return
		}
		entries, err := os.ReadDir(directory)
		if err != nil {
			return
		}
		if len(entries) > 5000 {
			entries = entries[:5000]
		}
		for _, entry := range entries {
			child := filepath.Join(directory, entry.Name())
			if isReparsePoint(child) {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			if info.ModTime().UTC().After(cutoff) {
				continue
			}
			add(child, true, RiskLow,
				label+" 中的过期项目（早于 "+itoa(ctx.MinAgeDays)+" 天未修改）",
				[]string{"位于 " + directory, "最后修改时间 " + info.ModTime().UTC().Format("2006-01-02 15:04") + " UTC"},
				requiresElevation)
		}
	}

	addChildrenOlderThan(env.Temp, false, "用户临时目录（TEMP）")
	if env.LocalAppData != "" {
		localTemp := filepath.Join(env.LocalAppData, "Temp")
		if !samePath(localTemp, env.Temp) {
			addChildrenOlderThan(localTemp, false, "用户临时目录（LocalAppData\\Temp）")
		}
		addChildrenOlderThan(filepath.Join(env.LocalAppData, "CrashDumps"), false, "崩溃转储目录")
		add(filepath.Join(env.LocalAppData, "Microsoft", "Windows", "INetCache"), true, RiskLow,
			"Internet 临时缓存（INetCache），可重新生成", []string{"系统缓存目录"}, false)
		addThumbnailCaches(env.LocalAppData)
		addChromiumCaches(filepath.Join(env.LocalAppData, "Google", "Chrome", "User Data"), "Chrome")
		addChromiumCaches(filepath.Join(env.LocalAppData, "Microsoft", "Edge", "User Data"), "Edge")
		addChromiumCaches(filepath.Join(env.LocalAppData, "BraveSoftware", "Brave-Browser", "User Data"), "Brave")
		addFirefoxCache(filepath.Join(env.LocalAppData, "Mozilla", "Firefox", "Profiles"))
	}

	addChildrenOlderThan(filepath.Join(env.WindowsDir, "Temp"), true, "Windows 临时目录")
	add(filepath.Join(env.WindowsDir, "SoftwareDistribution", "Download"), true, RiskLow,
		"Windows 更新下载缓存（SoftwareDistribution\\Download），可重新下载", []string{"系统更新缓存"}, true)
	add(filepath.Join(env.ProgramData, "Microsoft", "Windows", "WER", "ReportArchive"), true, RiskLow,
		"Windows 错误报告存档（WER\\ReportArchive）", []string{"系统错误报告"}, true)
	add(filepath.Join(env.ProgramData, "Microsoft", "Windows", "WER", "ReportQueue"), true, RiskLow,
		"Windows 错误报告队列（WER\\ReportQueue）", []string{"系统错误报告"}, true)

	return items, nil
}

func samePath(a, b string) bool {
	na, errA := NormalizePath(a)
	nb, errB := NormalizePath(b)
	return errA == nil && errB == nil && strings.EqualFold(na, nb)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// ---------------------------------------------------------------------------
// Custom rule scanner
// ---------------------------------------------------------------------------

type CustomRuleScanner struct{}

func (s *CustomRuleScanner) ID() string         { return "custom-rule" }
func (s *CustomRuleScanner) Category() Category { return CategoryCustom }
func (s *CustomRuleScanner) Name() string       { return "自定义规则" }

const maxMatchesPerRule = 500

func (s *CustomRuleScanner) Scan(ctx *ScanContext) ([]Item, []string) {
	var items []Item
	var errs []string
	seen := map[string]bool{}
	for _, rule := range ctx.Config.Rules {
		if !rule.Enabled || strings.TrimSpace(rule.Pattern) == "" {
			continue
		}
		expanded, err := ExpandPattern(rule.Pattern)
		if err != nil {
			errs = append(errs, "rule "+rule.ID+": "+err.Error())
			continue
		}
		ruleCutoff := time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
		if rule.MinAgeDays > 0 {
			ruleCutoff = ctx.Now.AddDate(0, 0, -rule.MinAgeDays)
		}
		matches := 0
		addCandidate := func(path string) {
			if matches >= maxMatchesPerRule {
				return
			}
			if isReparsePoint(path) {
				return
			}
			normalized, err := NormalizePath(path)
			if err != nil {
				return
			}
			key := strings.ToLower(normalized)
			if seen[key] {
				return
			}
			_, lastWrite, kind := Measure(normalized)
			if rule.MinAgeDays > 0 && lastWrite.After(ruleCutoff) {
				return
			}
			seen[key] = true
			matches++
			risk := RiskMedium
			if rule.DefaultSelected {
				risk = RiskLow
			}
			reason := rule.Reason
			if strings.TrimSpace(reason) == "" {
				reason = "自定义清理规则：" + rule.Name
			}
			kindText := "匹配到目录"
			if kind == KindFile {
				kindText = "匹配到文件"
			}
			defaultText := "默认不勾选，需用户显式选择"
			if rule.DefaultSelected {
				defaultText = "规则设置为默认勾选"
			}
			items = append(items, CreateItem(ctx.Env, s.ID(), s.Category(), normalized, rule.DefaultSelected, risk, reason,
				[]string{"规则“" + rule.Name + "”命中：" + rule.Pattern, kindText, defaultText}, false))
		}

		if !HasWildcard(expanded) {
			if existsDir(expanded) || existsFile(expanded) {
				addCandidate(expanded)
			}
			continue
		}
		root, err := FixedRoot(expanded)
		if err != nil || !existsDir(root) {
			continue
		}
		regex := GlobRegex(expanded)
		suffix := strings.TrimPrefix(expanded, root)
		wildcardSegments := len(strings.Split(strings.Trim(suffix, `\`), `\`))
		maxDepth := wildcardSegments + 1
		if strings.Contains(expanded, "**") {
			maxDepth = wildcardSegments + 6
		}
		if maxDepth > 12 {
			maxDepth = 12
		}
		WalkDirectories(root, maxDepth, func(dir string, depth int) bool {
			if matches >= maxMatchesPerRule {
				return true
			}
			if regex.MatchString(dir) {
				addCandidate(dir)
				return true
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				return false
			}
			for _, entry := range entries {
				if entry.IsDir() {
					continue
				}
				file := filepath.Join(dir, entry.Name())
				if regex.MatchString(file) {
					addCandidate(file)
					if matches >= maxMatchesPerRule {
						break
					}
				}
			}
			return false
		})
	}
	return items, errs
}

var _ = config.Rule{}
