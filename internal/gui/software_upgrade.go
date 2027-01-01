package gui

import (
	"context"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"unistore/internal/packages"
)

type softwareUpgradeRow struct {
	ID        string
	Name      string
	Version   string
	Available string
	Source    string
	Status    string
	Message   string
	Advice    string
}

const (
	softwareUpgradePending    = "待升级"
	softwareUpgradeRunning    = "升级中…"
	softwareUpgradeVerified   = "已完成"
	softwareUpgradeUnverified = "未核验"
	softwareUpgradeFailed     = "失败"
)

func softwareUpgradeRowsFromPackages(rows []packages.Package) []softwareUpgradeRow {
	out := make([]softwareUpgradeRow, 0, len(rows))
	for _, p := range rows {
		out = append(out, softwareUpgradeRow{
			ID:        p.ID,
			Name:      p.Name,
			Version:   p.Version,
			Available: p.Available,
			Source:    p.Source,
			Status:    softwareUpgradePending,
		})
	}
	return out
}

func softwareUpgradeStatusLabel(status string) (string, s.Attr) {
	switch status {
	case softwareUpgradeRunning:
		return status, s.Of(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(s.Palette.Warning))
	case softwareUpgradeVerified:
		return status, s.Of(s.FontSize(13), s.TextColor(s.Palette.Accent))
	case softwareUpgradeFailed:
		return status, s.Of(s.FontSize(13), s.TextColor(s.Palette.Danger))
	case softwareUpgradeUnverified:
		return status, s.Of(s.FontSize(13), s.TextColor(s.Palette.Warning))
	default:
		if status == "" {
			status = softwareUpgradePending
		}
		return status, s.Of(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
	}
}

func softwareUpgradeSnippet(text string, max int) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	text = strings.ReplaceAll(text, "\n", " ")
	if len(text) <= max {
		return text
	}
	return text[:max] + "…"
}

// selectedSoftwareUpgradeTargets filters the selected IDs against the current
// update table, preserving table order and skipping rows already completed or
// currently running.
func selectedSoftwareUpgradeTargets(rows []softwareUpgradeRow, keys []string) []softwareUpgradeRow {
	wanted := make(map[string]bool, len(keys))
	for _, key := range keys {
		wanted[key] = true
	}
	out := make([]softwareUpgradeRow, 0, len(keys))
	for _, row := range rows {
		if row.ID == "" || !wanted[row.ID] {
			continue
		}
		if row.Status == softwareUpgradeVerified || row.Status == softwareUpgradeRunning {
			continue
		}
		out = append(out, row)
	}
	return out
}

func updateSoftwareUpgradeRow(rows []softwareUpgradeRow, id, status, message, version, advice string) []softwareUpgradeRow {
	out := make([]softwareUpgradeRow, len(rows))
	copy(out, rows)
	for i := range out {
		if out[i].ID != id {
			continue
		}
		out[i].Status = status
		out[i].Message = message
		out[i].Advice = advice
		if version != "" {
			out[i].Version = version
		}
		break
	}
	return out
}

func (a *guiApp) appendSoftwareUpgradeLog(line string) {
	current := a.upgradeLog.Get()
	if strings.TrimSpace(current) == "" || current == "日志：尚无操作。\n" {
		current = ""
	}
	a.upgradeLog.Set(current + "[" + time.Now().Format("15:04:05") + "] " + line + "\n")
}

