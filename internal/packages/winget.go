package packages

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type Package struct {
	Name      string `json:"name"`
	ID        string `json:"id"`
	Version   string `json:"version,omitempty"`
	Available string `json:"available,omitempty"`
	Source    string `json:"source,omitempty"`
	Match     string `json:"match,omitempty"`
}

type Result struct {
	ExitCode int
	Stdout   string
	Stderr   string
	OK       bool
}

type Winget struct {
	Exe     string
	Timeout time.Duration
}

func NewWinget() *Winget {
	return &Winget{Exe: FindExe(), Timeout: 15 * time.Minute}
}

func FindExe() string {
	if p, err := exec.LookPath("winget"); err == nil {
		return p
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		p := filepath.Join(local, "Microsoft", "WindowsApps", "winget.exe")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func (w *Winget) Available() bool { return w != nil && strings.TrimSpace(w.Exe) != "" }

func (w *Winget) run(ctx context.Context, timeout time.Duration, args ...string) (Result, error) {
	if !w.Available() {
		return Result{ExitCode: -1}, errors.New("winget not found")
	}
	if timeout <= 0 {
		timeout = w.Timeout
	}
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, w.Exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	res := Result{Stdout: stdout.String(), Stderr: stderr.String()}
	if err != nil {
		if errors.Is(cctx.Err(), context.DeadlineExceeded) {
			res.ExitCode = -2
			return res, errors.New("winget 执行超时")
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
			return res, nil
		}
		return res, err
	}
	res.OK = true
	return res, nil
}

func (w *Winget) Search(ctx context.Context, query string) ([]Package, error) {
	res, err := w.run(ctx, 5*time.Minute, "search", "--query", query, "--accept-source-agreements", "--disable-interactivity")
	if err != nil {
		return nil, err
	}
	if !res.OK {
		return nil, errors.New("winget search 失败（exit " + itoa(res.ExitCode) + "）：" + summarizeOutput(res))
	}
	headers, rows := ParseTable(res.Stdout)
	return packagesFromTable(headers, rows), nil
}

func (w *Winget) List(ctx context.Context) ([]Package, error) {
	res, err := w.run(ctx, 5*time.Minute, "list", "--accept-source-agreements", "--disable-interactivity")
	if err != nil {
		return nil, err
	}
	if !res.OK {
		return nil, errors.New("winget list 失败（exit " + itoa(res.ExitCode) + "）：" + summarizeOutput(res))
	}
	headers, rows := ParseTable(res.Stdout)
	return packagesFromTable(headers, rows), nil
}

func (w *Winget) Upgrades(ctx context.Context) ([]Package, error) {
	all, err := w.List(ctx)
	if err != nil {
		return nil, err
	}
	var out []Package
	for _, p := range all {
		if strings.TrimSpace(p.Available) == "" || strings.EqualFold(strings.TrimSpace(p.Available), "unknown") {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

func (w *Winget) IsInstalled(ctx context.Context, id string) (bool, error) {
	all, err := w.List(ctx)
	if err != nil {
		return false, err
	}
	for _, p := range all {
		if strings.EqualFold(strings.TrimSpace(p.ID), strings.TrimSpace(id)) {
			return true, nil
		}
	}
	return false, nil
}

func normalizeScope(scope string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "", "any":
		return "", nil
	case "user", "machine":
		return strings.ToLower(strings.TrimSpace(scope)), nil
	default:
		return "", errors.New("winget scope must be user, machine or empty")
	}
}

func (w *Winget) Install(ctx context.Context, id, version, source, scope string) (Result, error) {
	if strings.TrimSpace(id) == "" {
		return Result{}, errors.New("winget package id is required")
	}
	scope, err := normalizeScope(scope)
	if err != nil {
		return Result{}, err
	}
	args := []string{"install", "--id", id, "--exact", "--silent", "--accept-package-agreements", "--accept-source-agreements", "--disable-interactivity"}
	if strings.TrimSpace(version) != "" {
		args = append(args, "--version", version)
	}
	if strings.TrimSpace(source) != "" {
		args = append(args, "--source", source)
	}
	if scope != "" {
		args = append(args, "--scope", scope)
	}
	return w.run(ctx, 0, args...)
}

func (w *Winget) Upgrade(ctx context.Context, id, version, source, scope string) (Result, error) {
	if strings.TrimSpace(id) == "" {
		return Result{}, errors.New("winget package id is required")
	}
	scope, err := normalizeScope(scope)
	if err != nil {
		return Result{}, err
	}
	args := []string{"upgrade", "--id", id, "--exact", "--silent", "--accept-package-agreements", "--accept-source-agreements", "--disable-interactivity"}
	if strings.TrimSpace(version) != "" {
		args = append(args, "--version", version)
	}
	if strings.TrimSpace(source) != "" {
		args = append(args, "--source", source)
	}
	if scope != "" {
		args = append(args, "--scope", scope)
	}
	return w.run(ctx, 0, args...)
}

func (w *Winget) Uninstall(ctx context.Context, id string, silent bool) (Result, error) {
	if strings.TrimSpace(id) == "" {
		return Result{}, errors.New("winget package id is required")
	}
	args := []string{"uninstall", "--id", id, "--exact", "--accept-source-agreements", "--disable-interactivity"}
	if silent {
		args = append(args, "--silent")
	}
	return w.run(ctx, 0, args...)
}

// ParseTable parses winget's aligned text table into a header list and data rows.
// Column boundaries come from the header line; winget truncates cells to column widths.
func ParseTable(output string) ([]string, [][]string) {
	clean := stripControl(output)
	lines := strings.Split(strings.ReplaceAll(clean, "\r\n", "\n"), "\n")
	headerIndex := -1
	var headers []string
	var starts []int
	for i, line := range lines {
		if !looksLikeHeader(line) {
			continue
		}
		cols, positions := splitAlignedDisplay(line)
		if len(cols) >= 2 {
			headers, starts = cols, positions
			headerIndex = i
			break
		}
	}
	if headerIndex < 0 {
		return nil, nil
	}
	var rows [][]string
	for _, line := range lines[headerIndex+1:] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if isSeparator(trimmed) || strings.HasPrefix(trimmed, "-") && strings.Trim(trimmed, "- ") == "" {
			continue
		}
		if strings.Contains(trimmed, "█") || strings.Contains(trimmed, "Esc") {
			continue
		}
		row := sliceByDisplay(line, starts)
		if len(row) > 0 && row[0] != "" {
			rows = append(rows, row)
		}
	}
	return headers, rows
}

func runeDisplayWidth(r rune) int {
	switch {
	case r >= 0x1100 && r <= 0x115F,
		r >= 0x2E80 && r <= 0xA4CF,
		r >= 0xAC00 && r <= 0xD7A3,
		r >= 0xF900 && r <= 0xFAFF,
		r >= 0xFE30 && r <= 0xFE4F,
		r >= 0xFF00 && r <= 0xFF60,
		r >= 0xFFE0 && r <= 0xFFE6,
		r >= 0x20000 && r <= 0x3FFFD:
		return 2
	}
	return 1
}

func splitAlignedDisplay(line string) ([]string, []int) {
	runes := []rune(line)
	var cols []string
	var starts []int
	i, cell := 0, 0
	for i < len(runes) {
		for i < len(runes) && runes[i] == ' ' {
			cell++
			i++
		}
		if i >= len(runes) {
			break
		}
		start := cell
		startIdx := i
		for i < len(runes) && !(runes[i] == ' ' && i+1 < len(runes) && runes[i+1] == ' ') {
			cell += runeDisplayWidth(runes[i])
			i++
		}
		cols = append(cols, strings.TrimSpace(string(runes[startIdx:i])))
		starts = append(starts, start)
		for i < len(runes) && runes[i] == ' ' {
			cell++
			i++
		}
	}
	return cols, starts
}

func sliceByDisplay(line string, starts []int) []string {
	runes := []rune(line)
	cellOf := make([]int, len(runes)+1)
	cell := 0
	for i, r := range runes {
		cellOf[i] = cell
		cell += runeDisplayWidth(r)
	}
	cellOf[len(runes)] = cell
	row := make([]string, len(starts))
	for col, start := range starts {
		end := cell + 1
		if col+1 < len(starts) {
			end = starts[col+1]
		}
		s := 0
		for s < len(runes) && cellOf[s] < start {
			s++
		}
		e := s
		for e < len(runes) && cellOf[e] < end {
			e++
		}
		row[col] = strings.TrimSpace(string(runes[s:e]))
	}
	return row
}

func splitAligned(line string) ([]string, []int) {
	var cols []string
	var starts []int
	i := 0
	for i < len(line) {
		for i < len(line) && line[i] == ' ' {
			i++
		}
		if i >= len(line) {
			break
		}
		start := i
		for i < len(line) && !(line[i] == ' ' && i+1 < len(line) && line[i+1] == ' ') {
			i++
		}
		cols = append(cols, strings.TrimSpace(line[start:i]))
		starts = append(starts, start)
		for i < len(line) && line[i] == ' ' {
			i++
		}
	}
	return cols, starts
}

func isSeparator(trimmed string) bool {
	for _, r := range trimmed {
		if r != '-' && r != ' ' && r != '─' && r != '━' {
			return false
		}
	}
	return true
}

func looksLikeHeader(line string) bool {
	lower := strings.ToLower(line)
	if !strings.Contains(lower, "id") {
		return false
	}
	for _, name := range []string{"name", "名称", "nom", "名前", "название"} {
		if strings.Contains(lower, name) {
			return true
		}
	}
	return false
}

func packagesFromTable(headers []string, rows [][]string) []Package {
	index := map[string]int{}
	for i, h := range headers {
		index[strings.ToLower(strings.TrimSpace(h))] = i
	}
	cell := func(row []string, names ...string) string {
		for _, name := range names {
			if i, ok := index[name]; ok && i < len(row) {
				return row[i]
			}
		}
		return ""
	}
	var out []Package
	for _, row := range rows {
		p := Package{
			Name:      cell(row, "name", "名称"),
			ID:        cell(row, "id"),
			Version:   cell(row, "version", "版本"),
			Available: cell(row, "available", "可用"),
			Source:    cell(row, "source", "源"),
			Match:     cell(row, "match", "匹配"),
		}
		if p.Name == "" || p.ID == "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

func summarizeOutput(res Result) string {
	text := strings.TrimSpace(res.Stdout)
	if text == "" {
		text = strings.TrimSpace(res.Stderr)
	}
	if len(text) > 2000 {
		text = text[:2000]
	}
	return text
}

func stripControl(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' || r >= 32 {
			return r
		}
		return -1
	}, s)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
