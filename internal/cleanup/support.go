package cleanup

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// expandEnv expands %NAME% variables (Windows style) and leaves unknown names empty.
var envPercent = regexp.MustCompile(`%([^%]+)%`)

func ExpandEnv(value string) string {
	value = os.ExpandEnv(value)
	return envPercent.ReplaceAllStringFunc(value, func(m string) string {
		name := m[1 : len(m)-1]
		return os.Getenv(name)
	})
}

// NormalizePath expands environment variables and returns a clean absolute path without trailing separators (except roots).
func NormalizePath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", NewError("INVALID_ARGUMENT", "path must not be empty")
	}
	expanded := ExpandEnv(strings.Trim(strings.TrimSpace(path), `"`))
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", NewError("INVALID_ARGUMENT", "invalid path: "+path)
	}
	cleaned := filepath.Clean(abs)
	vol := filepath.VolumeName(cleaned)
	rest := strings.TrimPrefix(cleaned, vol)
	if rest == `\` || rest == "" {
		if rest == "" {
			return vol + `\`, nil
		}
		return cleaned, nil
	}
	return vol + strings.TrimRight(rest, `\`), nil
}

// ProtectedPaths lists system locations that can never be deleted (including ancestors).
func ProtectedPaths(env Environment) []string {
	var paths []string
	seen := map[string]bool{}
	add := func(v string) {
		if strings.TrimSpace(v) == "" {
			return
		}
		n, err := NormalizePath(v)
		if err != nil || seen[strings.ToLower(n)] {
			return
		}
		seen[strings.ToLower(n)] = true
		paths = append(paths, n)
	}
	add(env.WindowsDir)
	add(env.ProgramFiles)
	add(env.ProgramFilesX86)
	add(env.ProgramData)
	add(env.UserProfile)
	add(env.LocalAppData)
	add(env.RoamingAppData)
	if strings.TrimSpace(env.SystemDrive) != "" {
		add(env.SystemDrive + `\`)
	}
	if strings.TrimSpace(env.UserProfile) != "" {
		add(filepath.Dir(strings.TrimRight(env.UserProfile, `\/`)))
	}
	// All ready drive roots.
	for _, letter := range "ABCDEFGHIJKLMNOPQRSTUVWXYZ" {
		root := string(letter) + `:\`
		if _, err := os.Stat(root); err == nil {
			add(root)
		}
	}
	return paths
}

func IsHardProtected(path string, env Environment) (bool, string) {
	normalized, err := NormalizePath(path)
	if err != nil {
		return true, err.Error()
	}
	lower := strings.ToLower(normalized)
	for _, protected := range ProtectedPaths(env) {
		plower := strings.ToLower(protected)
		if lower == plower {
			return true, "受保护位置：" + protected
		}
		prefix := plower
		if !strings.HasSuffix(prefix, `\`) {
			prefix += `\`
		}
		// The target is an ancestor of a protected location.
		if strings.HasPrefix(prefix, lower+`\`) || strings.HasPrefix(plower, lower+`\`) {
			return true, "该目录包含受保护位置：" + protected
		}
	}
	return false, ""
}

// Measure returns (size, last write UTC, kind) for an existing path, skipping reparse points.
func Measure(path string) (int64, time.Time, ItemKind) {
	if info, err := os.Lstat(path); err == nil {
		if info.IsDir() {
			var total int64
			stack := []string{path}
			for len(stack) > 0 {
				dir := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				entries, err := os.ReadDir(dir)
				if err != nil {
					continue
				}
				for _, entry := range entries {
					child := filepath.Join(dir, entry.Name())
					if isReparsePoint(child) {
						continue
					}
					if entry.IsDir() {
						stack = append(stack, child)
						continue
					}
					if fi, err := entry.Info(); err == nil {
						total += fi.Size()
					}
				}
			}
			last := info.ModTime().UTC()
			return total, last, KindDirectory
		}
		return info.Size(), info.ModTime().UTC(), KindFile
	}
	return 0, time.Time{}, KindFile
}

func CreateItem(env Environment, scannerID string, category Category, path string, defaultSelected bool, risk Risk, reason string, evidence []string, requiresElevation bool) Item {
	normalized, err := NormalizePath(path)
	if err != nil {
		normalized = path
	}
	size, lastWrite, kind := Measure(normalized)
	item := Item{
		ID:                itemID(category, scannerID, normalized),
		Category:          category,
		ScannerID:         scannerID,
		Name:              filepath.Base(normalized),
		Path:              normalized,
		Kind:              kind,
		SizeBytes:         size,
		LastWriteUTC:      lastWrite,
		DefaultSelected:   defaultSelected,
		Risk:              risk,
		Reason:            reason,
		Evidence:          evidence,
		RequiresElevation: requiresElevation,
		Selectable:        true,
	}
	if item.Name == "." || item.Name == normalized {
		item.Name = normalized
	}
	if protected, why := IsHardProtected(normalized, env); protected {
		item.Selectable = false
		item.BlockedReason = why
		item.DefaultSelected = false
	} else if isReparsePoint(normalized) {
		item.Selectable = false
		item.BlockedReason = "重解析点/符号链接不会作为清理目标"
		item.DefaultSelected = false
	} else if requiresElevation && !env.IsElevated {
		item.Selectable = false
		item.BlockedReason = "需要管理员权限（可通过一次性授权服务执行）"
		item.DefaultSelected = false
	}
	return item
}

// WalkDirectories traverses directories depth-first. Returning true from visit prunes children.
func WalkDirectories(root string, maxDepth int, visit func(dir string, depth int) bool) {
	if info, err := os.Lstat(root); err != nil || !info.IsDir() || isReparsePoint(root) {
		return
	}
	type frame struct {
		path  string
		depth int
	}
	stack := []frame{{root, 0}}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if isReparsePoint(cur.path) {
			continue
		}
		if visit(cur.path, cur.depth) || cur.depth >= maxDepth {
			continue
		}
		entries, err := os.ReadDir(cur.path)
		if err != nil {
			continue
		}
		for i := len(entries) - 1; i >= 0; i-- {
			entry := entries[i]
			if !entry.IsDir() {
				continue
			}
			child := filepath.Join(cur.path, entry.Name())
			if isReparsePoint(child) {
				continue
			}
			stack = append(stack, frame{child, cur.depth + 1})
		}
	}
}

func HasWildcard(pattern string) bool {
	return strings.ContainsAny(pattern, "*?")
}

// ExpandPattern expands environment variables and normalizes the fixed prefix of a wildcard pattern.
func ExpandPattern(pattern string) (string, error) {
	expanded := strings.ReplaceAll(ExpandEnv(strings.Trim(strings.TrimSpace(pattern), `"`)), "/", `\`)
	if !HasWildcard(expanded) {
		return NormalizePath(expanded)
	}
	cut := strings.IndexAny(expanded, "*?")
	prefixEnd := strings.LastIndex(expanded[:cut], `\`)
	if prefixEnd < 0 {
		return "", NewError("INVALID_ARGUMENT", "rule pattern must be rooted: "+pattern)
	}
	prefix := expanded[:prefixEnd]
	if prefix == "" || (len(prefix) == 2 && prefix[1] == ':') {
		prefix += `\`
	}
	normalizedPrefix, err := NormalizePath(prefix)
	if err != nil {
		return "", err
	}
	suffix := strings.TrimRight(expanded[prefixEnd:], `\`)
	return strings.TrimRight(normalizedPrefix, `\`) + suffix, nil
}

// FixedRoot returns the deepest non-wildcard directory prefix of an expanded pattern.
func FixedRoot(expanded string) (string, error) {
	if !HasWildcard(expanded) {
		return filepath.Dir(expanded), nil
	}
	cut := strings.IndexAny(expanded, "*?")
	prefixEnd := strings.LastIndex(expanded[:cut], `\`)
	if prefixEnd < 0 {
		return "", NewError("INVALID_ARGUMENT", "rule pattern must be rooted: "+expanded)
	}
	prefix := expanded[:prefixEnd]
	if prefix == "" || (len(prefix) == 2 && prefix[1] == ':') {
		prefix += `\`
	}
	return NormalizePath(prefix)
}

// GlobRegex converts a normalized glob pattern to an anchored case-insensitive regexp.
func GlobRegex(normalizedPattern string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString("(?i)^")
	for i := 0; i < len(normalizedPattern); i++ {
		c := normalizedPattern[i]
		switch c {
		case '*':
			if i+1 < len(normalizedPattern) && normalizedPattern[i+1] == '*' {
				b.WriteString(".*")
				i++
			} else {
				b.WriteString(`[^\\]*`)
			}
		case '?':
			b.WriteString(`[^\\]`)
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

func lastWriteOf(path string) time.Time {
	if info, err := os.Lstat(path); err == nil {
		return info.ModTime().UTC()
	}
	return time.Time{}
}
