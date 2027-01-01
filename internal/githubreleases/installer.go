package githubreleases

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"

	"unistore/internal/inventory"
)

func defaultRunInstaller(ctx context.Context, path string, args []string, timeout time.Duration) (int, string, error) {
	if timeout <= 0 {
		timeout = 20 * time.Minute
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, path, args...)
	if filepath.IsAbs(path) {
		cmd.Dir = filepath.Dir(path)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	text := buf.String()
	if err != nil {
		if cctx.Err() == context.DeadlineExceeded {
			return -2, text, errors.New("安装器执行超时")
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode(), text, nil
		}
		return -1, text, err
	}
	return 0, text, nil
}

func installerSuccessCode(code int) bool {
	return code == 0 || code == 3010 || code == 1641
}

// detectInstallerType peeks at the beginning of an installer executable for
// well-known installer markers. It is a heuristic used only to choose silent
// arguments; a wrong guess simply yields a non-zero exit code (reported failed).
func detectInstallerType(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return "unknown"
	}
	defer f.Close()
	buf := make([]byte, 8<<20)
	n, _ := f.Read(buf)
	head := strings.ToLower(string(buf[:n]))
	switch {
	case strings.Contains(head, "inno setup"):
		return "inno"
	case strings.Contains(head, "nullsoft"), strings.Contains(head, "nsis"):
		return "nsis"
	case strings.Contains(head, "squirrel"):
		return "squirrel"
	}
	return "unknown"
}

// installerCommand returns the executable and arguments used to run a silent
// installer. For .msi this is msiexec.exe; for .exe it is the installer itself.
func installerCommand(path, kind, scope string) (string, []string) {
	if kind == "msi" {
		return "msiexec.exe", []string{"/i", path, "/qn", "/norestart"}
	}
	switch detectInstallerType(path) {
	case "inno":
		args := []string{"/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/SP-"}
		if scope == "user" {
			args = append(args, "/CURRENTUSER")
		}
		return path, args
	case "nsis":
		return path, []string{"/S"}
	case "squirrel":
		return path, []string{"--silent"}
	default:
		// NSIS/Tauri/Electron installers commonly accept /S; a failed exit code
		// is surfaced together with the installer output.
		return path, []string{"/S"}
	}
}

func stateUsable(inst Installed) bool {
	if inst.Kind == "exe" || inst.Kind == "msi" {
		return inst.Tag != ""
	}
	return inst.InstallDir != "" && dirExists(inst.InstallDir)
}

func mergeInstalled(existing Installed, repo, tag string, choice AssetChoice, kind, dir, displayName, scope, digest string, now time.Time) Installed {
	existing.Repo = repo
	existing.Name = repoName(repo)
	existing.Tag = tag
	existing.Asset = choice.Asset.Name
	existing.AssetURL = choice.Asset.BrowserDownloadURL
	existing.Kind = kind
	existing.InstallDir = dir
	existing.DisplayName = displayName
	existing.Scope = scope
	existing.Digest = digest
	if existing.InstalledUTC.IsZero() {
		existing.InstalledUTC = now
	}
	existing.UpdatedUTC = now
	return existing
}

func normalizeMatchName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// defaultDetectApp matches an installed registry application by repository name
// and returns its version, install location and display name.
func defaultDetectApp(repo string) (version, installDir, displayName string) {
	target := normalizeMatchName(repoName(repo))
	if target == "" {
		return "", "", ""
	}
	apps, err := inventory.List()
	if err != nil {
		return "", "", ""
	}
	for _, app := range apps {
		n := normalizeMatchName(app.Name)
		if n == "" {
			continue
		}
		match := n == target
		if !match && len(target) >= 5 && strings.Contains(n, target) {
			match = true
		}
		if !match && len(n) >= 5 && strings.Contains(target, n) {
			match = true
		}
		if !match {
			continue
		}
		if version == "" || compareTag(app.Version, version) > 0 {
			version = app.Version
			displayName = app.Name
			installDir = strings.Trim(strings.TrimSpace(app.InstallLocation), `"`)
			if installDir != "" {
				installDir = filepath.Clean(os.ExpandEnv(installDir))
			}
		}
	}
	return version, installDir, displayName
}

// downloadAsset downloads via the public browser URL first and falls back to the
// GitHub API asset endpoint (Accept: application/octet-stream) when github.com
// is temporarily unreachable.
func (c *Client) downloadAsset(ctx context.Context, asset Asset, dest string) (string, error) {
	digest, err := c.download(ctx, asset.BrowserDownloadURL, dest)
	if err == nil {
		return digest, nil
	}
	firstErr := err
	if asset.URL != "" {
		if d2, e2 := c.download(ctx, asset.URL, dest, "application/octet-stream"); e2 == nil {
			return d2, nil
		}
	}
	return "", firstErr
}

func truncateOutput(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}
