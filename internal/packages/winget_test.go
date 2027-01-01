package packages

import (
	"fmt"
	"strings"
	"testing"
)

func sampleList() string {
	row := func(name, id, version, available, source string) string {
		return fmt.Sprintf("%-30s%-28s%-12s%-12s%s", name, id, version, available, source)
	}
	return fmt.Sprintf("%s\n%s\n%s\n%s\n%s\n",
		fmt.Sprintf("%-30s%-28s%-12s%-12s%s", "Name", "Id", "Version", "Available", "Source"),
		"--------------------------------------------------------------------------------",
		row("7-Zip 23.01", "7zip.7zip", "23.01", "24.09", "winget"),
		row("Git", "Git.Git", "2.43.0", "", "winget"),
		row("Visual Studio Code", "Microsoft.VisualStudioCode", "1.95.0", "1.96.0", "winget"),
	)
}

func TestParseTable(t *testing.T) {
	headers, rows := ParseTable(sampleList())
	if len(headers) < 4 {
		t.Fatalf("headers: %v", headers)
	}
	if len(rows) != 3 {
		t.Fatalf("rows: %#v", rows)
	}
	pkgs := packagesFromTable(headers, rows)
	if len(pkgs) != 3 {
		t.Fatalf("packages: %#v", pkgs)
	}
	first := pkgs[0]
	if first.Name != "7-Zip 23.01" || first.ID != "7zip.7zip" || first.Version != "23.01" || first.Available != "24.09" || first.Source != "winget" {
		t.Fatalf("first package: %+v", first)
	}
	if pkgs[1].Available != "" {
		t.Fatalf("Git should have no upgrade: %+v", pkgs[1])
	}
}

func TestParseTableNoHeader(t *testing.T) {
	headers, rows := ParseTable("no table here\n")
	if headers != nil || rows != nil {
		t.Fatalf("expected nil, got %v %v", headers, rows)
	}
}

func TestParseTableSkipsSeparatorsAndControls(t *testing.T) {
	output := "Name     Id           Version\n-----------------------------\nA        a.b          1.0\n\x1b[2K\n"
	headers, rows := ParseTable(output)
	pkgs := packagesFromTable(headers, rows)
	if len(pkgs) != 1 || pkgs[0].Name != "A" || pkgs[0].ID != "a.b" {
		t.Fatalf("packages: %#v", pkgs)
	}
}

func padDisplay(s string, width int) string {
	w := 0
	for _, r := range s {
		if runeDisplayWidth(r) == 2 {
			w += 2
		} else {
			w++
		}
	}
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}

func TestParseTableChineseHeaders(t *testing.T) {
	header := padDisplay("名称", 34) + padDisplay("ID", 20) + padDisplay("版本", 12) + padDisplay("可用", 10) + "源"
	row := padDisplay("PixPin 版本 3.7.4.8", 34) + padDisplay("PixPin.PixPin", 20) + padDisplay("3.7.4.8", 12) + padDisplay("3.8.0", 44) + "winget"
	row = padDisplay("PixPin 版本 3.7.4.8", 34) + padDisplay("PixPin.PixPin", 20) + padDisplay("3.7.4.8", 12) + padDisplay("3.8.0", 10) + "winget"
	_ = row
	output := header + "\n" + strings.Repeat("-", 80) + "\n" + row + "\n"
	headers, rows := ParseTable(output)
	pkgs := packagesFromTable(headers, rows)
	if len(pkgs) != 1 {
		t.Fatalf("packages: %#v headers=%v rows=%v", pkgs, headers, rows)
	}
	if pkgs[0].Name != "PixPin 版本 3.7.4.8" || pkgs[0].ID != "PixPin.PixPin" || pkgs[0].Version != "3.7.4.8" || pkgs[0].Available != "3.8.0" || pkgs[0].Source != "winget" {
		t.Fatalf("package: %+v", pkgs[0])
	}
}

func TestSplitAligned(t *testing.T) {
	cols, starts := splitAligned("Name      Id          Version")
	if len(cols) != 3 {
		t.Fatalf("cols: %v", cols)
	}
	if starts[0] != 0 || starts[1] <= starts[0] || starts[2] <= starts[1] {
		t.Fatalf("starts: %v", starts)
	}
}
