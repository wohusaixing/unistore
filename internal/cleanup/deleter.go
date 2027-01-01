package cleanup

import (
	"os"
	"path/filepath"
	"strings"
)

type DeleteOutcome struct {
	Success bool
	Status  string
	Message string
}

type Deleter interface {
	Delete(path string, kind ItemKind, mode DeleteMode) DeleteOutcome
}

// FileSystemDeleter sends paths to the Windows Recycle Bin or deletes them permanently.
type FileSystemDeleter struct{}

func (FileSystemDeleter) Delete(path string, kind ItemKind, mode DeleteMode) DeleteOutcome {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return DeleteOutcome{Status: "not-found", Message: "路径已不存在"}
		}
		return DeleteOutcome{Status: "failed", Message: err.Error()}
	}
	if info.IsDir() {
		kind = KindDirectory
	} else {
		kind = KindFile
	}

	if mode == ModeRecycle {
		if err := recyclePath(path); err != nil {
			return DeleteOutcome{Status: "failed", Message: "回收站删除失败：" + err.Error()}
		}
		return DeleteOutcome{Success: true, Status: "recycled"}
	}

	if err := permanentDelete(path); err != nil {
		return DeleteOutcome{Status: "failed", Message: err.Error()}
	}
	return DeleteOutcome{Success: true, Status: "deleted"}
}

func longPath(path string) string {
	if len(path) < 248 || strings.HasPrefix(path, `\\?\`) {
		return path
	}
	if strings.HasPrefix(path, `\\`) {
		return `\\?\UNC\` + strings.TrimPrefix(path, `\\`)
	}
	return `\\?\` + path
}

func permanentDelete(path string) error {
	p := longPath(path)
	info, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		if info.Mode()&os.ModeSymlink != 0 || isReparsePoint(p) {
			return os.Remove(p)
		}
		if info.Mode().Perm()&0o200 == 0 {
			_ = os.Chmod(p, 0o666)
		}
		return os.Remove(p)
	}
	return deleteDirRecursive(p)
}

func deleteDirRecursive(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		child := filepath.Join(dir, entry.Name())
		info, err := os.Lstat(child)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || isReparsePoint(child) {
			// Delete the link itself, never its target.
			if err := os.Remove(child); err != nil {
				return err
			}
			continue
		}
		if info.IsDir() {
			if err := deleteDirRecursive(child); err != nil {
				return err
			}
			continue
		}
		if info.Mode().Perm()&0o200 == 0 {
			_ = os.Chmod(child, 0o666)
		}
		if err := os.Remove(child); err != nil {
			return err
		}
	}
	_ = os.Chmod(dir, 0o777)
	return os.Remove(dir)
}
