package gui

import (
	"strings"
	"testing"
)

func TestUpgradeFailureAdviceClassification(t *testing.T) {
	cases := []struct {
		name    string
		message string
		code    int
		want    string
	}{
		{"uninstall-1603", "winget upgrade 失败：正在启动程序包卸载... 卸载失败，退出代码为: 1603", 2316632112, "1603"},
		{"network", "执行此命令时发生意外错误：InternetOpenUrl() failed. 0x80072efd : 无法与服务器建立连接", 2147954429, "网络"},
		{"hash-mismatch", "winget upgrade 失败：安装程序哈希不匹配。", 2316632081, "哈希"},
		{"no-update", "升级命令退出码 2316632107：找不到可用的升级。配置的源中没有可用的较新的包版本。", 2316632107, "winget"},
		{"permission", "access is denied; 拒绝访问", 5, "管理员"},
		{"generic-exit", "something unexpected happened", 42, "退出码 42"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := upgradeFailureAdvice(tc.message, tc.code)
			if !strings.Contains(got, tc.want) {
				t.Errorf("advice=%q want substring %q", got, tc.want)
			}
		})
	}
}

func TestSummarizeUpgradeFailureAdviceDeduplicates(t *testing.T) {
	got := summarizeUpgradeFailureAdvice([]string{"A", "A", " ", "B", "A", "C"})
	if got != "A\nB\nC" {
		t.Fatalf("summary=%q want A\\nB\\nC", got)
	}
	if empty := summarizeUpgradeFailureAdvice(nil); empty != "" {
		t.Fatalf("nil summary=%q", empty)
	}
}
