// Package deepclean implements Czkawka-inspired disk cleanup helpers:
// duplicate files (size + SHA-256), empty directories and zero-byte files, and
// emptying the Windows Recycle Bin. Scans are saved under the configured data
// directory so a later CLI/GUI/MCP call can clean selected groups safely.
package deepclean

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"unistore/internal/audit"
	"unistore/internal/cleanup"
	"unistore/internal/config"
)

type FileEntry struct {
	Path      string    `json:"path"`
	SizeBytes int64     `json:"sizeBytes"`
	ModTime   time.Time `json:"modTime,omitempty"`
}

type DuplicateGroup struct {
	ID          string      `json:"id"`
	SizeBytes   int64       `json:"sizeBytes"`
	WastedBytes int64       `json:"wastedBytes"`
	Keep        string      `json:"keep"`
	Files       []FileEntry `json:"files"`
}

type DuplicateScan struct {
	ScanID          string           `json:"scanId"`
	Root            string           `json:"root"`
	CreatedUTC      time.Time        `json:"createdUtc"`
	MinSizeBytes    int64            `json:"minSizeBytes"`
	FilesConsidered int              `json:"filesConsidered"`
	Groups          []DuplicateGroup `json:"groups"`
	GroupCount      int              `json:"groupCount"`
	WastedBytes     int64            `json:"wastedBytes"`
	Errors          []string         `json:"errors,omitempty"`
	Truncated       bool             `json:"truncated,omitempty"`
}

type EmptyEntry struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"` // directory | file
	Path      string `json:"path"`
	SizeBytes int64  `json:"sizeBytes,omitempty"`
}

type EmptyScan struct {
	ScanID     string       `json:"scanId"`
	Root       string       `json:"root"`
	CreatedUTC time.Time    `json:"createdUtc"`
	Entries    []EmptyEntry `json:"entries"`
	EntryCount int          `json:"entryCount"`
	TotalBytes int64        `json:"totalBytes"`
	Errors     []string     `json:"errors,omitempty"`
}

type ItemResult struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	Status    string `json:"status"`
	Message   string `json:"message,omitempty"`
	SizeBytes int64  `json:"sizeBytes,omitempty"`
}

type CleanResult struct {
	Action       string       `json:"action"`
	ScanID       string       `json:"scanId"`
	Mode         string       `json:"mode"`
	Succeeded    int          `json:"succeeded"`
	Failed       int          `json:"failed"`
	Skipped      int          `json:"skipped"`
	FreedBytes   int64        `json:"freedBytes"`
	Items        []ItemResult `json:"items"`
	StartedUTC   time.Time    `json:"startedUtc"`
	CompletedUTC time.Time    `json:"completedUtc"`
}

type RecycleResult struct {
	Action  string `json:"action"`
	Status  string `json:"status"`
	DryRun  bool   `json:"dryRun"`
	Message string `json:"message"`
}

type Service struct {
	paths config.Paths
	audit *audit.Log
	now   func() time.Time
}

func New(paths config.Paths, log *audit.Log) *Service {
	return &Service{paths: paths, audit: log, now: time.Now}
}

func (s *Service) scanPath(id string) string {
	return filepath.Join(s.paths.ResultsDir, "deep-"+id+".json")
}

var shell32 = syscall.NewLazyDLL("shell32.dll")
var emptyRecycleBinProc = shell32.NewProc("SHEmptyRecycleBinW")

const (
	emptyRecycleNoConfirmation = 0x00000001
	emptyRecycleNoProgressUI   = 0x00000002
	emptyRecycleNoSound        = 0x00000004
)

