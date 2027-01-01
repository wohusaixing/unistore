package inventory

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sys/windows/registry"
)

type App struct {
	ID                   string `json:"id"`
	Name                 string `json:"name"`
	Version              string `json:"version,omitempty"`
	Publisher            string `json:"publisher,omitempty"`
	InstallLocation      string `json:"installLocation,omitempty"`
	UninstallString      string `json:"uninstallString,omitempty"`
	QuietUninstallString string `json:"quietUninstallString,omitempty"`
	DisplayIcon          string `json:"displayIcon,omitempty"`
	InstallDate          string `json:"installDate,omitempty"`
	RegistryKey          string `json:"registryKey"`
	Scope                string `json:"scope"`
	Architecture         string `json:"architecture"`
	EstimatedSizeKB      uint64 `json:"estimatedSizeKb,omitempty"`
	CanUninstall         bool   `json:"canUninstall"`
	Source               string `json:"source,omitempty"`   // winget | github | official | custom | registry
	SourceID             string `json:"sourceId,omitempty"` // winget package ID, GitHub repo, or official manifest ID
}

type keySpec struct {
	root  registry.Key
	path  string
	scope string
	arch  string
	view  uint32
}

// List enumerates installed programs from the standard Windows Uninstall registry keys.
func List() ([]App, error) {
	specs := []keySpec{
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`, "machine", "64", registry.WOW64_64KEY},
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`, "machine", "32", registry.WOW64_32KEY},
		{registry.CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`, "user", "64", registry.WOW64_64KEY},
		{registry.CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`, "user", "32", registry.WOW64_32KEY},
	}
	var apps []App
	seen := map[string]bool{}
	for _, spec := range specs {
		found := readSpec(spec)
		for _, app := range found {
			if app.Name == "" {
				continue
			}
			key := strings.ToLower(app.Scope + "|" + app.Architecture + "|" + app.RegistryKey)
			if seen[key] {
				continue
			}
			seen[key] = true
			app.ID = stableID(app.Scope, app.Architecture, app.RegistryKey)
			apps = append(apps, app)
		}
	}
	sort.SliceStable(apps, func(i, j int) bool {
		a, b := strings.ToLower(apps[i].Name), strings.ToLower(apps[j].Name)
		if a == b {
			return apps[i].Version < apps[j].Version
		}
		return a < b
	})
	return apps, nil
}

