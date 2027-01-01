package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// DataDir returns the per-user data directory. UNISTORE_DATA_DIR overrides it.
func DataDir() string {
	if explicit := strings.TrimSpace(os.Getenv("UNISTORE_DATA_DIR")); explicit != "" {
		return filepath.Clean(explicit)
	}
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		if home, err := os.UserHomeDir(); err == nil {
			base = filepath.Join(home, "AppData", "Local")
		}
	}
	return filepath.Join(base, "BC-UniStore")
}

type Paths struct {
	Root               string
	ConfigFile         string
	AuditFile          string
	ScansDir           string
	ResultsDir         string
	RegistryScansDir   string
	RegistryBackupsDir string
}

func DefaultPaths() Paths {
	return PathsForRoot(DataDir())
}

// PathsForRoot builds all data paths under one root; used by the user process and the privileged service.
func PathsForRoot(root string) Paths {
	return Paths{
		Root:               root,
		ConfigFile:         filepath.Join(root, "cleanup", "config.json"),
		AuditFile:          filepath.Join(root, "audit", "events.jsonl"),
		ScansDir:           filepath.Join(root, "cleanup", "scans"),
		ResultsDir:         filepath.Join(root, "cleanup", "results"),
		RegistryScansDir:   filepath.Join(root, "registry", "scans"),
		RegistryBackupsDir: filepath.Join(root, "registry", "backups"),
	}
}

// ServicePaths is the privileged service's private data root under ProgramData.
func ServicePaths() Paths {
	programData := strings.TrimSpace(os.Getenv("ProgramData"))
	if programData == "" {
		programData = `C:\ProgramData`
	}
	return PathsForRoot(filepath.Join(programData, "BC-UniStore", "service"))
}

func (p Paths) EnsureCreated() error {
	for _, dir := range []string{p.Root, filepath.Dir(p.ConfigFile), filepath.Dir(p.AuditFile), p.ScansDir, p.ResultsDir, p.RegistryScansDir, p.RegistryBackupsDir} {
		if strings.TrimSpace(dir) == "" || dir == "." {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func (p Paths) ScanFile(scanID string) string {
	return filepath.Join(p.ScansDir, scanID+".json")
}

func (p Paths) ResultFile(scanID string) string {
	return filepath.Join(p.ResultsDir, scanID+".json")
}

func (p Paths) RegistryScanFile(scanID string) string {
	return filepath.Join(p.RegistryScansDir, scanID+".json")
}

func (p Paths) RegistryBackupFile(backupID string) string {
	return filepath.Join(p.RegistryBackupsDir, backupID+".json")
}

// Rule is a user-defined cleanup rule.
type Rule struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Pattern         string `json:"pattern"`
	MinAgeDays      int    `json:"minAgeDays"`
	DefaultSelected bool   `json:"defaultSelected"`
	Enabled         bool   `json:"enabled"`
	Reason          string `json:"reason,omitempty"`
}

type Config struct {
	ScanRoots          []string `json:"scanRoots,omitempty"`
	Rules              []Rule   `json:"rules,omitempty"`
	DefaultMinAgeDays  int      `json:"defaultMinAgeDays"`
	ElevatedServiceURL string   `json:"elevatedServiceUrl,omitempty"`
}

func Default() Config {
	return Config{DefaultMinAgeDays: 3}
}

func Load(p Paths) (Config, error) {
	raw, err := os.ReadFile(p.ConfigFile)
	if errors.Is(err, os.ErrNotExist) {
		cfg := Default()
		return cfg, nil
	}
	if err != nil {
		return Config{}, err
	}
	cfg := Default()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, err
	}
	if cfg.DefaultMinAgeDays < 0 {
		cfg.DefaultMinAgeDays = 0
	}
	return cfg, nil
}

func Save(p Paths, cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(p.ConfigFile), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := p.ConfigFile + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p.ConfigFile)
}