// EmptyRecycleBin empties all Recycle Bin locations. DryRun only reports the
// planned action, so tests and AI agents can show what would happen.
func (s *Service) EmptyRecycleBin(dryRun bool) (RecycleResult, error) {
	res := RecycleResult{Action: "recycle_empty", DryRun: dryRun}
	if dryRun {
		res.Status = "planned"
		res.Message = "演练：将清空 Windows 回收站（不可恢复）"
		return res, nil
	}
	r, _, callErr := emptyRecycleBinProc.Call(0, 0, uintptr(emptyRecycleNoConfirmation|emptyRecycleNoProgressUI|emptyRecycleNoSound))
	if r != 0 {
		err := callErr
		if err == syscall.Errno(0) || err == nil {
			err = syscall.Errno(r)
		}
		res.Status = "failed"
		res.Message = "清空回收站失败：" + err.Error()
		s.auditLog("deepclean.recycle", res.Message, map[string]any{"status": res.Status})
		return res, nil
	}
	res.Status = "cleaned"
	res.Message = "已清空 Windows 回收站"
	s.auditLog("deepclean.recycle", res.Message, map[string]any{"status": res.Status})
	return res, nil
}

func (s *Service) auditLog(event, message string, data map[string]any) {
	if s.audit != nil {
		_ = s.audit.Append(event, "deepclean", message, data)
	}
}

func (s *Service) writeScan(path string, value any) error {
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

func (s *Service) readScan(scanID string, out any) error {
	clean := strings.TrimSpace(scanID)
	if !strings.HasPrefix(clean, "ds-") || strings.ContainsAny(clean, `\/:`) {
		return fmt.Errorf("无效的深度清理扫描 ID")
	}
	raw, err := os.ReadFile(s.scanPath(clean))
	if err != nil {
		return fmt.Errorf("扫描记录不存在：%s", scanID)
	}
	return json.Unmarshal(raw, out)
}

func normalizeRoot(root string) (string, error) {
	p, err := cleanup.NormalizePath(root)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(p)
	if err != nil {
		return "", fmt.Errorf("路径不存在：%s", p)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("需要目录：%s", p)
	}
	return p, nil
}

func skipWalkDir(name string) bool {
	switch strings.ToLower(name) {
	case "$recycle.bin", "system volume information":
		return true
	}
	return false
}

func fileKind(name string) string {
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".tmp") || strings.HasSuffix(lower, ".temp") || strings.HasSuffix(lower, ".log") {
		return "temporary-file"
	}
	return "file"
}

// ScanDuplicates walks root, groups files by size and then SHA-256, and saves
// groups with at least two identical files. minSize<=0 includes all files.
func (s *Service) ScanDuplicates(root string, minSize int64, maxFiles int) (DuplicateScan, error) {
	normalized, err := normalizeRoot(root)
	if err != nil {
		return DuplicateScan{}, err
	}
	if maxFiles <= 0 || maxFiles > 500000 {
		maxFiles = 200000
	}
	scan := DuplicateScan{
		ScanID: "ds-" + newID(), Root: normalized, CreatedUTC: s.now().UTC(),
		MinSizeBytes: minSize, Groups: []DuplicateGroup{}, Errors: []string{},
	}
	bySize := map[int64][]FileEntry{}
	err = filepath.WalkDir(normalized, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if len(scan.Errors) < 50 {
				scan.Errors = append(scan.Errors, "无法访问："+p)
			}
			return nil
		}
		if d.IsDir() {
			if skipWalkDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		if info.Size() < minSize {
			return nil
		}
		scan.FilesConsidered++
		if scan.FilesConsidered > maxFiles {
			scan.Truncated = true
			return filepath.SkipAll
		}
		bySize[info.Size()] = append(bySize[info.Size()], FileEntry{Path: p, SizeBytes: info.Size(), ModTime: info.ModTime().UTC()})
		return nil
	})
	if err != nil {
		return DuplicateScan{}, err
	}
	var groups []DuplicateGroup
	for size, files := range bySize {
		if len(files) < 2 {
			continue
		}
		byHash := map[string][]FileEntry{}
		for _, f := range files {
			h, err := hashFile(f.Path)
			if err != nil {
				if len(scan.Errors) < 50 {
					scan.Errors = append(scan.Errors, "哈希失败："+f.Path)
				}
				continue
			}
			byHash[h] = append(byHash[h], f)
		}
		for h, same := range byHash {
			if len(same) < 2 {
				continue
			}
			groupID := "dup-" + shortHash(h+fmt.Sprintf("-%d", size))
			groups = append(groups, DuplicateGroup{
				ID: groupID, SizeBytes: size, WastedBytes: size * int64(len(same)-1),
				Keep: same[0].Path, Files: same,
			})
		}
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].WastedBytes != groups[j].WastedBytes {
			return groups[i].WastedBytes > groups[j].WastedBytes
		}
		return groups[i].ID < groups[j].ID
	})
	if len(groups) > 1000 {
		groups = groups[:1000]
		scan.Truncated = true
	}
	scan.Groups = groups
	scan.GroupCount = len(groups)
	for _, g := range groups {
		scan.WastedBytes += g.WastedBytes
	}
	if err := s.writeScan(s.scanPath(scan.ScanID), scan); err != nil {
		return DuplicateScan{}, err
	}
	s.auditLog("deepclean.duplicates_scan", fmt.Sprintf("重复文件扫描：%d 组，可释放 %d 字节", scan.GroupCount, scan.WastedBytes), map[string]any{"scanId": scan.ScanID, "root": normalized, "groups": scan.GroupCount})
	return scan, nil
}

