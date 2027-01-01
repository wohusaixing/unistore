package cleanup

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type DiskEntry struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	IsDir     bool   `json:"isDirectory"`
	SizeBytes int64  `json:"sizeBytes"`
	FileCount int    `json:"fileCount,omitempty"`
}

type DiskUsageResult struct {
	Root         string      `json:"root"`
	TotalBytes   int64       `json:"totalBytes"`
	TotalFiles   int         `json:"totalFiles"`
	Entries      []DiskEntry `json:"entries"`
	LargestFiles []DiskEntry `json:"largestFiles"`
	Errors       []string    `json:"errors,omitempty"`
}

// AnalyzeDisk reports immediate children by total size plus the largest files under root.
func (s *Service) AnalyzeDisk(root string, limit int) (DiskUsageResult, error) {
	normalized, err := NormalizePath(root)
	if err != nil {
		return DiskUsageResult{}, err
	}
	info, err := os.Stat(normalized)
	if err != nil {
		return DiskUsageResult{}, NewError("NOT_FOUND", "路径不存在："+normalized)
	}
	if !info.IsDir() {
		return DiskUsageResult{}, NewError("INVALID_ARGUMENT", "disk analysis requires a directory: "+normalized)
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	result := DiskUsageResult{Root: normalized, Entries: []DiskEntry{}, LargestFiles: []DiskEntry{}}
	var errs []string
	addErr := func(msg string) {
		if len(errs) < 50 {
			errs = append(errs, msg)
		}
	}

	topFiles := make([]DiskEntry, 0, limit)
	consider := func(entry DiskEntry) {
		if len(topFiles) < limit {
			topFiles = append(topFiles, entry)
			sort.SliceStable(topFiles, func(i, j int) bool { return topFiles[i].SizeBytes > topFiles[j].SizeBytes })
			return
		}
		if entry.SizeBytes > topFiles[len(topFiles)-1].SizeBytes {
			topFiles[len(topFiles)-1] = entry
			sort.SliceStable(topFiles, func(i, j int) bool { return topFiles[i].SizeBytes > topFiles[j].SizeBytes })
		}
	}

	entries, err := os.ReadDir(normalized)
	if err != nil {
		return DiskUsageResult{}, NewError("IO_ERROR", "无法读取目录："+err.Error())
	}
	for _, entry := range entries {
		child := filepath.Join(normalized, entry.Name())
		if isReparsePoint(child) {
			continue
		}
		ci, err := entry.Info()
		if err != nil {
			addErr("无法访问：" + child)
			continue
		}
		if !ci.IsDir() {
			de := DiskEntry{Path: child, Name: entry.Name(), SizeBytes: ci.Size(), FileCount: 1}
			result.Entries = append(result.Entries, de)
			result.TotalBytes += ci.Size()
			result.TotalFiles++
			consider(de)
			continue
		}
		var dirBytes int64
		var dirFiles int
		stack := []string{child}
		for len(stack) > 0 {
			dir := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			subEntries, err := os.ReadDir(dir)
			if err != nil {
				addErr("无法读取：" + dir)
				continue
			}
			for _, se := range subEntries {
				sub := filepath.Join(dir, se.Name())
				if isReparsePoint(sub) {
					continue
				}
				if se.IsDir() {
					stack = append(stack, sub)
					continue
				}
				if si, err := se.Info(); err == nil {
					dirBytes += si.Size()
					dirFiles++
					consider(DiskEntry{Path: sub, Name: se.Name(), SizeBytes: si.Size()})
				}
			}
		}
		de := DiskEntry{Path: child, Name: entry.Name(), IsDir: true, SizeBytes: dirBytes, FileCount: dirFiles}
		result.Entries = append(result.Entries, de)
		result.TotalBytes += dirBytes
		result.TotalFiles += dirFiles
	}

	sort.SliceStable(result.Entries, func(i, j int) bool {
		return result.Entries[i].SizeBytes > result.Entries[j].SizeBytes
	})
	if len(result.Entries) > limit {
		result.Entries = result.Entries[:limit]
	}
	result.LargestFiles = topFiles
	result.Errors = errs
	return result, nil
}

// SuggestRulePattern converts a disk analysis entry into a default custom-rule pattern.
func SuggestRulePattern(entry DiskEntry) string {
	if entry.IsDir {
		return strings.TrimRight(entry.Path, `\/`) + `\*`
	}
	return entry.Path
}
