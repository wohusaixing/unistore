package registryclean

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows/registry"

	"unistore/internal/audit"
	"unistore/internal/config"
)

type StartupKey struct {
	Hive         string
	Path         string
	Architecture string
}

type UninstallRoot struct {
	Hive              string
	Path              string
	Architecture      string
	RequiresElevation bool
}

type ServiceOptions struct {
	Paths          config.Paths
	Audit          *audit.Log
	Now            func() time.Time
	IsElevated     func() bool
	StartupKeys    []StartupKey
	UninstallRoots []UninstallRoot
}

type Service struct {
	paths          config.Paths
	audit          *audit.Log
	now            func() time.Time
	elevated       func() bool
	startupKeys    []StartupKey
	uninstallRoots []UninstallRoot
}

func NewService(opts ServiceOptions) *Service {
	s := &Service{paths: opts.Paths, audit: opts.Audit, now: opts.Now, elevated: opts.IsElevated,
		startupKeys: opts.StartupKeys, uninstallRoots: opts.UninstallRoots}
	if s.paths.Root == "" {
		s.paths = config.DefaultPaths()
	}
	if s.audit == nil {
		s.audit = audit.New(s.paths.AuditFile)
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.elevated == nil {
		s.elevated = func() bool { return false }
	}
	if len(s.startupKeys) == 0 {
		s.startupKeys = []StartupKey{
			{"HKCU", `Software\Microsoft\Windows\CurrentVersion\Run`, "64"},
			{"HKCU", `Software\Microsoft\Windows\CurrentVersion\RunOnce`, "64"},
			{"HKLM", `Software\Microsoft\Windows\CurrentVersion\Run`, "64"},
			{"HKLM", `Software\Microsoft\Windows\CurrentVersion\RunOnce`, "64"},
		}
	}
	if len(s.uninstallRoots) == 0 {
		s.uninstallRoots = []UninstallRoot{
			{"HKLM", `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`, "64", true},
			{"HKLM", `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`, "32", true},
			{"HKCU", `Software\Microsoft\Windows\CurrentVersion\Uninstall`, "64", false},
		}
	}
	_ = s.paths.EnsureCreated()
	return s
}

func (s *Service) Paths() config.Paths { return s.paths }

func (s *Service) Scan(req ScanRequest) (ScanResult, error) {
	cats, err := normalizeCategories(req.Categories)
	if err != nil {
		return ScanResult{}, err
	}
	result := ScanResult{ScanID: newID("rs"), CreatedUTC: s.now().UTC(), Candidates: []Candidate{}}

	if cats[KindStartupValue] {
		for _, keyRef := range s.startupKeys {
			found, errs := s.scanStartup(rootHive(keyRef.Hive), keyRef)
			result.Errors = append(result.Errors, errs...)
			result.Candidates = append(result.Candidates, found...)
		}
	}
	if cats[KindOrphanUninstall] {
		for _, root := range s.uninstallRoots {
			found, errs := s.scanUninstallRoot(root)
			result.Errors = append(result.Errors, errs...)
			result.Candidates = append(result.Candidates, found...)
		}
	}
	if err := writeJSON(s.paths.RegistryScanFile(result.ScanID), result); err != nil {
		return ScanResult{}, fmt.Errorf("保存注册表扫描失败: %w", err)
	}
	s.appendAudit("registry.scan", "registry", fmt.Sprintf("注册表扫描：%d 项", len(result.Candidates)),
		map[string]any{"scanId": result.ScanID, "candidates": len(result.Candidates), "errors": len(result.Errors)})
	return result, nil
}

func normalizeCategories(values []string) (map[Kind]bool, error) {
	if len(values) == 0 {
		return map[Kind]bool{KindStartupValue: true, KindOrphanUninstall: true}, nil
	}
	out := map[Kind]bool{}
	for _, raw := range values {
		for _, part := range strings.Split(raw, ",") {
			switch strings.ToLower(strings.TrimSpace(part)) {
			case "", "all":
				return map[Kind]bool{KindStartupValue: true, KindOrphanUninstall: true}, nil
			case "startup", "run":
				out[KindStartupValue] = true
			case "uninstall", "orphan", "orphan-uninstall":
				out[KindOrphanUninstall] = true
			default:
				return nil, fmt.Errorf("未知注册表清理类别: %s", part)
			}
		}
	}
	return out, nil
}

func (s *Service) scanStartup(root registry.Key, ref StartupKey) ([]Candidate, []string) {
	key, err := openKey(root, ref.Path)
	if err != nil {
		return nil, nil
	}
	defer key.Close()
	names, err := key.ReadValueNames(-1)
	if err != nil {
		return nil, []string{ref.Hive + `\` + ref.Path + ": " + err.Error()}
	}
	var out []Candidate
	var errs []string
	for _, name := range names {
		value, _, err := key.GetStringValue(name)
		if err != nil {
			continue
		}
		exe := extractExecutable(value)
		if exe == "" || executableExists(exe) {
			continue
		}
		requires := ref.Hive == "HKLM"
		out = append(out, s.candidate(Candidate{
			ID:                candidateID(ref.Hive, ref.Path, name, KindStartupValue),
			Kind:              KindStartupValue,
			Name:              name,
			Description:       "开机启动项指向不存在的程序（" + exe + "）",
			Hive:              ref.Hive,
			KeyPath:           ref.Path,
			ValueName:         name,
			Architecture:      ref.Architecture,
			RegistryPath:      ref.Hive + `\` + ref.Path,
			RequiresElevation: requires,
			Evidence:          []string{"启动值：" + value, "可执行文件不存在：" + exe},
		}))
	}
	return out, errs
}

func (s *Service) scanUninstallRoot(root UninstallRoot) ([]Candidate, []string) {
	key, err := openKey(rootHive(root.Hive), root.Path)
	if err != nil {
		return nil, nil
	}
	defer key.Close()
	names, err := key.ReadSubKeyNames(-1)
	if err != nil {
		return nil, []string{root.Hive + `\` + root.Path + ": " + err.Error()}
	}
	var out []Candidate
	var errs []string
	for _, name := range names {
		subPath := root.Path + `\` + name
		sub, err := openKey(rootHive(root.Hive), subPath)
		if err != nil {
			continue
		}
		displayName, _, _ := sub.GetStringValue("DisplayName")
		displayName = strings.TrimSpace(displayName)
		if displayName == "" {
			sub.Close()
			continue
		}
		if system, _, err := sub.GetIntegerValue("SystemComponent"); err == nil && system == 1 {
			sub.Close()
			continue
		}
		if parent, _, _ := sub.GetStringValue("ParentKeyName"); strings.TrimSpace(parent) != "" {
			sub.Close()
			continue
		}
		if installer, _, err := sub.GetIntegerValue("WindowsInstaller"); err == nil && installer == 1 {
			sub.Close()
			continue
		}
		uninstall, _, _ := sub.GetStringValue("UninstallString")
		quiet, _, _ := sub.GetStringValue("QuietUninstallString")
		installLocation, _, _ := sub.GetStringValue("InstallLocation")
		sub.Close()

		command := strings.TrimSpace(quiet)
		if command == "" {
			command = strings.TrimSpace(uninstall)
		}
		exe := extractExecutable(command)
		if exe == "" || executableExists(exe) {
			continue
		}
		if strings.TrimSpace(installLocation) != "" {
			if info, err := os.Stat(expandPath(installLocation)); err == nil && info.IsDir() {
				continue
			}
		}
		requires := root.RequiresElevation || root.Hive == "HKLM"
		out = append(out, s.candidate(Candidate{
			ID:                candidateID(root.Hive, subPath, "", KindOrphanUninstall),
			Kind:              KindOrphanUninstall,
			Name:              displayName,
			Description:       "孤立卸载项：卸载程序与安装目录都不存在",
			Hive:              root.Hive,
			KeyPath:           subPath,
			Architecture:      root.Architecture,
			RegistryPath:      root.Hive + `\` + subPath,
			RequiresElevation: requires,
			Evidence:          []string{"卸载命令：" + command, "卸载程序不存在：" + exe, "安装目录：" + strings.TrimSpace(installLocation)},
		}))
	}
	return out, errs
}

func (s *Service) candidate(c Candidate) Candidate {
	c.Selectable = true
	c.DefaultSelected = false
	if c.RequiresElevation && !s.elevated() {
		c.Selectable = false
		c.BlockedReason = "需要管理员权限（可通过一次性授权服务执行）"
	}
	if c.Evidence == nil {
		c.Evidence = []string{}
	}
	c.DefaultSelected = false
	return c
}

var scanIDPattern = regexp.MustCompile(`^rs-[0-9a-z-]+$`)

func (s *Service) LoadScan(scanID string) (ScanResult, error) {
	if !scanIDPattern.MatchString(scanID) {
		return ScanResult{}, fmt.Errorf("无效的注册表扫描 ID")
	}
	raw, err := os.ReadFile(s.paths.RegistryScanFile(scanID))
	if err != nil {
		return ScanResult{}, fmt.Errorf("注册表扫描记录不存在: %s", scanID)
	}
	var result ScanResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return ScanResult{}, fmt.Errorf("注册表扫描记录损坏: %w", err)
	}
	if result.Candidates == nil {
		result.Candidates = []Candidate{}
	}
	return result, nil
}

func (s *Service) Execute(scanID string, itemIDs []string) (ExecutionResult, error) {
	if len(itemIDs) == 0 {
		return ExecutionResult{}, fmt.Errorf("至少需要选择一个注册表清理项")
	}
	scan, err := s.LoadScan(scanID)
	if err != nil {
		return ExecutionResult{}, err
	}
	byID := map[string]Candidate{}
	for _, c := range scan.Candidates {
		byID[c.ID] = c
	}
	result := ExecutionResult{ScanID: scanID, StartedUTC: s.now().UTC(), Items: []ItemResult{}}
	seen := map[string]bool{}
	for _, id := range itemIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		c, ok := byID[id]
		if !ok {
			result.Skipped++
			result.Items = append(result.Items, ItemResult{ID: id, Status: "skipped", Message: "不在扫描记录中"})
			continue
		}
		if !c.Selectable {
			result.Skipped++
			result.Items = append(result.Items, ItemResult{ID: id, Name: c.Name, Status: "skipped", Message: c.BlockedReason})
			continue
		}
		if c.RequiresElevation && !s.elevated() {
			result.Skipped++
			result.Items = append(result.Items, ItemResult{ID: id, Name: c.Name, Status: "skipped", Message: "需要管理员权限"})
			continue
		}
		backupID, err := s.createBackup(c)
		if err != nil {
			result.Failed++
			result.Items = append(result.Items, ItemResult{ID: id, Name: c.Name, Status: "failed", Message: "备份失败，未删除：" + err.Error()})
			continue
		}
		var delErr error
		switch c.Kind {
		case KindStartupValue:
			delErr = s.deleteStartupValue(c)
		case KindOrphanUninstall:
			delErr = s.deleteKeyTree(c)
		default:
			delErr = fmt.Errorf("不支持的注册表清理类型")
		}
		if delErr != nil {
			result.Failed++
			result.Items = append(result.Items, ItemResult{ID: id, Name: c.Name, Status: "failed", Message: delErr.Error(), Backup: backupID})
			continue
		}
		if !s.verifyDeleted(c) {
			result.Failed++
			result.Items = append(result.Items, ItemResult{ID: id, Name: c.Name, Status: "unverified", Message: "删除命令完成但回读仍存在", Backup: backupID})
			continue
		}
		result.Succeeded++
		result.Items = append(result.Items, ItemResult{ID: id, Name: c.Name, Success: true, Status: "deleted", Backup: backupID})
	}
	result.CompletedUTC = s.now().UTC()
	s.appendAudit("registry.execute", "registry", fmt.Sprintf("注册表清理：成功 %d，失败 %d，跳过 %d", result.Succeeded, result.Failed, result.Skipped),
		map[string]any{"scanId": scanID, "succeeded": result.Succeeded, "failed": result.Failed, "skipped": result.Skipped})
	return result, nil
}

func (s *Service) deleteStartupValue(c Candidate) error {
	key, err := registry.OpenKey(rootHive(c.Hive), c.KeyPath, registry.READ|registry.WRITE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.DeleteValue(c.ValueName)
}

func (s *Service) deleteKeyTree(c Candidate) error {
	return deleteKeyTree(rootHive(c.Hive), c.KeyPath)
}

func (s *Service) verifyDeleted(c Candidate) bool {
	if c.Kind == KindStartupValue {
		key, err := openKey(rootHive(c.Hive), c.KeyPath)
		if err != nil {
			return true
		}
		defer key.Close()
		_, _, err = key.GetValue(c.ValueName, nil)
		return err != nil
	}
	key, err := openKey(rootHive(c.Hive), c.KeyPath)
	if err == nil {
		key.Close()
		return false
	}
	return true
}

func deleteKeyTree(root registry.Key, path string) error {
	key, err := registry.OpenKey(root, path, registry.READ|registry.WRITE)
	if err != nil {
		return err
	}
	subs, _ := key.ReadSubKeyNames(-1)
	key.Close()
	for _, sub := range subs {
		if err := deleteKeyTree(root, path+`\`+sub); err != nil {
			return err
		}
	}
	return registry.DeleteKey(root, path)
}

// ---- Backups ----

type valueBackup struct {
	Name string `json:"name"`
	Type uint32 `json:"type"`
	Data string `json:"data"`
}

type keyBackup struct {
	Values  []valueBackup `json:"values"`
	SubKeys []namedKey    `json:"subKeys,omitempty"`
}

type namedKey struct {
	Name string    `json:"name"`
	Key  keyBackup `json:"key"`
}

type backupFile struct {
	ID           string    `json:"id"`
	CandidateID  string    `json:"candidateId"`
	Kind         Kind      `json:"kind"`
	Name         string    `json:"name"`
	Hive         string    `json:"hive"`
	KeyPath      string    `json:"keyPath"`
	ValueName    string    `json:"valueName,omitempty"`
	Architecture string    `json:"architecture"`
	ValueType    uint32    `json:"valueType,omitempty"`
	ValueData    string    `json:"valueData,omitempty"`
	Key          *keyBackup `json:"key,omitempty"`
	CreatedUTC   time.Time `json:"createdUtc"`
}

func (s *Service) createBackup(c Candidate) (string, error) {
	b := backupFile{
		ID: newID("rb"), CandidateID: c.ID, Kind: c.Kind, Name: c.Name,
		Hive: c.Hive, KeyPath: c.KeyPath, ValueName: c.ValueName,
		Architecture: c.Architecture, CreatedUTC: s.now().UTC(),
	}
	if c.Kind == KindStartupValue {
		key, err := openKey(rootHive(c.Hive), c.KeyPath)
		if err != nil {
			return "", err
		}
		data, typ, err := readValueBytes(key, c.ValueName)
		key.Close()
		if err != nil {
			return "", err
		}
		b.ValueType = typ
		b.ValueData = base64.StdEncoding.EncodeToString(data)
	} else {
		tree, err := exportKey(rootHive(c.Hive), c.KeyPath)
		if err != nil {
			return "", err
		}
		b.Key = &tree
	}
	if err := writeJSON(s.paths.RegistryBackupFile(b.ID), b); err != nil {
		return "", err
	}
	s.appendAudit("registry.backup", "registry", "已备份注册表项："+c.Name, map[string]any{"backupId": b.ID, "candidateId": c.ID, "registryPath": c.RegistryPath})
	return b.ID, nil
}

func exportKey(root registry.Key, path string) (keyBackup, error) {
	return exportKeyDepth(root, path, 0)
}

func exportKeyDepth(root registry.Key, path string, depth int) (keyBackup, error) {
	var backup keyBackup
	if depth > 8 {
		return backup, fmt.Errorf("注册表键层级过深，拒绝备份")
	}
	key, err := registry.OpenKey(root, path, registry.READ)
	if err != nil {
		return backup, err
	}
	defer key.Close()
	names, err := key.ReadValueNames(-1)
	if err != nil {
		return backup, err
	}
	if len(names) > 1000 {
		return backup, fmt.Errorf("注册表键值过多，拒绝备份")
	}
	for _, name := range names {
		data, typ, err := readValueBytes(key, name)
		if err != nil {
			return backup, err
		}
		backup.Values = append(backup.Values, valueBackup{Name: name, Type: typ, Data: base64.StdEncoding.EncodeToString(data)})
	}
	subs, err := key.ReadSubKeyNames(-1)
	if err != nil {
		return backup, err
	}
	for _, sub := range subs {
		child, err := exportKeyDepth(root, path+`\`+sub, depth+1)
		if err != nil {
			return backup, err
		}
		backup.SubKeys = append(backup.SubKeys, namedKey{Name: sub, Key: child})
	}
	return backup, nil
}

var backupIDPattern = regexp.MustCompile(`^rb-[0-9a-z-]+$`)

func (s *Service) ListBackups() ([]BackupInfo, error) {
	entries, err := os.ReadDir(s.paths.RegistryBackupsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []BackupInfo{}, nil
		}
		return nil, err
	}
	var out []BackupInfo
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.paths.RegistryBackupsDir, entry.Name()))
		if err != nil {
			continue
		}
		var b backupFile
		if json.Unmarshal(raw, &b) != nil || b.ID == "" {
			continue
		}
		out = append(out, BackupInfo{ID: b.ID, CandidateID: b.CandidateID, Kind: b.Kind, Name: b.Name, Hive: b.Hive, KeyPath: b.KeyPath, ValueName: b.ValueName, CreatedUTC: b.CreatedUTC})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedUTC.After(out[j].CreatedUTC) })
	return out, nil
}

func (s *Service) Restore(backupID string) (ItemResult, error) {
	if !backupIDPattern.MatchString(backupID) {
		return ItemResult{}, fmt.Errorf("无效的备份 ID")
	}
	raw, err := os.ReadFile(s.paths.RegistryBackupFile(backupID))
	if err != nil {
		return ItemResult{}, fmt.Errorf("备份不存在: %s", backupID)
	}
	var b backupFile
	if err := json.Unmarshal(raw, &b); err != nil {
		return ItemResult{}, fmt.Errorf("备份损坏: %w", err)
	}
	root := rootHive(b.Hive)
	if b.Kind == KindStartupValue {
		key, err := registry.OpenKey(root, b.KeyPath, registry.READ|registry.WRITE)
		if err != nil {
			key, _, err = registry.CreateKey(root, b.KeyPath, registry.READ|registry.WRITE)
			if err != nil {
				return ItemResult{}, err
			}
		}
		defer key.Close()
		if _, _, err := key.GetValue(b.ValueName, nil); err == nil {
			return ItemResult{}, fmt.Errorf("原位置已存在同名值，拒绝覆盖")
		}
		data, err := base64.StdEncoding.DecodeString(b.ValueData)
		if err != nil {
			return ItemResult{}, err
		}
		if err := setValue(key, b.ValueName, b.ValueType, data); err != nil {
			return ItemResult{}, err
		}
	} else {
		if b.Key == nil {
			return ItemResult{}, fmt.Errorf("备份缺少键数据")
		}
		if key, err := openKey(root, b.KeyPath); err == nil {
			key.Close()
			return ItemResult{}, fmt.Errorf("原注册表键已存在，拒绝覆盖")
		}
		if err := restoreKey(root, b.KeyPath, *b.Key); err != nil {
			return ItemResult{}, err
		}
	}
	s.appendAudit("registry.restore", "registry", "已恢复注册表项："+b.Name, map[string]any{"backupId": b.ID, "candidateId": b.CandidateID})
	return ItemResult{ID: b.ID, Name: b.Name, Success: true, Status: "restored"}, nil
}

func restoreKey(root registry.Key, path string, tree keyBackup) error {
	key, openedExisting, err := registry.CreateKey(root, path, registry.READ|registry.WRITE)
	if err != nil {
		return err
	}
	defer key.Close()
	if openedExisting {
		return fmt.Errorf("注册表键已存在，拒绝覆盖: %s", path)
	}
	for _, value := range tree.Values {
		data, err := base64.StdEncoding.DecodeString(value.Data)
		if err != nil {
			return err
		}
		if err := setValue(key, value.Name, value.Type, data); err != nil {
			return err
		}
	}
	for _, sub := range tree.SubKeys {
		if err := restoreKey(root, path+`\`+sub.Name, sub.Key); err != nil {
			return err
		}
	}
	return nil
}

// ---- Registry helpers ----

func rootHive(hive string) registry.Key {
	if strings.EqualFold(hive, "HKLM") || strings.EqualFold(hive, "HKEY_LOCAL_MACHINE") {
		return registry.LOCAL_MACHINE
	}
	return registry.CURRENT_USER
}

func openKey(root registry.Key, path string) (registry.Key, error) {
	return registry.OpenKey(root, path, registry.READ)
}

func readValueBytes(key registry.Key, name string) ([]byte, uint32, error) {
	n, typ, err := key.GetValue(name, nil)
	if err != nil {
		return nil, 0, err
	}
	buf := make([]byte, n)
	if n == 0 {
		return buf, typ, nil
	}
	n, typ, err = key.GetValue(name, buf)
	if err != nil {
		return nil, 0, err
	}
	return buf[:n], typ, nil
}

func setValue(key registry.Key, name string, typ uint32, data []byte) error {
	switch typ {
	case registry.SZ:
		return key.SetStringValue(name, decodeUTF16(data))
	case registry.EXPAND_SZ:
		return key.SetExpandStringValue(name, decodeUTF16(data))
	case registry.DWORD:
		if len(data) < 4 {
			return fmt.Errorf("DWORD 数据长度无效")
		}
		return key.SetDWordValue(name, binary.LittleEndian.Uint32(data))
	case registry.QWORD:
		if len(data) < 8 {
			return fmt.Errorf("QWORD 数据长度无效")
		}
		return key.SetQWordValue(name, binary.LittleEndian.Uint64(data))
	case registry.MULTI_SZ:
		var values []string
		for _, part := range strings.Split(decodeUTF16(data), "\x00") {
			if part != "" {
				values = append(values, part)
			}
		}
		return key.SetStringsValue(name, values)
	case registry.BINARY:
		return key.SetBinaryValue(name, data)
	default:
		return fmt.Errorf("不支持恢复的注册表类型: %d", typ)
	}
}

func decodeUTF16(data []byte) string {
	if len(data)%2 != 0 {
		data = data[:len(data)-1]
	}
	u := make([]uint16, 0, len(data)/2)
	for i := 0; i+1 < len(data); i += 2 {
		u = append(u, binary.LittleEndian.Uint16(data[i:i+2]))
	}
	return strings.TrimRight(string(utf16.Decode(u)), "\x00")
}

var percentEnv = regexp.MustCompile(`%([^%]+)%`)

func expandPath(path string) string {
	path = strings.TrimSpace(strings.Trim(path, `"`))
	path = percentEnv.ReplaceAllStringFunc(path, func(m string) string {
		return os.Getenv(m[1 : len(m)-1])
	})
	return os.ExpandEnv(path)
}

func extractExecutable(command string) string {
	command = strings.TrimSpace(command)
	if command == "" {
		return ""
	}
	if command[0] == '"' {
		if end := strings.IndexByte(command[1:], '"'); end >= 0 {
			return strings.TrimSpace(command[1 : end+1])
		}
	}
	lower := strings.ToLower(command)
	if idx := strings.Index(lower, ".exe"); idx >= 0 {
		return strings.TrimSpace(command[:idx+4])
	}
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return ""
	}
	return strings.Trim(fields[0], `"`)
}

func executableExists(exe string) bool {
	path := expandPath(exe)
	if path == "" {
		return false
	}
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		return true
	}
	if !strings.ContainsAny(path, `\/`) {
		windir := os.Getenv("WINDIR")
		if windir == "" {
			windir = `C:\Windows`
		}
		for _, dir := range []string{windir, filepath.Join(windir, "System32"), filepath.Join(windir, "SysWOW64")} {
			if info, err := os.Stat(filepath.Join(dir, path)); err == nil && !info.IsDir() {
				return true
			}
		}
	}
	return false
}

func (s *Service) appendAudit(event, kind, message string, data any) {
	if s.audit != nil {
		_ = s.audit.Append(event, kind, message, data)
	}
}

func writeJSON(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