func (a *guiApp) upgradableAppsPane() {
	ui.Column().Style(s.Of(s.Grow(1), s.Height(0), s.Gap(12))).Children(func() {
		ui.Row().Style(rowStyle).Children(func() {
			ui.Text("可升级软件").Style(sectionStyle)
			ui.Text("检查出有更新的软件后，直接勾选并点击“升级所选软件”，无需填写包 ID").Style(smallStyle)
			ui.Spacer()
			ui.Button("检查软件更新").OnClick(func() { a.loadUpgrades(ui.Current()) })
			ui.Button("全选").OnClick(func() { a.selectAllUpgrades(ui.Current()) })
			ui.Button("清空选择").OnClick(func() { a.selectedUpgrades.Clear() })
			ui.Button("升级所选软件").OnClick(func() { a.upgradeSelectedSoftware(ui.Current()) })
		})
		ui.Table(a.upgradeRows, func(row softwareUpgradeRow) string { return row.ID }, []ui.TableColumn{
			selectionTableColumn(),
			{Title: "名称", Sortable: true},
			{Title: "当前版本", Width: 120},
			{Title: "新版本", Width: 120},
			{Title: "状态", Width: 120},
			{Title: "结果 / 说明", Width: 300},
			{Title: "包 ID / 来源", Width: 260, Sortable: true},
		}, func(row softwareUpgradeRow, col int) {
			switch col {
			case 0:
				selectionCell(a.selectedUpgrades, row.ID, row.Name)
			case 1:
				ui.Text(row.Name).Style(s.NoWrap(true))
			case 2:
				ui.Text(showToolVersion(row.Version))
			case 3:
				ui.Text(showToolVersion(row.Available))
			case 4:
				label, style := softwareUpgradeStatusLabel(row.Status)
				ui.Text(label).Style(style)
			case 5:
				ui.Text(row.Message).Style(s.NoWrap(true))
			case 6:
				text := row.ID
				if row.Source != "" {
					text += " · " + row.Source
				}
				ui.Text(text).Style(s.NoWrap(true))
			}
		}).SelectMany(a.selectedUpgrades).HeaderCell(selectionHeaderCell(a.selectedUpgrades, a.upgradeSelectionIDs)).RowLabel(func(row softwareUpgradeRow) string { return row.Name }).Label("可升级软件").Style(fillList).Scrollbars(true).ScrollbarAxes(true, true)
		ui.Text(a.upgradeProgress).Style(s.Of(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent)))
		ui.Text(a.upgradeMsg).Style(smallStyle)
		ui.Row().Style(rowStyle).Children(func() {
			ui.Text("升级日志（实时）").Style(sectionStyle)
			ui.Text("记录每项升级结果、回读消息和错误").Style(smallStyle)
		})
		ui.TextArea(a.upgradeLog).Style(s.Of(s.Height(110), s.Width(s.Fill)))
	})
}

func (a *guiApp) openSoftwareUpdates(c *ui.Context) {
	a.tab.Set(0)
	a.softwareView.Set(1)
	a.loadUpgrades(c)
}

func (a *guiApp) selectAllUpgrades(c *ui.Context) {
	rows := a.upgradeRows.Get()
	if len(rows) == 0 {
		c.Toast("请先点击“检查软件更新”")
		return
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.ID != "" && row.Status != softwareUpgradeVerified {
			ids = append(ids, row.ID)
		}
	}
	a.selectedUpgrades.Replace(ids...)
	a.upgradeProgress.Set(fmt.Sprintf("已全选 %d 个可升级软件；点击“升级所选软件”开始升级。", len(ids)))
}

func (a *guiApp) loadUpgrades(c *ui.Context) {
	if a.upgradeBusy.Get() {
		c.Toast("软件升级正在进行中，请等待完成")
		return
	}
	a.softwareView.Set(1)
	a.status.Set("正在检查可升级软件 …")
	a.upgradeProgress.Set("正在读取 Winget 可升级列表 …")
	a.upgradeMsg.Set("检查中：正在运行 winget upgrade 列表，请稍候。")
	a.appendSoftwareUpgradeLog("开始检查可升级软件（winget 可升级列表）。")
	go func() {
		rows, err := a.core.Software.Upgrades(context.Background())
		c.Post(func() {
			if err != nil {
				a.status.Set("检查软件更新失败：" + err.Error())
				a.upgradeProgress.Set("检查失败：" + err.Error())
				a.upgradeMsg.Set("无法读取可升级列表；请确认 winget 可用并检查网络/代理。")
				a.appendSoftwareUpgradeLog("检查失败：" + err.Error())
				return
			}
			out := softwareUpgradeRowsFromPackages(rows)
			a.upgradeRows.Set(out)
			a.selectedUpgrades.Clear()
			if len(out) == 0 {
				a.upgradeProgress.Set("检查完成：没有可升级的软件。")
				a.upgradeMsg.Set("所有通过 winget 管理的软件都是最新版本。")
				a.status.Set("没有可升级的软件")
				a.appendSoftwareUpgradeLog("检查完成：0 个可升级软件。")
				return
			}
			a.upgradeProgress.Set(fmt.Sprintf("检查完成：发现 %d 个可升级软件；勾选后点击“升级所选软件”。", len(out)))
			a.upgradeMsg.Set("列表默认未勾选；可点“全选”或逐项选择，再点“升级所选软件”。升级后会回读版本并写入审计日志。")
			a.status.Set(fmt.Sprintf("%d 个可升级软件", len(out)))
			a.appendSoftwareUpgradeLog(fmt.Sprintf("检查完成：发现 %d 个可升级软件。", len(out)))
		})
	}()
}

