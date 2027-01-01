package privileged

import (
	"encoding/json"
	"fmt"
)

const (
	ServiceName = "UniStorePrivileged"
	PipeName    = `\\.\pipe\UniStorePrivileged`
	Version     = "0.1.0"
)

type Request struct {
	Action  string          `json:"action"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Response struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error *Error          `json:"error,omitempty"`
}

type PingResult struct {
	Service  string `json:"service"`
	Elevated bool   `json:"elevated"`
	User     string `json:"user,omitempty"`
	PID      int    `json:"pid"`
	Version  string `json:"version"`
}

type RegistryScanRequest struct {
	Categories []string `json:"categories,omitempty"`
}

type RegistryExecuteRequest struct {
	ScanID  string   `json:"scanId"`
	ItemIDs []string `json:"itemIds"`
}

type RegistryRestoreRequest struct {
	BackupID string `json:"backupId"`
}

// ResidualRegistryDeleteRequest removes one leftover registry key tree or one
// leftover value (all value types backed up) through the privileged service.
type ResidualRegistryDeleteRequest struct {
	Hive      string `json:"hive"` // HKCU | HKLM
	KeyPath   string `json:"keyPath"`
	Kind      string `json:"kind"` // key | value
	ValueName string `json:"valueName,omitempty"`
}

type ResidualRegistryDeleteResult struct {
	BackupID  string `json:"backupId"`
	Hive      string `json:"hive"`
	KeyPath   string `json:"keyPath"`
	Kind      string `json:"kind"`
	ValueName string `json:"valueName,omitempty"`
}

type CleanupScanRequest struct {
	MinAgeDays *int `json:"minAgeDays,omitempty"`
}

type CleanupExecuteRequest struct {
	ScanID  string   `json:"scanId"`
	ItemIDs []string `json:"itemIds"`
	Mode    string   `json:"mode"`
}

type Status struct {
	Running  bool   `json:"running"`
	Elevated bool   `json:"elevated"`
	User     string `json:"user,omitempty"`
	Version  string `json:"version,omitempty"`
	Pipe     string `json:"pipe,omitempty"`
	Message  string `json:"message,omitempty"`
}

type ServiceError struct {
	Code    string
	Message string
}

func (e *ServiceError) Error() string { return e.Message }

func responseError(resp Response) error {
	if resp.OK {
		return nil
	}
	if resp.Error == nil {
		return fmt.Errorf("服务返回未知错误")
	}
	return &ServiceError{Code: resp.Error.Code, Message: resp.Error.Message}
}
