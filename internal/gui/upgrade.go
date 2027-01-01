package gui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"unistore/internal/githubreleases"
	"unistore/internal/toolchain"
)

type residualRow struct {
	ID       string
	App      string
	Action   string
	Category string
	Name     string
	Message  string
	BackupID string
}

func (a *guiApp) upgradePane() {
	ui.Column().Style(paneStyle).Children(func() {
		ui.Row().Style(rowStyle).Children(func() {
			ui.Text("升级与工具链").Style(sectionStyle)
			ui.Text("Rust / Go / Python / pip / uv / Node / npm / Bun / OpenCode / Claude Code").Style(smallStyle)
			ui.Spacer()
			ui.Button("检查工具链更新").OnClick(func() { a.loadToolchains(ui.Current()) })
			ui.Button("升级所选工具链").OnClick(func() { a.upgradeSelectedTools(ui.Current()) })
			ui.Button("可升级软件").OnClick(func() { a.openSoftwareUpdates(ui.Current()) })
			ui.Button("清空日志").OnClick(func() { a.toolchainLog.Set("日志：尚无操作。\n") })
		})
		ui.Table(a.toolchains, func(t toolchain.Status) string { return t.ID }, []ui.TableColumn{
			selectionTableColumn(),
			{Title: "工具", Width: 190, Sortable: true},
			{Title: "已安装", Width: 100},
			{Title: "已装版本", Width: 110},
			{Title: "最新版本", Width: 110},
			{Title: "状态", Width: 130},
			{Title: "升级命令 / 说明", Sortable: true},
		}, func(t toolchain.Status, col int) {
			switch col {
			case 0:
				selectionCell(a.selectedTools, t.ID, t.Name)
			case 1:
				ui.Text(t.Name + "  (" + t.ID + ")").Style(s.NoWrap(true))
			case 2:
				label, style := toolchainInstalledLabel(t)
				ui.Text(label).Style(style)
			case 3:
				ui.Text(t.Version)
			case 4:
				ui.Text(t.Latest)
			case 5:
				// The active upgrade is shown by toolchainProgress; reading
				// toolchainActive here would read a signal once during cell
				// construction (MyGo warning) and never update.
				label, style := toolchainStatusLabel(t, "")
				ui.Text(label).Style(style)
			case 6:
				text := t.UpgradeCommand
				if t.CheckError != "" {
					text = t.CheckError
				}
				if t.Path != "" && text == "" {
					text = t.Path
				}
				ui.Text(text).Style(s.NoWrap(true))
			}
		}).SelectMany(a.selectedTools).HeaderCell(selectionHeaderCell(a.selectedTools, a.toolSelectionIDs)).RowLabel(func(t toolchain.Status) string { return t.Name }).Label("工具链与 CLI").Style(fillList).Scrollbars(true).ScrollbarAxes(true, true)
		ui.Text(a.toolchainProgress).Style(s.Of(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent)))
		ui.Row().Style(rowStyle).Children(func() {
			ui.Text("升级日志（实时）").Style(sectionStyle)
			ui.Text("记录每项命令、结果、输出和失败建议").Style(smallStyle)
		})
		ui.TextArea(a.toolchainLog).Style(s.Of(s.Height(180), s.Width(s.Fill)))
		ui.Text(a.toolchainMsg).Style(smallStyle)
	})
}

func (a *guiApp) loadToolchains(c *ui.Context) {
	a.status.Set("正在检查工具链版本 …")
	a.toolchainMsg.Set("检查中（部分工具会访问网络）…")
	a.toolchainProgress.Set("正在检查工具链：读取本机版本并查询最新版本 …")
	a.appendToolchainLog("开始检查工具链更新（Rust/Go/Python/pip/uv/Node/npm/Bun/OpenCode/Claude Code）。")
	go func() {
		rows := a.core.Toolchains.List(context.Background())
		c.Post(func() {
			a.toolchains.Set(rows)
			updates, installed, checkErrors := 0, 0, 0
			for _, row := range rows {
				if row.Installed {
					installed++
				}
				if row.UpdateAvailable {
					updates++
				}
				if row.CheckError != "" {
					checkErrors++
					a.appendToolchainLog(fmt.Sprintf("检查失败 %s：%s", row.Name, row.CheckError))
				}
			}
			summary := fmt.Sprintf("共 %d 个工具，已安装 %d 个，可升级 %d 个，检查失败 %d 个；勾选后点击“升级所选工具链”。", len(rows), installed, updates, checkErrors)
			a.toolchainMsg.Set(summary)
			a.toolchainProgress.Set(fmt.Sprintf("检查完成：%d 个可升级，%d 个检查失败", updates, checkErrors))
			a.appendToolchainLog(summary)
			if checkErrors > 0 {
				a.appendToolchainLog("检查失败通常是网络/限流或命令不可用；可查看“升级命令/说明”列，或点击“检查工具链更新”重试。")
			}
			a.status.Set(fmt.Sprintf("工具链检查完成：%d 个可升级", updates))
		})
	}()
}

