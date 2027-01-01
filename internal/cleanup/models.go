package cleanup

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"time"

	"unistore/internal/config"
)

type Category string

const (
	CategoryBuild  Category = "build"
	CategoryAI     Category = "ai"
	CategorySystem Category = "system"
	CategoryCustom Category = "custom"
)

func AllCategories() []Category {
	return []Category{CategoryBuild, CategoryAI, CategorySystem, CategoryCustom}
}

// NormalizeCategories parses CLI/MCP category names. Empty or "all" means all categories.
func NormalizeCategories(values []string) ([]Category, error) {
	if len(values) == 0 {
		return AllCategories(), nil
	}
	seen := map[Category]bool{}
	var out []Category
	for _, raw := range values {
		for _, part := range strings.Split(raw, ",") {
			name := strings.ToLower(strings.TrimSpace(part))
			if name == "" || name == "all" {
				return AllCategories(), nil
			}
			var cat Category
			switch name {
			case "build", "buildcache", "build-cache", "cache":
				cat = CategoryBuild
			case "ai", "ai-generated", "ai-generation", "aidir", "ai-dir":
				cat = CategoryAI
			case "system", "system-disk", "systemdisk", "disk":
				cat = CategorySystem
			case "custom", "rule", "rules":
				cat = CategoryCustom
			default:
				return nil, NewError("INVALID_ARGUMENT", "unknown cleanup category: "+raw)
			}
			if !seen[cat] {
				seen[cat] = true
				out = append(out, cat)
			}
		}
	}
	return out, nil
}

func ParseCategoryName(value string) (Category, bool) {
	cats, err := NormalizeCategories([]string{value})
	if err != nil || len(cats) != 1 {
		return "", false
	}
	return cats[0], true
}

// Error is a stable, machine-readable domain error shared by CLI and MCP.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Exit    int    `json:"-"`
}

func (e *Error) Error() string { return e.Message }

func NewError(code, message string) *Error {
	exit := 6
	switch code {
	case "INVALID_ARGUMENT", "UNKNOWN_OPTION", "MISSING_ARGUMENT":
		exit = 2
	case "NOT_FOUND", "UNKNOWN_TOOL":
		exit = 3
	case "ELEVATION_REQUIRED":
		exit = 4
	case "REJECTED", "PROTECTED":
		exit = 5
	case "VERIFICATION_FAILED":
		exit = 7
	}
	return &Error{Code: code, Message: message, Exit: exit}
}

type Risk string

const (
	RiskLow    Risk = "low"
	RiskMedium Risk = "medium"
	RiskHigh   Risk = "high"
)

type ItemKind string

const (
	KindDirectory ItemKind = "directory"
	KindFile      ItemKind = "file"
)

type DeleteMode string

const (
	ModeRecycle   DeleteMode = "recycle"
	ModePermanent DeleteMode = "permanent"
)

func ParseDeleteMode(raw string) (DeleteMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "recycle", "trash", "recyclebin":
		return ModeRecycle, nil
	case "permanent", "delete":
		return ModePermanent, nil
	}
	return "", NewError("INVALID_ARGUMENT", "delete mode must be recycle or permanent")
}

