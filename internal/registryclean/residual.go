package registryclean

import (
	"fmt"
	"strings"
)

// normalizeHive accepts HKCU/HKLM and their long names, returning the short form.
func normalizeHive(hive string) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(hive)) {
	case "HKCU", "HKEY_CURRENT_USER":
		return "HKCU", true
	case "HKLM", "HKEY_LOCAL_MACHINE":
		return "HKLM", true
	}
	return "", false
}

// BackupAndDeleteValue backs up a single registry value with its original type and
// data, deletes it, and verifies it is gone. It is used by the post-uninstall
// residual cleaner, which must be able to restore anything it removes.
func (s *Service) BackupAndDeleteValue(hive, keyPath, valueName string) (string, error) {
	h, ok := normalizeHive(hive)
	keyPath = strings.Trim(strings.TrimSpace(keyPath), `\`)
	if !ok || keyPath == "" {
		return "", fmt.Errorf("无效的注册表位置")
	}
	display := valueName
	if display == "" {
		display = "(默认)"
	}
	c := Candidate{
		ID: "residual-value", Kind: KindStartupValue,
		Name: h + `\` + keyPath + `\` + display,
		Hive: h, KeyPath: keyPath, ValueName: valueName, Architecture: "64",
		RegistryPath: h + `\` + keyPath + `\` + display,
	}
	backupID, err := s.createBackup(c)
	if err != nil {
		return "", fmt.Errorf("备份注册表值失败: %w", err)
	}
	if err := s.deleteStartupValue(c); err != nil {
		return backupID, fmt.Errorf("删除注册表值失败: %w", err)
	}
	if !s.verifyDeleted(c) {
		return backupID, fmt.Errorf("删除后回读注册表值仍存在")
	}
	return backupID, nil
}

// BackupAndDeleteKey backs up a registry key tree (all value types, subkeys) and
// deletes it, then verifies the key is gone. Restore uses the existing Restore
// API and refuses to overwrite an existing key.
func (s *Service) BackupAndDeleteKey(hive, keyPath string) (string, error) {
	h, ok := normalizeHive(hive)
	keyPath = strings.Trim(strings.TrimSpace(keyPath), `\`)
	if !ok || keyPath == "" {
		return "", fmt.Errorf("无效的注册表位置")
	}
	c := Candidate{
		ID: "residual-key", Kind: KindOrphanUninstall,
		Name: h + `\` + keyPath, Hive: h, KeyPath: keyPath, Architecture: "64",
		RegistryPath: h + `\` + keyPath,
	}
	backupID, err := s.createBackup(c)
	if err != nil {
		return "", fmt.Errorf("备份注册表键失败: %w", err)
	}
	if err := s.deleteKeyTree(c); err != nil {
		return backupID, fmt.Errorf("删除注册表键失败: %w", err)
	}
	if !s.verifyDeleted(c) {
		return backupID, fmt.Errorf("删除后回读注册表键仍存在")
	}
	return backupID, nil
}
