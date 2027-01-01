package gui

import (
	"fmt"
	"strings"
)

// upgradeFailureAdvice turns common winget/installer failures into one
// actionable suggestion. It only adds advice; the full winget output is still
// kept in the upgrade log and audit log.
func upgradeFailureAdvice(message string, exitCode int) string {
	text := strings.ToLower(message)
	switch {
	case containsAnyText(text, "哈希不匹配", "hash mismatch", "installer hash", "2316632081", "0x8a150011"):
		return "安装包哈希与 winget 清单不一致（厂商更新了安装包或清单滞后）；不要跳过安全校验，请等待 winget 源更新，或从官网手动下载安装包升级。"
	case containsAnyText(text, "internetopenurl", "0x80072efd", "无法与服务器建立连接", "connection", "timed out", "timeout", "网络", "download", "下载失败"):
		return "下载阶段网络/代理连接失败；检查网络或代理后重试（其余软件可继续升级）。"
	case containsAnyText(text, "退出代码为: 1603", "exit code 1603", "1603", "卸载失败", "安装程序错误"):
		return "安装/卸载程序内部失败（常见为 MSI 1603）；可能需以管理员身份运行，或先手动修复/卸载旧版本后再重试。"
	case containsAnyText(text, "2316632107", "0x8a15002b", "找不到可用的升级", "没有可用的较新的包版本", "no applicable update"):
		return "winget 源没有可用升级（安装来源与 winget 不一致或清单滞后）；请用官网/原安装器升级。"
	case containsAnyText(text, "管理员", "administrator", "elevat", "access is denied", "拒绝访问", "权限", "uac"):
		return "需要管理员权限；请以管理员身份重启 UniStore 或确认 UAC 提示后重试。"
	case exitCode != 0:
		return fmt.Sprintf("winget/安装器退出码 %d；查看日志中的完整输出，必要时在终端手动执行同一命令重试。", exitCode)
	default:
		return "查看日志中的完整 winget 输出；可在终端手动重试或改用官网安装包。"
	}
}

// summarizeUpgradeFailureAdvice removes duplicate advice while preserving the
// order in which failures happened.
func summarizeUpgradeFailureAdvice(advice []string) string {
	seen := map[string]bool{}
	out := make([]string, 0, len(advice))
	for _, a := range advice {
		a = strings.TrimSpace(a)
		if a == "" || seen[a] {
			continue
		}
		seen[a] = true
		out = append(out, a)
	}
	return strings.Join(out, "\n")
}
