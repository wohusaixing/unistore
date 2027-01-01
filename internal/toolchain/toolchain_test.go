package toolchain

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestParseAndCompareVersion(t *testing.T) {
	cases := map[string]string{
		"rustc 1.100.0 (0ef1bc386 2026-11-09)":           "1.100.0",
		"go version go1.27.5 windows/amd64":              "1.27.5",
		"Python 3.12.10":                                 "3.12.10",
		"pip 25.0.1 from C:\\Python\\Lib\\site-packages": "25.0.1",
		"v24.22.3":        "24.22.3",
		"opencode v2.7.0": "2.7.0",
		"bun-v1.4.5":      "1.4.5",
		"no version here": "",
	}
	for input, want := range cases {
		if got := parseVersion(input); got != want {
			t.Errorf("parseVersion(%q)=%q want %q", input, got, want)
		}
	}
	if compareVersions("1.100.0", "1.101.0") >= 0 || compareVersions("1.101.0", "1.100.0") <= 0 || compareVersions("1.2", "1.2.0") != 0 {
		t.Error("compareVersions ordering is wrong")
	}
	if got := majorMinor("3.12.10"); got != "3.12" {
		t.Errorf("majorMinor=%q", got)
	}
}

func fakeLookPath(name string) (string, error) { return `C:\fake\` + name, nil }

func TestCheckRustParsesRustupCheck(t *testing.T) {
	svc := &Service{
		disableNetwork: true, lookPath: fakeLookPath,
		run: func(ctx context.Context, timeout time.Duration, name string, args ...string) (string, int, error) {
			switch name {
			case "rustc":
				return "rustc 1.100.0 (0ef1bc386 2026-11-09)\n", 0, nil
			case "rustup":
				return "stable-x86_64-pc-windows-msvc - update available: 1.100.0 (0ef) -> 1.101.0 (4fe)\nrustup - update available : 1.29.3 -> 1.29.4\n", 100, nil
			}
			return "", 1, nil
		},
	}
	st := svc.Check(context.Background(), "rust")
	if !st.Installed || st.Version != "1.100.0" || st.Latest != "1.101.0" || !st.UpdateAvailable {
		t.Fatalf("unexpected rust status: %+v", st)
	}
	if !strings.Contains(st.UpgradeCommand, "rustup update stable") {
		t.Errorf("unexpected upgrade command: %q", st.UpgradeCommand)
	}
}

func TestUpgradePipVerifiesNewVersion(t *testing.T) {
	version := "25.0.1"
	svc := &Service{
		disableNetwork: true, lookPath: fakeLookPath,
		run: func(ctx context.Context, timeout time.Duration, name string, args ...string) (string, int, error) {
			if name == "python" && len(args) >= 2 && args[0] == "-m" && args[1] == "pip" {
				if len(args) >= 3 && args[2] == "--version" {
					return fmt.Sprintf("pip %s from C:\\Python\\Lib\\site-packages\\pip (python 3.12)\n", version), 0, nil
				}
				if len(args) >= 4 && args[2] == "install" && args[3] == "--upgrade" {
					version = "26.0"
					return "Successfully installed pip-26.0\n", 0, nil
				}
			}
			return "", 1, nil
		},
	}
	res, err := svc.Upgrade(context.Background(), "pip")
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if res.Status != "verified" || res.FromVersion != "25.0.1" || res.ToVersion != "26.0" {
		t.Fatalf("unexpected pip upgrade result: %+v", res)
	}
	if !strings.Contains(res.Command, "pip install --upgrade pip") {
		t.Errorf("unexpected command: %q", res.Command)
	}
}

func TestMissingToolAndUnknownTool(t *testing.T) {
	svc := &Service{
		disableNetwork: true, lookPath: fakeLookPath,
		run: func(ctx context.Context, timeout time.Duration, name string, args ...string) (string, int, error) {
			return "", -1, fmt.Errorf("exec: %q: executable file not found in %%PATH%%", name)
		},
	}
	st := svc.Check(context.Background(), "claude")
	if st.Installed || st.Version != "" || st.CheckError != "" {
		t.Fatalf("missing tool should be reported as not installed without check error: %+v", st)
	}
	res, err := svc.Upgrade(context.Background(), "claude")
	if err != nil || res.Status != "failed" {
		t.Fatalf("upgrade of missing tool should return failed result: %+v err=%v", res, err)
	}
	if _, err := svc.Upgrade(context.Background(), "nope"); err == nil {
		t.Fatal("unknown tool should return an error")
	}
}
