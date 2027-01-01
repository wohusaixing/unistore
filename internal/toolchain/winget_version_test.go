package toolchain

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestParseWingetShowVersion(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want string
	}{
		{"chinese", "已找到 Python 3.12 [Python.Python.3.12]\n版本: 3.12.10\n发布者: Python Software Foundation\n", "3.12.10"},
		{"english", "Found Go [GoLang.Go]\nVersion: 1.27.5\nPublisher: Go\n", "1.27.5"},
		{"missing", "Name: something\nPublisher: x\n", ""},
	}
	for _, tc := range cases {
		if got := parseWingetShowVersion(tc.out); got != tc.want {
			t.Errorf("%s: parseWingetShowVersion()=%q want %q", tc.name, got, tc.want)
		}
	}
}

// Regression: Python 3.12.10 was wrongly reported upgradable to 3.12.16 by an
// upstream list, while winget had no newer package. The winget version must win.
func TestCheckWingetManagedToolsUseWingetLatest(t *testing.T) {
	cases := []struct {
		name       string
		id         string
		toolOut    string
		wingetID   string
		wingetOut  string
		wantVer    string
		wantLatest string
		wantUpdate bool
	}{
		{"python-up-to-date", "python", "Python 3.12.10\n", "Python.Python.3.12", "已找到 Python 3.12 [Python.Python.3.12]\n版本: 3.12.10\n发布者: Python Software Foundation\n", "3.12.10", "3.12.10", false},
		{"python-update", "python", "Python 3.12.10\n", "Python.Python.3.12", "版本: 3.12.11\n", "3.12.10", "3.12.11", true},
		{"go-update", "go", "go version go1.27.5 windows/amd64\n", "GoLang.Go", "Version: 1.28.0\n", "1.27.5", "1.28.0", true},
		{"node-update", "node", "v26.15.1\n", "OpenJS.NodeJS.LTS", "Version: 26.16.0\n", "26.15.1", "26.16.0", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &Service{
				disableNetwork: true, lookPath: fakeLookPath,
				run: func(ctx context.Context, timeout time.Duration, name string, args ...string) (string, int, error) {
					if name == "winget" {
						if len(args) >= 3 && args[0] == "show" && args[1] == "--id" && args[2] == tc.wingetID {
							return tc.wingetOut, 0, nil
						}
						return "", 1, fmt.Errorf("unexpected winget args: %v", args)
					}
					if name == tc.id {
						return tc.toolOut, 0, nil
					}
					return "", 1, nil
				},
			}
			st := svc.Check(context.Background(), tc.id)
			if !st.Installed || st.Version != tc.wantVer || st.Latest != tc.wantLatest || st.UpdateAvailable != tc.wantUpdate || st.CheckError != "" {
				t.Fatalf("unexpected status: %+v", st)
			}
		})
	}
}