type Environment struct {
	UserProfile      string
	LocalAppData     string
	RoamingAppData   string
	Temp             string
	WindowsDir       string
	ProgramData      string
	ProgramFiles     string
	ProgramFilesX86  string
	SystemDrive      string
	IsElevated       bool
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func CurrentEnvironment() Environment {
	return Environment{
		UserProfile:     firstNonEmpty(os.Getenv("USERPROFILE")),
		LocalAppData:    firstNonEmpty(os.Getenv("LOCALAPPDATA")),
		RoamingAppData:  firstNonEmpty(os.Getenv("APPDATA")),
		Temp:            firstNonEmpty(os.Getenv("TEMP"), os.TempDir()),
		WindowsDir:      firstNonEmpty(os.Getenv("WINDIR"), os.Getenv("SystemRoot"), `C:\Windows`),
		ProgramData:     firstNonEmpty(os.Getenv("ProgramData"), `C:\ProgramData`),
		ProgramFiles:    firstNonEmpty(os.Getenv("ProgramFiles"), `C:\Program Files`),
		ProgramFilesX86: firstNonEmpty(os.Getenv("ProgramFiles(x86)"), `C:\Program Files (x86)`),
		SystemDrive:     firstNonEmpty(os.Getenv("SystemDrive"), "C:"),
		IsElevated:      isElevated(),
	}
}

type Item struct {
	ID                string     `json:"id"`
	Category          Category   `json:"category"`
	ScannerID         string     `json:"scannerId"`
	Name              string     `json:"name"`
	Path              string     `json:"path"`
	Kind              ItemKind   `json:"kind"`
	SizeBytes         int64      `json:"sizeBytes"`
	LastWriteUTC      time.Time  `json:"lastWriteUtc"`
	DefaultSelected   bool       `json:"defaultSelected"`
	Risk              Risk       `json:"risk"`
	Reason            string     `json:"reason"`
	Evidence          []string   `json:"evidence,omitempty"`
	RequiresElevation bool       `json:"requiresElevation,omitempty"`
	Selectable        bool       `json:"selectable"`
	BlockedReason     string     `json:"blockedReason,omitempty"`
}

type ScanRequest struct {
	Categories []string `json:"categories,omitempty"`
	Roots      []string `json:"roots,omitempty"`
	MinAgeDays *int     `json:"minAgeDays,omitempty"`
}

type ScanResult struct {
	ScanID               string     `json:"scanId"`
	CreatedUTC           time.Time  `json:"createdUtc"`
	Roots                []string   `json:"roots"`
	MinAgeDays           int        `json:"minAgeDays"`
	Categories           []Category `json:"categories"`
	Items                []Item     `json:"items"`
	TotalItems           int        `json:"totalItems"`
	TotalBytes           int64      `json:"totalBytes"`
	SelectableCount      int        `json:"selectableCount"`
	SelectableBytes      int64      `json:"selectableBytes"`
	DefaultSelectedCount int        `json:"defaultSelectedCount"`
	DefaultSelectedBytes int64      `json:"defaultSelectedBytes"`
	Errors               []string   `json:"errors,omitempty"`
}

type ItemResult struct {
	ID      string `json:"id"`
	Path    string `json:"path"`
	Name    string `json:"name"`
	Success bool   `json:"success"`
	Status  string `json:"status"`
	Size    int64  `json:"sizeBytes"`
	Message string `json:"message,omitempty"`
}

type ExecutionResult struct {
	ScanID       string       `json:"scanId"`
	Mode         DeleteMode   `json:"mode"`
	StartedUTC   time.Time    `json:"startedUtc"`
	CompletedUTC time.Time    `json:"completedUtc"`
	Succeeded    int          `json:"succeeded"`
	Failed       int          `json:"failed"`
	Skipped      int          `json:"skipped"`
	FreedBytes   int64        `json:"freedBytes"`
	Items        []ItemResult `json:"items"`
}

type RunResult struct {
	Scan      ScanResult      `json:"scan"`
	Execution ExecutionResult `json:"execution"`
}

type CategoryInfo struct {
	Category                   Category `json:"category"`
	Name                       string   `json:"name"`
	Description                string   `json:"description"`
	DefaultSelected            bool     `json:"defaultSelected"`
	RequiresElevationPossible  bool     `json:"requiresElevationPossible"`
}

type ScanContext struct {
	Categories []Category
	Roots      []string
	MinAgeDays int
	Now        time.Time
	Config     config.Config
	Env        Environment
}

func (c *ScanContext) Cutoff() time.Time {
	if c.MinAgeDays <= 0 {
		return time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
	}
	return c.Now.AddDate(0, 0, -c.MinAgeDays)
}

type Scanner interface {
	ID() string
	Category() Category
	Name() string
	Scan(ctx *ScanContext) ([]Item, []string)
}

func itemID(category Category, scannerID, path string) string {
	normalized := strings.ToUpper(strings.TrimRight(filepath.Clean(path), `\/`))
	sum := sha256.Sum256([]byte(string(category) + "|" + scannerID + "|" + normalized))
	return "ci-" + hex.EncodeToString(sum[:8])
}

func newScanID(now time.Time) string {
	buf := make([]byte, 4)
	_, _ = rand.Read(buf)
	return "cs-" + now.UTC().Format("20060102150405") + "-" + hex.EncodeToString(buf)
}

func newRuleID() string {
	buf := make([]byte, 5)
	_, _ = rand.Read(buf)
	return "cr-" + hex.EncodeToString(buf)
}
