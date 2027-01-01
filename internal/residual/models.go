// Package residual scans and removes files and registry entries left behind by
// an application after it has been uninstalled. It is shared by the uninstall
// flow (automatic post-uninstall cleanup), CLI, MCP and GUI.
package residual

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"time"
)

type Kind string

const (
	KindRegistryKey   Kind = "registry_key"
	KindRegistryValue Kind = "registry_value"
	KindFile          Kind = "file"
	KindDirectory     Kind = "directory"
)

type Confidence string

const (
	ConfidenceVeryGood     Confidence = "very_good"
	ConfidenceGood         Confidence = "good"
	ConfidenceQuestionable Confidence = "questionable"
	ConfidenceBad          Confidence = "bad"
)

// Candidate is one possible leftover of an uninstalled application. DefaultSelected
// means "safe to remove automatically as part of the uninstall flow"; Blocked means
// "never delete automatically, shown only for review".
type Candidate struct {
	ID                string     `json:"id"`
	Kind              Kind       `json:"kind"`
	Category          string     `json:"category"`
	Name              string     `json:"name"`
	Path              string     `json:"path,omitempty"`
	Hive              string     `json:"hive,omitempty"`
	KeyPath           string     `json:"keyPath,omitempty"`
	ValueName         string     `json:"valueName,omitempty"`
	RegistryPath      string     `json:"registryPath,omitempty"`
	ValueData         string     `json:"valueData,omitempty"`
	SizeBytes         int64      `json:"sizeBytes,omitempty"`
	Confidence        Confidence `json:"confidence"`
	DefaultSelected   bool       `json:"defaultSelected"`
	Blocked           bool       `json:"blocked"`
	BlockedReason     string     `json:"blockedReason,omitempty"`
	RequiresElevation bool       `json:"requiresElevation"`
	Evidence          []string   `json:"evidence"`
	AppName           string     `json:"appName,omitempty"`
	Target            string     `json:"target,omitempty"`
}

type ScanResult struct {
	GroupID    string      `json:"groupId"`
	AppID      string      `json:"appId,omitempty"`
	AppName    string      `json:"appName"`
	Publisher  string      `json:"publisher,omitempty"`
	ScannedUTC time.Time   `json:"scannedUtc"`
	Candidates []Candidate `json:"candidates"`
	Errors     []string    `json:"errors,omitempty"`
}

type ItemResult struct {
	CandidateID  string     `json:"candidateId"`
	Kind         Kind       `json:"kind"`
	Category     string     `json:"category"`
	Name         string     `json:"name"`
	RegistryPath string     `json:"registryPath,omitempty"`
	Path         string     `json:"path,omitempty"`
	Confidence   Confidence `json:"confidence"`
	Evidence     []string   `json:"evidence,omitempty"`
	Action       string     `json:"action"` // cleaned | planned | skipped | failed
	Message      string     `json:"message,omitempty"`
	BackupID     string     `json:"backupId,omitempty"`
	SizeBytes    int64      `json:"sizeBytes,omitempty"`
}

type CleanupResult struct {
	GroupID      string       `json:"groupId"`
	AppID        string       `json:"appId,omitempty"`
	AppName      string       `json:"appName"`
	AutoClean    bool         `json:"autoClean"`
	DryRun       bool         `json:"dryRun"`
	StartedUTC   time.Time    `json:"startedUtc"`
	CompletedUTC time.Time    `json:"completedUtc"`
	Scanned      int          `json:"scanned"`
	Cleaned      int          `json:"cleaned"`
	Skipped      int          `json:"skipped"`
	Failed       int          `json:"failed"`
	Items        []ItemResult `json:"items"`
}

func candidateID(parts ...string) string {
	h := sha1.New()
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
	}
	return "rc-" + hex.EncodeToString(h.Sum(nil)[:8])
}

func newGroupID() string {
	buf := make([]byte, 5)
	_, _ = rand.Read(buf)
	return "rg-" + hex.EncodeToString(buf)
}