func readSpec(spec keySpec) []App {
	key, err := registry.OpenKey(spec.root, spec.path, registry.READ|spec.view)
	if err != nil {
		return nil
	}
	defer key.Close()
	names, err := key.ReadSubKeyNames(-1)
	if err != nil {
		return nil
	}
	var apps []App
	for _, name := range names {
		sub, err := registry.OpenKey(spec.root, spec.path+`\`+name, registry.READ|spec.view)
		if err != nil {
			continue
		}
		app := readApp(sub, name, spec)
		sub.Close()
		if app != nil {
			apps = append(apps, *app)
		}
	}
	return apps
}

func readApp(key registry.Key, subName string, spec keySpec) *App {
	name, _, _ := key.GetStringValue("DisplayName")
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	if system, _, err := key.GetIntegerValue("SystemComponent"); err == nil && system == 1 {
		return nil
	}
	releaseType, _, _ := key.GetStringValue("ReleaseType")
	if lower := strings.ToLower(strings.TrimSpace(releaseType)); lower == "update" || lower == "hotfix" || lower == "security update" {
		return nil
	}
	parent, _, _ := key.GetStringValue("ParentKeyName")
	if strings.TrimSpace(parent) != "" {
		return nil
	}
	app := &App{
		Name:         name,
		RegistryKey:  spec.path + `\` + subName,
		Scope:        spec.scope,
		Architecture: spec.arch,
	}
	app.Version, _, _ = key.GetStringValue("DisplayVersion")
	app.Publisher, _, _ = key.GetStringValue("Publisher")
	app.InstallLocation, _, _ = key.GetStringValue("InstallLocation")
	app.UninstallString, _, _ = key.GetStringValue("UninstallString")
	app.QuietUninstallString, _, _ = key.GetStringValue("QuietUninstallString")
	app.DisplayIcon, _, _ = key.GetStringValue("DisplayIcon")
	app.InstallDate, _, _ = key.GetStringValue("InstallDate")
	if size, _, err := key.GetIntegerValue("EstimatedSize"); err == nil {
		app.EstimatedSizeKB = uint64(size)
	}
	app.UninstallString = strings.TrimSpace(app.UninstallString)
	app.QuietUninstallString = strings.TrimSpace(app.QuietUninstallString)
	app.CanUninstall = app.UninstallString != "" || app.QuietUninstallString != ""
	return app
}

func stableID(scope, arch, registryKey string) string {
	sum := sha1.Sum([]byte(strings.ToLower(scope + "|" + arch + "|" + registryKey)))
	return "app-" + hex.EncodeToString(sum[:8])
}

// Find returns the app with the given id.
func Find(apps []App, id string) (App, bool) {
	for _, app := range apps {
		if strings.EqualFold(app.ID, id) {
			return app, true
		}
	}
	return App{}, false
}

// FindByName returns the first app whose display name matches exactly (case-insensitive).
func FindByName(apps []App, name string) (App, bool) {
	name = strings.TrimSpace(name)
	for _, app := range apps {
		if strings.EqualFold(strings.TrimSpace(app.Name), name) {
			return app, true
		}
	}
	return App{}, false
}

// FindByWingetName matches a registry entry to a winget package by exact display name.
func FindByWingetName(apps []App, name string) (App, bool) {
	return FindByName(apps, name)
}

// MatchWingetRow maps a winget package to an installed registry app by exact display name.
func MatchWingetRow(apps []App, wingetName string) (App, bool) {
	return FindByName(apps, wingetName)
}

// SizeBytes returns the estimated size from the registry, if present.
func (a App) SizeBytes() int64 {
	if a.EstimatedSizeKB == 0 {
		return 0
	}
	return int64(a.EstimatedSizeKB) * 1024
}

// FormatDescription is a compact one-line summary used by CLI/MCP.
func (a App) FormatDescription() string {
	parts := []string{a.Name}
	if a.Version != "" {
		parts = append(parts, a.Version)
	}
	if a.Publisher != "" {
		parts = append(parts, a.Publisher)
	}
	return strings.Join(parts, " | ")
}

// SourceMark describes an installed program known to one of UniStore's sources.
// DisplayName matches the registry DisplayName exactly (case-insensitive),
// DetectName is a regex over it, and InstallDir matches the install location or
// a directory under it.
type SourceMark struct {
	Kind        string // github | custom | official | winget
	SourceID    string // repo, manifest ID, or winget package ID
	DisplayName string
	InstallDir  string
	DetectName  string
}

type compiledSourceMark struct {
	mark SourceMark
	re   *regexp.Regexp
}

func sourcePriority(kind string) int {
	switch kind {
	case "github":
		return 4
	case "custom":
		return 3
	case "official":
		return 2
	case "winget":
		return 1
	default:
		return 0
	}
}

func normalizeDir(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	return strings.ToLower(filepath.Clean(p))
}

func dirsOverlap(a, b string) bool {
	a, b = normalizeDir(a), normalizeDir(b)
	if a == "" || b == "" {
		return false
	}
	sep := string(filepath.Separator)
	return a == b || strings.HasPrefix(a, b+sep) || strings.HasPrefix(b, a+sep)
}

func (m compiledSourceMark) matches(app App) bool {
	if m.mark.InstallDir != "" && dirsOverlap(app.InstallLocation, m.mark.InstallDir) {
		return true
	}
	if m.mark.DisplayName != "" && strings.EqualFold(strings.TrimSpace(app.Name), strings.TrimSpace(m.mark.DisplayName)) {
		return true
	}
	return m.re != nil && m.re.MatchString(app.Name)
}

// MarkSources copies apps and attributes each to the highest-priority matching
// source: GitHub Releases > custom official manifest > built-in official
// manifest > winget. Apps with no matching mark keep Source empty (registry).
func MarkSources(apps []App, marks []SourceMark) []App {
	compiled := make([]compiledSourceMark, 0, len(marks))
	for _, mark := range marks {
		cm := compiledSourceMark{mark: mark}
		if strings.TrimSpace(mark.DetectName) != "" {
			if re, err := regexp.Compile(mark.DetectName); err == nil {
				cm.re = re
			}
		}
		if cm.re != nil || mark.InstallDir != "" || strings.TrimSpace(mark.DisplayName) != "" {
			compiled = append(compiled, cm)
		}
	}
	out := make([]App, len(apps))
	copy(out, apps)
	for i := range out {
		bestPriority := sourcePriority(out[i].Source)
		for _, cm := range compiled {
			p := sourcePriority(cm.mark.Kind)
			if p <= bestPriority || !cm.matches(out[i]) {
				continue
			}
			out[i].Source = cm.mark.Kind
			out[i].SourceID = cm.mark.SourceID
			bestPriority = p
		}
	}
	return out
}

var _ = fmt.Sprintf
var _ = strconv.Itoa
