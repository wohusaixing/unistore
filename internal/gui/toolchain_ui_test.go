package gui

import (
	"strings"
	"testing"

	"unistore/internal/toolchain"
)

func TestToolchainSuggestionWingetNoApplicableUpdate(t *testing.T) {
	res := toolchain.UpgradeResult{
		Status:   "failed",
		ExitCode: 2316632107,
		Message:  "升级命令退出码 2316632107：找不到可用的升级。\n配置的源中没有可用的较新的包版本。",
	}
	got := toolchainSuggestion(res)
	if !strings.Contains(got, "winget") || !strings.Contains(got, "官方安装器") || !strings.Contains(got, "winget source update") {
		t.Fatalf("unexpected advice for winget no-applicable-update: %q", got)
	}
}
