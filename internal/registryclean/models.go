package registryclean

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"time"
)

type Kind string

const (
	KindStartupValue    Kind = "startup"
	KindOrphanUninstall Kind = "orphan-uninstall"
)

type Candidate struct {
	ID                string   `json:"id"`
	Kind              Kind     `json:"kind"`
	Name              string   `json:"name"`
	Description       string   `json:"description"`
	Hive              string   `json:"hive"`
	KeyPath           string   `json:"keyPath"`
	ValueName         string   `json:"valueName,omitempty"`
	Architecture      string   `json:"architecture"`
	RegistryPath      string   `json:"registryPath"`
	RequiresElevation bool     `json:"requiresElevation"`
	Selectable        bool     `json:"selectable"`
	BlockedReason     string   `json:"blockedReason,omitempty"`
	DefaultSelected   bool     `json:"defaultSelected"`
	Evidence          []string `json:"evidence,omitempty"`
}

type ScanRequest struct {
	Categories []string `json:"categories,omitempty"` // startup | uninstall | all
}

type ScanResult struct {
	ScanID     string      `json:"scanId"`
	CreatedUTC time.Time   `json:"createdUtc"`
	Candidates []Candidate `json:"candidates"`
	Errors     []string    `json:"errors,omitempty"`
}

type ItemResult struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Success bool   `json:"success"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
	Backup  string `json:"backupId,omitempty"`
}

type ExecutionResult struct {
	ScanID       string       `json:"scanId"`
	StartedUTC   time.Time    `json:"startedUtc"`
	CompletedUTC time.Time    `json:"completedUtc"`
	Succeeded    int          `json:"succeeded"`
	Failed       int          `json:"failed"`
	Skipped      int          `json:"skipped"`
	Items        []ItemResult `json:"items"`
}

type BackupInfo struct {
	ID          string    `json:"id"`
	CandidateID string    `json:"candidateId"`
	Kind        Kind      `json:"kind"`
	Name        string    `json:"name"`
	Hive        string    `json:"hive"`
	KeyPath     string    `json:"keyPath"`
	ValueName   string    `json:"valueName,omitempty"`
	CreatedUTC  time.Time `json:"createdUtc"`
}

func candidateID(hive, keyPath, valueName string, kind Kind) string {
	sum := sha1.Sum([]byte(hive + "|" + keyPath + "|" + valueName + "|" + string(kind)))
	return "ri-" + hex.EncodeToString(sum[:8])
}

func newID(prefix string) string {
	buf := make([]byte, 5)
	_, _ = rand.Read(buf)
	return prefix + "-" + hex.EncodeToString(buf)
}

func parseCategories(values []string) map[Kind]bool {
	out := map[Kind]bool{}
	if len(values) == 0 {
		out[KindStartupValue] = true
		out[KindOrphanUninstall] = true
		return out
	}
	for _, value := range values {
		switch value {
		case "all", "":
			out[KindStartupValue] = true
			out[KindOrphanUninstall] = true
		case "startup", "run":
			out[KindStartupValue] = true
		case "uninstall", "orphan", "orphan-uninstall":
			out[KindOrphanUninstall] = true
		}
	}
	return out
}