// ScanEmpty finds truly empty directories and zero-byte files under root.
func (s *Service) ScanEmpty(root string) (EmptyScan, error) {
	normalized, err := normalizeRoot(root)
	if err != nil {
		return EmptyScan{}, err
	}
	scan := EmptyScan{ScanID: "ds-" + newID(), Root: normalized, CreatedUTC: s.now().UTC(), Entries: []EmptyEntry{}, Errors: []string{}}
	err = filepath.WalkDir(normalized, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if len(scan.Errors) < 50 {
				scan.Errors = append(scan.Errors, "无法访问："+p)
			}
			return nil
		}
		if p == normalized {
			return nil
		}
		if d.IsDir() {
			if skipWalkDir(d.Name()) {
				return filepath.SkipDir
			}
			entries, err := os.ReadDir(p)
			if err == nil && len(entries) == 0 {
				scan.Entries = append(scan.Entries, EmptyEntry{ID: "empty-dir-" + shortHash(p), Kind: "directory", Path: p})
			}
			return nil
		}
		info, err := d.Info()
		if err == nil && info.Mode().IsRegular() && info.Size() == 0 {
			scan.Entries = append(scan.Entries, EmptyEntry{ID: "empty-file-" + shortHash(p), Kind: "file", Path: p, SizeBytes: 0})
		}
		return nil
	})
	if err != nil {
		return EmptyScan{}, err
	}
	sort.Slice(scan.Entries, func(i, j int) bool { return scan.Entries[i].Path < scan.Entries[j].Path })
	scan.EntryCount = len(scan.Entries)
	for _, e := range scan.Entries {
		scan.TotalBytes += e.SizeBytes
	}
	if err := s.writeScan(s.scanPath(scan.ScanID), scan); err != nil {
		return EmptyScan{}, err
	}
	s.auditLog("deepclean.empty_scan", fmt.Sprintf("空目录/空文件扫描：%d 项", scan.EntryCount), map[string]any{"scanId": scan.ScanID, "root": normalized, "entries": scan.EntryCount})
	return scan, nil
}

