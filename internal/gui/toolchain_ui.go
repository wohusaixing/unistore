package gui

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"

	"unistore/internal/toolchain"
)

func (a *guiApp) appendToolchainLog(line string) {
	current := a.toolchainLog.Get()
	if strings.TrimSpace(current) == "" || current == "日志：尚无操作。\n" {
		current = ""
	}
	a.toolchainLog.Set(current + "[" + time.Now().Format("15:04:05") + "] " + line + "\n")
}

func toolchainInstalledLabel(t toolchain.Status) (string, s.Attr) {
	if t.Installed {
		return "已安装", s.Of(s.FontSize(13), s.TextColor(s.Palette.Text))
	}
	return "未安装", s.Of(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
}

func toolchainStatusLabel(t toolchain.Status, active string) (string, s.Attr) {
	if active != "" && active == t.ID {
		return "升级中…", s.Of(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(s.Palette.Warning))
	}
	switch {
	case !t.Installed:
		return "未安装", s.Of(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
	case t.CheckError != "":
		return "检查失败", s.Of(s.FontSize(13), s.TextColor(s.Palette.Danger))
	case t.UpdateAvailable:
		return "可升级", s.Of(s.FontSize(13), s.TextColor(s.Palette.Warning))
	default:
		return "已是最新", s.Of(s.FontSize(13), s.TextColor(s.Palette.Accent))
	}
}

func showToolVersion(v string) string {
	if strings.TrimSpace(v) == "" {
		return "(未知)"
	}
	return v
}

func toolchainOutputSnippet(out string, max int) string {
	out = strings.TrimSpace(strings.ReplaceAll(out, "\r\n", "\n"))
	if len(out) <= max {
		return out
	}
	return out[:max] + "…"
}

func toolchainSuggestion(res toolchain.UpgradeResult) string {
	text := strings.ToLower(res.Message + " " + res.Output)
	switch {
	case containsAnyText(text, "找不到可用的升级", "没有可用的较新的包版本", "no applicable update", "no newer package", "2316632107", "0x8a15002b"):
		return "winget 源没有可用的升级（可能未由 winget 安装，或 winget 源版本滞后）；请用官方安装器升级，或运行 winget source update 后重试。"
	case containsAnyText(text, "管理员", "administrator", "elevat", "access is denied", "拒绝访问", "权限", "uac"):
		return "以管理员身份重启 UniStore，或使用一次性管理员服务执行机器级升级。"
	case containsAnyText(text, "timeout", "timed out", "网络", "连接", "download", "下载", "tls", "proxy", "429", "rate limit"):
		return "检查网络/代理后重试；GitHub 限流时可设置 GITHUB_TOKEN。"
	case containsAnyText(text, "not found", "未找到", "path", "无法识别"):
		return "确认该工具已安装并在 PATH 中；必要时先安装或修复环境。"
	case res.ExitCode != 0:
		return "查看上方命令与输出；可在终端手动执行该升级命令以获取完整错误。"
	default:
		return "查看上方命令与输出；若版本未变化，可能已是最新或需要重启终端。"
	}
}

func containsAnyText(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, strings.ToLower(sub)) || strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

var _ = fmt.Sprintf