func (a *guiApp) upgradeSelectedTools(c *ui.Context) {
	keys := a.selectedTools.Keys()
	byID := map[string]toolchain.Status{}
	for _, row := range a.toolchains.Get() {
		byID[row.ID] = row
	}
	var targets []string
	var names []string
	for _, id := range keys {
		if row, ok := byID[id]; ok && row.Installed && row.UpdateAvailable {
			targets = append(targets, id)
			names = append(names, row.Name)
		}
	}
	if len(targets) == 0 {
		c.Toast("请勾选已安装且有更新的工具链")
		return
	}
	total := len(targets)
	a.status.Set(fmt.Sprintf("正在升级 %d 个工具链 …", total))
	a.toolchainProgress.Set(fmt.Sprintf("准备升级 %d 个工具…", total))
	a.appendToolchainLog(fmt.Sprintf("准备升级 %d 个工具：%s", total, strings.Join(names, "、")))
	go func() {
		succeeded, failed := 0, 0
		lastAdvice := ""
		for i, id := range targets {
			idx := i
			target := id
			row := byID[id]
			c.Post(func() {
				a.toolchainActive.Set(target)
				a.toolchainProgress.Set(fmt.Sprintf("正在升级 %d/%d：%s（%s → %s）…", idx+1, total, row.Name, showToolVersion(row.Version), showToolVersion(row.Latest)))
				a.appendToolchainLog(fmt.Sprintf("开始 %d/%d：%s（%s → %s）；命令：%s", idx+1, total, row.Name, showToolVersion(row.Version), showToolVersion(row.Latest), row.UpgradeCommand))
			})
			res, err := a.core.Toolchains.Upgrade(context.Background(), target)
			if err == nil && (res.Status == "verified" || res.Status == "up-to-date") {
				succeeded++
			} else {
				failed++
			}
			advice := ""
			if err != nil {
				advice = toolchainSuggestion(toolchain.UpgradeResult{Status: "failed", ExitCode: -1, Message: err.Error()})
			} else if res.Status != "verified" && res.Status != "up-to-date" {
				advice = toolchainSuggestion(res)
			}
			if advice != "" {
				lastAdvice = advice
			}
			c.Post(func() {
				a.toolchainActive.Set("")
				if err != nil {
					a.appendToolchainLog(fmt.Sprintf("失败 %s：%v", row.Name, err))
					progress := "升级失败：" + row.Name
					if advice != "" {
						a.appendToolchainLog("  建议：" + advice)
						progress += "。建议：" + advice
					}
					a.toolchainProgress.Set(progress)
					return
				}
				a.appendToolchainLog(fmt.Sprintf("结果 %s：%s；%s → %s；退出码 %d", row.Name, res.Status, showToolVersion(res.FromVersion), showToolVersion(res.ToVersion), res.ExitCode))
				if strings.TrimSpace(res.Command) != "" {
					a.appendToolchainLog("  命令：" + res.Command)
				}
				if strings.TrimSpace(res.Message) != "" {
					a.appendToolchainLog("  说明：" + res.Message)
				}
				if strings.TrimSpace(res.Output) != "" {
					a.appendToolchainLog("  输出：" + toolchainOutputSnippet(res.Output, 900))
				}
				if advice != "" {
					a.appendToolchainLog("  建议：" + advice)
				}
				switch res.Status {
				case "verified":
					a.toolchainProgress.Set(fmt.Sprintf("已完成 %s：%s → %s", row.Name, showToolVersion(res.FromVersion), showToolVersion(res.ToVersion)))
				case "up-to-date":
					a.toolchainProgress.Set(fmt.Sprintf("%s 已是最新：%s", row.Name, showToolVersion(res.ToVersion)))
				default:
					progress := fmt.Sprintf("升级未完成：%s（%s）", row.Name, res.Status)
					if advice != "" {
						progress += "。建议：" + advice
					}
					a.toolchainProgress.Set(progress)
				}
				if res.Status == "verified" || res.Status == "up-to-date" {
					rows := a.toolchains.Get()
					for j := range rows {
						if rows[j].ID == target {
							if res.ToVersion != "" {
								rows[j].Version = res.ToVersion
								rows[j].Latest = res.ToVersion
							}
							rows[j].UpdateAvailable = false
							rows[j].CheckError = ""
						}
					}
					a.toolchains.Set(rows)
				}
				a.loadAudit(c)
			})
		}
		c.Post(func() {
			a.toolchainActive.Set("")
			summary := fmt.Sprintf("升级结束：成功 %d，失败 %d，共 %d 个；详细命令/结果/建议见上方日志。", succeeded, failed, total)
			progress := summary
			if failed > 0 && lastAdvice != "" {
				progress = fmt.Sprintf("升级结束：成功 %d，失败 %d；最近失败建议：%s", succeeded, failed, lastAdvice)
				summary = progress
			}
			a.toolchainProgress.Set(progress)
			a.toolchainMsg.Set(summary)
			a.appendToolchainLog(summary)
			a.status.Set(summary)
			a.selectedTools.Clear()
			a.loadAudit(c)
		})
	}()
}