// CleanDuplicates deletes every duplicate except the first file of each selected
// group. mode is recycle (default) or permanent.
func (s *Service) CleanDuplicates(scanID string, groupIDs []string, mode string) (CleanResult, error) {
	var scan DuplicateScan
	if err := s.readScan(scanID, &scan); err != nil {
		return CleanResult{}, err
	}
	m, err := deleteMode(mode)
	if err != nil {
		return CleanResult{}, err
	}
	selected := idSet(groupIDs)
	res := CleanResult{Action: "duplicates_clean", ScanID: scanID, Mode: mode, Items: []ItemResult{}, StartedUTC: s.now().UTC()}
	for _, group := range scan.Groups {
		if len(selected) > 0 && !selected[group.ID] {
			continue
		}
		for i, f := range group.Files {
			if i == 0 {
				res.Skipped++
				res.Items = append(res.Items, ItemResult{ID: group.ID, Path: f.Path, Kind: "file", Status: "kept", Message: "保留的副本", SizeBytes: f.SizeBytes})
				continue
			}
			out := cleanup.FileSystemDeleter{}.Delete(f.Path, cleanup.KindFile, m)
			res.Items = append(res.Items, itemOutcome(group.ID, f.Path, "file", f.SizeBytes, out))
			switch out.Status {
			case "recycled", "deleted":
				res.Succeeded++
				res.FreedBytes += f.SizeBytes
			case "failed":
				res.Failed++
			default:
				res.Skipped++
			}
		}
	}
	res.CompletedUTC = s.now().UTC()
	s.auditLog("deepclean.duplicates_clean", fmt.Sprintf("重复文件清理：成功 %d，失败 %d，释放 %d 字节", res.Succeeded, res.Failed, res.FreedBytes), map[string]any{"scanId": scanID, "succeeded": res.Succeeded, "failed": res.Failed, "freed": res.FreedBytes, "mode": mode})
	return res, nil
}

// CleanEmpty deletes selected empty directories/zero-byte files.
func (s *Service) CleanEmpty(scanID string, itemIDs []string, mode string) (CleanResult, error) {
	var scan EmptyScan
	if err := s.readScan(scanID, &scan); err != nil {
		return CleanResult{}, err
	}
	m, err := deleteMode(mode)
	if err != nil {
		return CleanResult{}, err
	}
	selected := idSet(itemIDs)
	res := CleanResult{Action: "empty_clean", ScanID: scanID, Mode: mode, Items: []ItemResult{}, StartedUTC: s.now().UTC()}
	for _, e := range scan.Entries {
		if len(selected) > 0 && !selected[e.ID] {
			continue
		}
		kind := cleanup.KindFile
		if e.Kind == "directory" {
			kind = cleanup.KindDirectory
		}
		out := cleanup.FileSystemDeleter{}.Delete(e.Path, kind, m)
		res.Items = append(res.Items, itemOutcome(e.ID, e.Path, e.Kind, e.SizeBytes, out))
		switch out.Status {
		case "recycled", "deleted":
			res.Succeeded++
			res.FreedBytes += e.SizeBytes
		case "failed":
			res.Failed++
		default:
			res.Skipped++
		}
	}
	res.CompletedUTC = s.now().UTC()
	s.auditLog("deepclean.empty_clean", fmt.Sprintf("空目录/空文件清理：成功 %d，失败 %d", res.Succeeded, res.Failed), map[string]any{"scanId": scanID, "succeeded": res.Succeeded, "failed": res.Failed, "mode": mode})
	return res, nil
}

func itemOutcome(id, path, kind string, size int64, out cleanup.DeleteOutcome) ItemResult {
	status := out.Status
	if status == "" {
		status = "failed"
	}
	return ItemResult{ID: id, Path: path, Kind: kind, Status: status, Message: out.Message, SizeBytes: size}
}

func deleteMode(mode string) (cleanup.DeleteMode, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "recycle":
		return cleanup.ModeRecycle, nil
	case "permanent":
		return cleanup.ModePermanent, nil
	default:
		return "", fmt.Errorf("mode 只能是 recycle 或 permanent")
	}
}

func idSet(ids []string) map[string]bool {
	out := map[string]bool{}
	for _, id := range ids {
		if strings.TrimSpace(id) != "" {
			out[id] = true
		}
	}
	return out
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func shortHash(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func newID() string {
	buf := make([]byte, 5)
	_, _ = io.ReadFull(randReader{}, buf)
	return hex.EncodeToString(buf)
}

type randReader struct{}

func (randReader) Read(p []byte) (int, error) {
	// Avoid a global crypto/rand import in the hot path; use time as a fallback
	// seed only for collision-resistant-enough scan ids here.
	for i := range p {
		p[i] = byte(time.Now().UnixNano() >> (i * 3))
	}
	return len(p), nil
}
