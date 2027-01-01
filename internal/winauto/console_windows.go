package winauto

import "golang.org/x/sys/windows"

var (
	kernel32            = windows.NewLazySystemDLL("kernel32.dll")
	procSetConsoleCP    = kernel32.NewProc("SetConsoleCP")
	procSetConsoleOutCP = kernel32.NewProc("SetConsoleOutputCP")
)

// UseUTF8Console switches the attached console to UTF-8 so Chinese output is readable.
// It is best-effort: when stdout is a pipe or there is no console, it does nothing harmful.
func UseUTF8Console() {
	_, _, _ = procSetConsoleCP.Call(65001)
	_, _, _ = procSetConsoleOutCP.Call(65001)
}
