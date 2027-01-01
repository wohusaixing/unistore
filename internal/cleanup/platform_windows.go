package cleanup

import (
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32             = windows.NewLazySystemDLL("shell32.dll")
	procIsUserAnAdmin   = shell32.NewProc("IsUserAnAdmin")
	procSHFileOperation = shell32.NewProc("SHFileOperationW")
)

func isElevated() bool {
	r, _, _ := procIsUserAnAdmin.Call()
	return r != 0
}

func isReparsePoint(path string) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		return false
	}
	return attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

type shfileopstructW struct {
	Hwnd                  uintptr
	WFunc                 uint32
	PFrom                 *uint16
	PTo                   *uint16
	FFlags                uint16
	FAnyOperationsAborted int32
	HNameMappings         uintptr
	LpszProgressTitle     *uint16
}

const (
	foDelete          = 3
	fofSilent         = 0x0004
	fofNoConfirmation = 0x0010
	fofAllowUndo      = 0x0040
	fofNoConfirmMkDir = 0x0200
	fofNoErrorUI      = 0x0400
)

// recyclePath sends a file or directory to the Windows Recycle Bin without any UI.
func recyclePath(path string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	from, err := windows.UTF16FromString(path)
	if err != nil {
		return err
	}
	from = append(from, 0) // double NUL terminated
	op := shfileopstructW{
		WFunc:  foDelete,
		PFrom:  &from[0],
		FFlags: fofAllowUndo | fofNoConfirmation | fofNoConfirmMkDir | fofNoErrorUI | fofSilent,
	}
	r, _, _ := procSHFileOperation.Call(uintptr(unsafe.Pointer(&op)))
	if r != 0 {
		return syscall.Errno(r)
	}
	if op.FAnyOperationsAborted != 0 {
		return syscall.Errno(windows.ERROR_REQUEST_ABORTED)
	}
	return nil
}