func (a *guiApp) runInstallAny(c *ui.Context) {
	id := strings.TrimSpace(a.installID.Get())
	if id == "" {
		c.Toast("请输入包 ID / owner/repo / 官网 manifest id")
		return
	}
	version := strings.TrimSpace(a.installVersion.Get())
	scope := "user"
	if a.installScope.Get() == 1 {
		scope = "machine"
	}
	source := a.installSource.Get()
	a.status.Set("正在处理 " + id + " …")
	a.softwareMessage.Set(fmt.Sprintf("[%s / %s] 正在处理 %s …", sourceLabel(source), scopeLabel(scope), id))
	go func() {
		var status, message string
		switch source {
		case 1:
			res, err := a.core.Github.Install(context.Background(), githubreleases.InstallRequest{Repo: id, Version: version, Scope: scope})
			if err != nil {
				status, message = "failed", err.Error()
			} else {
				status, message = res.Status, fmt.Sprintf("%s -> %s：%s", res.FromTag, res.ToTag, res.Message)
			}
		case 2:
			channel := version
			if channel == "" {
				channel = "stable"
			}
			res, err := a.core.Official.Install(context.Background(), id, channel, scope, false)
			if err != nil {
				status, message = "failed", err.Error()
			} else {
				status, message = res.Status, fmt.Sprintf("%s -> %s：%s", res.FromVersion, res.ToVersion, res.Message)
			}
		default:
			res, err := a.core.Software.Install(context.Background(), id, version, "", scope)
			if err != nil {
				status, message = "failed", err.Error()
			} else {
				status, message = res.Status, res.Message
			}
		}
		c.Post(func() {
			a.status.Set(status + "：" + message)
			a.softwareMessage.Set(fmt.Sprintf("[来源 %s / 范围 %s] %s：%s", sourceLabel(source), scopeLabel(scope), status, message))
			if status == "verified" || status == "up-to-date" {
				a.loadApps(c)
				a.loadSources(c)
				a.loadAudit(c)
			}
		})
	}()
}

func sourceLabel(source int) string {
	switch source {
	case 1:
		return "GitHub"
	case 2:
		return "官网"
	default:
		return "Winget"
	}
}

func scopeLabel(scope string) string {
	if scope == "machine" {
		return "所有用户"
	}
	return "当前用户"
}

func (a *guiApp) openDiskLocation(c *ui.Context) {
	keys := a.selectedDisk.Keys()
	if len(keys) == 0 {
		c.Toast("请先在列表中选中一个目录或文件")
		return
	}
	path := keys[0]
	var cmd *exec.Cmd
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		cmd = exec.Command("explorer.exe", path)
	} else {
		cmd = exec.Command("explorer.exe", "/select,"+path)
	}
	if err := cmd.Start(); err != nil {
		c.Toast("无法打开资源管理器：" + err.Error())
		return
	}
	a.status.Set("已在资源管理器中打开：" + path)
}

func residualActionLabel(action string) string {
	switch action {
	case "cleaned":
		return "已清理"
	case "planned":
		return "演练"
	case "skipped":
		return "未清理"
	case "failed":
		return "失败"
	default:
		return action
	}
}

func residualActionStyle(action string) s.Attr {
	switch action {
	case "cleaned":
		return s.TextColor(s.Palette.Accent)
	case "failed":
		return s.TextColor(s.Palette.Danger)
	default:
		return smallStyle
	}
}
