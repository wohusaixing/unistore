package cleanup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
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
		if info.IsDir() && isReparsePoint(path) {
			return DeleteOutcome{Status: "failed", Message: "检测到目录联接/重解析点，已跳过回收站删除以避免误删链接目标；请手动检查该目录。"}
		}
		if err := recyclePath(path); err != nil {
			return recycleFailureOutcome(err, info.IsDir())
		}
		return DeleteOutcome{Success: true, Status: "recycled"}
	}

	if err := permanentDelete(path); err != nil {
		return DeleteOutcome{Status: "failed", Message: err.Error()}
	}
	return DeleteOutcome{Success: true, Status: "deleted"}
}

// recycleFailureOutcome turns shell recycle errors into actionable advice. It
// never silently falls back to permanent deletion: unsupported paths stay on
// disk until the user decides what to do.
func recycleFailureOutcome(err error, isDir bool) DeleteOutcome {
	switch {
	case errors.Is(err, windows.ERROR_NOT_SUPPORTED):
		if isDir {
			return DeleteOutcome{Status: "failed", Message: "回收站不支持删除该目录（Windows ERROR_NOT_SUPPORTED，常见于目录联接/非交互会话/回收站策略限制）；未做永久删除，请以管理员身份手动清理或使用永久删除模式。"}
		}
		return DeleteOutcome{Status: "failed", Message: "当前系统/会话不支持回收站删除（Windows ERROR_NOT_SUPPORTED）；未删除文件，请以管理员身份手动清理或使用永久删除模式。"}
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return DeleteOutcome{Status: "failed", Message: "回收站删除被拒绝（需要管理员权限或文件被占用）；请以管理员身份运行或手动清理。"}
	default:
		return DeleteOutcome{Status: "failed", Message: "回收站删除失败：" + err.Error()}
	}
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