func (a *guiApp) upgradeSelectedSoftware(c *ui.Context) {
	if a.upgradeBusy.Get() {
		c.Toast("软件升级正在进行中，请等待完成")
		return
	}
	rows := a.upgradeRows.Get()
	if len(rows) == 0 {
		c.Toast("请先点击“检查软件更新”读取可升级列表")
		return
	}
	targets := selectedSoftwareUpgradeTargets(rows, a.selectedUpgrades.Keys())
	if len(targets) == 0 {
		c.Toast("请先勾选要升级的软件")
		return
	}
	names := make([]string, 0, len(targets))
	for _, row := range targets {
		names = append(names, row.Name)
	}
	total := len(targets)
	a.upgradeBusy.Set(true)
	a.status.Set(fmt.Sprintf("正在升级 %d 个软件 …", total))
	a.upgradeProgress.Set(fmt.Sprintf("准备升级 %d 个软件…", total))
	a.upgradeMsg.Set("升级过程中会逐项回读版本；请保持窗口打开。")
	a.appendSoftwareUpgradeLog(fmt.Sprintf("准备升级 %d 个软件：%s", total, strings.Join(names, "、")))
	go func() {
		succeeded, failed := 0, 0
		var failureAdvice []string
		for i, target := range targets {
			idx := i
			row := target
			c.Post(func() {
				a.upgradeRows.Set(updateSoftwareUpgradeRow(a.upgradeRows.Get(), row.ID, softwareUpgradeRunning, "", "", ""))
				a.upgradeProgress.Set(fmt.Sprintf("正在升级 %d/%d：%s（%s → %s）…", idx+1, total, row.Name, showToolVersion(row.Version), showToolVersion(row.Available)))
				a.appendSoftwareUpgradeLog(fmt.Sprintf("开始 %d/%d：%s（%s，%s → %s）", idx+1, total, row.Name, row.ID, showToolVersion(row.Version), showToolVersion(row.Available)))
			})
			res, err := a.core.Software.Upgrade(context.Background(), row.ID, "", "", "")
			status, message, newVersion, exitCode := softwareUpgradePending, "", "", -1
			if err != nil {
				status = softwareUpgradeFailed
				message = err.Error()
			} else {
				exitCode = res.ExitCode
				switch res.Status {
				case "verified":
					status = softwareUpgradeVerified
					message = res.Message
					newVersion = row.Available
				case "unverified":
					status = softwareUpgradeUnverified
					message = res.Message
				default:
					status = softwareUpgradeFailed
					message = res.Message
				}
			}
			advice := ""
			if status == softwareUpgradeVerified {
				succeeded++
			} else {
				failed++
				advice = upgradeFailureAdvice(message, exitCode)
				failureAdvice = append(failureAdvice, advice)
			}
			c.Post(func() {
				display := message
				if advice != "" {
					display = strings.TrimSpace(message) + "｜建议：" + advice
				}
				a.upgradeRows.Set(updateSoftwareUpgradeRow(a.upgradeRows.Get(), row.ID, status, softwareUpgradeSnippet(display, 420), newVersion, advice))
				a.appendSoftwareUpgradeLog(fmt.Sprintf("结果 %s（%s）：%s；%s（退出码 %d）", row.Name, row.ID, status, message, exitCode))
				if advice != "" {
					a.appendSoftwareUpgradeLog("  建议：" + advice)
				}
				if status == softwareUpgradeVerified {
					a.selectedUpgrades.Delete(row.ID)
					a.upgradeProgress.Set(fmt.Sprintf("已完成 %d/%d：%s（%s → %s）", idx+1, total, row.Name, showToolVersion(row.Version), showToolVersion(newVersion)))
				} else {
					a.upgradeProgress.Set(fmt.Sprintf("未完成 %d/%d：%s（%s）— %s", idx+1, total, row.Name, status, softwareUpgradeSnippet(advice, 120)))
				}
			})
		}
		c.Post(func() {
			a.upgradeBusy.Set(false)
			summary := fmt.Sprintf("升级结束：共 %d 个，成功 %d 个，失败/未核验 %d 个。", total, succeeded, failed)
			progress := summary
			if failed > 0 {
				progress = fmt.Sprintf("升级结束：成功 %d，失败/未核验 %d；失败项已保留勾选，可重试，具体原因与建议见下方。", succeeded, failed)
			} else {
				progress += " 已勾选项均已处理。"
			}
			a.upgradeProgress.Set(progress)
			msg := summary + " 可点击“检查软件更新”刷新剩余更新；已升级项已写入审计日志。"
			adviceText := summarizeUpgradeFailureAdvice(failureAdvice)
			if adviceText != "" {
				msg += "\n失败原因与建议：\n" + adviceText
			}
			a.upgradeMsg.Set(msg)
			a.appendSoftwareUpgradeLog(progress)
			if adviceText != "" {
				for _, line := range strings.Split(adviceText, "\n") {
					a.appendSoftwareUpgradeLog("  - " + line)
				}
			}
			a.status.Set(summary)
			if succeeded > 0 {
				a.loadApps(c)
			}
			a.loadAudit(c)
		})
	}()
}
