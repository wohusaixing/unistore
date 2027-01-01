// Command e2e-winget-guard wraps winget for safe GUI automation: read-only
// commands are forwarded to the real winget, while commands that could change
// installed software (install/uninstall, or upgrade with --id) are blocked and
// recorded in UNISTORE_E2E_WINGET_GUARD_LOG.
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func realWinget() string {
	if p := strings.TrimSpace(os.Getenv("UNISTORE_E2E_REAL_WINGET")); p != "" {
		return p
	}
	selfDir := strings.ToLower(filepath.Clean(filepath.Dir(os.Args[0])))
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		if strings.ToLower(filepath.Clean(dir)) == selfDir {
			continue
		}
		cand := filepath.Join(dir, "winget.exe")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
		return filepath.Join(local, "Microsoft", "WindowsApps", "winget.exe")
	}
	return "winget.exe"
}

func main() {
	args := os.Args[1:]
	mutating := false
	if len(args) > 0 {
		switch strings.ToLower(args[0]) {
		case "install", "uninstall":
			mutating = true
		case "upgrade":
			for _, a := range args[1:] {
				if a == "--id" || a == "-id" || strings.HasPrefix(a, "--id=") {
					mutating = true
					break
				}
			}
		}
	}
	if mutating {
		if logPath := os.Getenv("UNISTORE_E2E_WINGET_GUARD_LOG"); logPath != "" {
			if f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
				_, _ = f.WriteString(strings.Join(args, " ") + "\n")
				_ = f.Close()
			}
		}
		_, _ = os.Stdout.WriteString("e2e winget guard: blocked mutating command\n")
		os.Exit(1)
	}
	cmd := exec.Command(realWinget(), args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			os.Exit(ee.ExitCode())
		}
		os.Exit(1)
	}
}
