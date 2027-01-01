package gui

import (
	"context"
	"fmt"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"unistore/internal/appicon"
	"unistore/internal/inventory"
)

type githubSourceRow struct {
	Repo       string
	Name       string
	Tag        string
	Scope      string
	InstallDir string
}

type officialSourceRow struct {
	ID        string
	Name      string
	Publisher string
	Channels  string
	Kind      string
	Detect    string
}

var softwareSourceFilters = []string{"", "winget", "github", "official", "custom", "registry"}

func normalizeAppSource(source string) string {
	source = strings.ToLower(strings.TrimSpace(source))
	if source == "" {
		return "registry"
	}
	return source
}

func appSourceLabel(source string) string {
	switch normalizeAppSource(source) {
	case "winget":
		return "Winget"
	case "github":
		return "GitHub"
	case "official":
		return "官网"
	case "custom":
		return "自定义"
	case "registry":
		return "注册表"
	default:
		return source
	}
}

func matchesSourceFilter(source string, filter int) bool {
	if filter <= 0 || filter >= len(softwareSourceFilters) {
		return true
	}
	return normalizeAppSource(source) == softwareSourceFilters[filter]
}

func (a *guiApp) updateIcons(pngs map[string][]byte) {
	for id, data := range pngs {
		src, err := ui.DecodeImage(data)
		if err != nil {
			continue
		}
		sig := a.icons[id]
		if sig == nil {
			sig = ui.NewSignal[ui.ImageSource](nil)
			a.icons[id] = sig
		}
		sig.Set(src)
	}
}

func (a *guiApp) iconSignal(app inventory.App) *ui.Signal[ui.ImageSource] {
	if sig := a.icons[app.ID]; sig != nil {
		return sig
	}
	src, _ := ui.DecodeImage(appicon.DefaultPNG())
	sig := ui.NewSignal[ui.ImageSource](src)
	a.icons[app.ID] = sig
	return sig
}

// sourceInstallPane is the third software sub-tab: it makes every supported
// install/upgrade source visible and usable without memorizing commands.
func (a *guiApp) sourceInstallPane() {
	ui.ScrollView().Style(s.Of(s.Grow(1), s.Height(0))).Children(a.sourceInstallContent)
}

func (a *guiApp) sourceInstallContent() {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(10))).Children(func() {
		ui.Row().Style(rowStyle).Children(func() {
			ui.Text("安装 / 升级来源").Style(sectionStyle)
			ui.Segmented(a.installSource, "Winget", "GitHub Releases", "官网源")
			ui.Text("范围").Style(smallStyle)
			ui.Segmented(a.installScope, "当前用户", "所有用户")
			ui.Spacer()
			ui.Text("双击下方 GitHub/官网源行可自动填入来源与 ID").Style(smallStyle)
		})
		ui.Row().Style(rowStyle).Children(func() {
			ui.TextInput(a.installID).Placeholder("Winget 包 ID / GitHub owner/repo / 官网源 ID（如 pixpin）").Style(inputWide)
			ui.TextInput(a.installVersion).Placeholder("版本/标签，或官网渠道 stable / beta（可选）").Style(inputMid)
			ui.Button("安装 / 升级").OnClick(func() { a.runInstallAny(ui.Current()) })
			ui.Spacer()
			ui.Text("Winget：包 ID；GitHub Releases：zip/exe/msi 自动选择；官网源：manifest 下载并回读版本").Style(smallStyle)
		})
		ui.Row().Style(rowStyle).Children(func() {
			ui.Text("按名称搜索").Style(smallStyle)
			ui.TextInput(a.sourceQuery).Placeholder("输入软件名称，大小写不敏感").Style(inputWide)
			ui.Button("搜索").OnClick(func() { a.searchSources(ui.Current()) })
			ui.Button("安装 / 升级所选结果").OnClick(func() { a.installSelectedSearch(ui.Current()) })
			ui.Spacer()
			ui.Text(a.searchMsg).Style(smallStyle)
		})
		ui.Table(a.searchRows, func(row sourceSearchRow) string { return row.Key }, []ui.TableColumn{
			{Title: "名称", Sortable: true},
			{Title: "来源", Width: 80},
			{Title: "ID / 仓库", Width: 260, Sortable: true},
			{Title: "版本 / 说明", Sortable: true},
		}, func(row sourceSearchRow, col int) {
			switch col {
			case 0:
				ui.Text(row.Name).Style(s.NoWrap(true))
			case 1:
				ui.Text(row.Kind)
			case 2:
				ui.Text(row.ID).Style(s.NoWrap(true))
			case 3:
				text := row.Version
				if row.Detail != "" {
					if text != "" {
						text += " · "
					}
					text += row.Detail
				}
				ui.Text(text).Style(s.NoWrap(true))
			}
		}).Select(a.selectedSearch).RowLabel(func(row sourceSearchRow) string { return row.Name }).Label("来源搜索结果").Style(s.Of(s.Height(112), s.Width(s.Fill))).Scrollbars(true).ScrollbarAxes(true, true).
			OnActivate(func(row sourceSearchRow) { a.applySearchResult(row) })
		ui.Text(a.softwareMessage).Style(smallStyle)
		ui.Row().Style(rowStyle).Children(func() {
			ui.Text("GitHub Releases 已安装").Style(sectionStyle)
			ui.Text("来自 UniStore GitHub 源；勾选后一键升级").Style(smallStyle)
			ui.Spacer()
			ui.Button("刷新来源").OnClick(func() { a.loadSources(ui.Current()) })
			ui.Button("升级所选 GitHub 软件").OnClick(func() { a.upgradeSelectedGithub(ui.Current()) })
		})
		ui.Table(a.githubRows, func(row githubSourceRow) string { return row.Repo }, []ui.TableColumn{
			selectionTableColumn(),
			{Title: "仓库", Sortable: true},
			{Title: "名称", Width: 180},
			{Title: "已装版本", Width: 110},
			{Title: "范围", Width: 80},
			{Title: "安装目录", Width: 320},
		}, func(row githubSourceRow, col int) {
			switch col {
			case 0:
				selectionCell(a.selectedGithub, row.Repo, row.Name)
			case 1:
				ui.Text(row.Repo).Style(s.NoWrap(true))
			case 2:
				ui.Text(row.Name).Style(s.NoWrap(true))
			case 3:
				ui.Text(showToolVersion(row.Tag))
			case 4:
				ui.Text(row.Scope)
			case 5:
				ui.Text(row.InstallDir).Style(s.NoWrap(true))
			}
		}).SelectMany(a.selectedGithub).HeaderCell(selectionHeaderCell(a.selectedGithub, a.githubSelectionIDs)).RowLabel(func(row githubSourceRow) string { return row.Repo }).Label("GitHub 已安装软件").Style(s.Of(s.Height(92), s.Width(s.Fill))).Scrollbars(true).ScrollbarAxes(true, true).
			OnActivate(func(row githubSourceRow) {
				a.installSource.Set(1)
				a.installID.Set(row.Repo)
				a.installVersion.Set("")
				a.softwareMessage.Set("已填入 GitHub 仓库 " + row.Repo + "；点击“安装 / 升级”检查并升级。")
			})
		ui.Row().Style(rowStyle).Children(func() {
			ui.Text("官网源（内置 + 自定义）").Style(sectionStyle)
			ui.Text("内置 PixPin 等；自定义 manifest 保存后会出现在此表").Style(smallStyle)
			ui.Spacer()
			ui.Button("刷新来源").OnClick(func() { a.loadSources(ui.Current()) })
		})
		ui.Table(a.officialRows, func(row officialSourceRow) string { return row.ID }, []ui.TableColumn{
			{Title: "ID", Width: 140, Sortable: true},
			{Title: "名称", Width: 160},
			{Title: "渠道", Width: 130},
			{Title: "类型", Width: 80},
			{Title: "发布者 / 检测", Sortable: true},
		}, func(row officialSourceRow, col int) {
			switch col {
			case 0:
				ui.Text(row.ID).Style(s.NoWrap(true))
			case 1:
				ui.Text(row.Name).Style(s.NoWrap(true))
			case 2:
				ui.Text(row.Channels)
			case 3:
				ui.Text(row.Kind)
			case 4:
				text := row.Publisher
				if text == "" {
					text = row.Detect
				}
				ui.Text(text).Style(s.NoWrap(true))
			}
		}).RowLabel(func(row officialSourceRow) string { return row.Name }).Label("官网源").Style(s.Of(s.Height(104), s.Width(s.Fill))).
			OnActivate(func(row officialSourceRow) {
				a.installSource.Set(2)
				a.installID.Set(row.ID)
				a.installVersion.Set(firstOfficialChannel(row.Channels))
				a.softwareMessage.Set("已填入官网源 " + row.ID + "（渠道 " + firstOfficialChannel(row.Channels) + "）；点击“安装 / 升级”检查并升级。")
			})
		ui.Row().Style(rowStyle).Children(func() {
			ui.Text("自定义官网源（official-sites.json）").Style(sectionStyle)
			ui.Text("粘贴 manifests JSON 后保存并热重载；保存前会校验字段与正则").Style(smallStyle)
			ui.Spacer()
			ui.Button("保存并重载自定义官网源").OnClick(func() { a.saveCustomSources(ui.Current()) })
		})
		ui.TextArea(a.customSourceJSON).Style(s.Of(s.Height(110), s.Width(s.Fill)))
	})
}

func firstOfficialChannel(channels string) string {
	for _, name := range strings.Split(channels, "/") {
		if strings.TrimSpace(name) == "stable" {
			return "stable"
		}
	}
	name := strings.TrimSpace(strings.Split(channels, "/")[0])
	if name == "" {
		return "stable"
	}
	return name
}

func (a *guiApp) loadSources(c *ui.Context) {
	go func() {
		gh := a.core.Github.List()
		off := a.core.Official.List()
		custom := a.core.Official.CustomJSON()
		c.Post(func() {
			ghRows := make([]githubSourceRow, 0, len(gh))
			for _, inst := range gh {
				name := strings.TrimSpace(inst.DisplayName)
				if name == "" {
					name = strings.TrimSpace(inst.Name)
				}
				ghRows = append(ghRows, githubSourceRow{Repo: inst.Repo, Name: name, Tag: inst.Tag, Scope: inst.Scope, InstallDir: inst.InstallDir})
			}
			sort.Slice(ghRows, func(i, j int) bool { return strings.ToLower(ghRows[i].Repo) < strings.ToLower(ghRows[j].Repo) })
			offRows := make([]officialSourceRow, 0, len(off))
			customCount := 0
			for _, m := range off {
				channels := make([]string, 0, len(m.Channels))
				for ch := range m.Channels {
					channels = append(channels, ch)
				}
				sort.Strings(channels)
				kind := "内置"
				if m.Custom {
					kind = "自定义"
					customCount++
				}
				offRows = append(offRows, officialSourceRow{ID: m.ID, Name: m.Name, Publisher: m.Publisher, Channels: strings.Join(channels, " / "), Kind: kind, Detect: m.DetectName})
			}
			sort.Slice(offRows, func(i, j int) bool { return offRows[i].ID < offRows[j].ID })
			a.githubRows.Set(ghRows)
			a.officialRows.Set(offRows)
			a.customSourceJSON.Set(custom)
			a.selectedGithub.Clear()
			if strings.TrimSpace(a.softwareMessage.Get()) == "" {
				a.softwareMessage.Set(fmt.Sprintf("来源已刷新：GitHub 已安装 %d 个；官网源 %d 个（其中自定义 %d 个）。", len(ghRows), len(offRows), customCount))
			}
		})
	}()
}

func (a *guiApp) saveCustomSources(c *ui.Context) {
	raw := a.customSourceJSON.Get()
	a.status.Set("正在保存自定义官网源 …")
	go func() {
		err := a.core.Official.SaveCustomJSON(raw)
		if err != nil {
			c.Post(func() {
				a.softwareMessage.Set("保存自定义官网源失败：" + err.Error())
				a.status.Set("保存自定义官网源失败")
				c.Toast("保存失败：" + err.Error())
			})
			return
		}
		c.Post(func() {
			a.status.Set("自定义官网源已保存并重载")
			a.softwareMessage.Set("自定义官网源已保存并热重载；下方官网源表已更新，刷新已安装列表可重新标注来源。")
			a.loadSources(c)
		})
	}()
}

func (a *guiApp) upgradeSelectedGithub(c *ui.Context) {
	keys := a.selectedGithub.Keys()
	if len(keys) == 0 {
		c.Toast("请先勾选已安装的 GitHub 软件")
		return
	}
	sort.Strings(keys)
	a.status.Set(fmt.Sprintf("正在升级 %d 个 GitHub 软件 …", len(keys)))
	a.softwareMessage.Set(fmt.Sprintf("准备升级 %d 个 GitHub 软件：%s", len(keys), strings.Join(keys, "、")))
	go func() {
		ok, failed := 0, 0
		lines := make([]string, 0, len(keys))
		for _, repo := range keys {
			res, err := a.core.Github.Upgrade(context.Background(), repo)
			if err != nil {
				failed++
				lines = append(lines, fmt.Sprintf("%s：失败 — %s", repo, err.Error()))
				continue
			}
			switch res.Status {
			case "verified", "up-to-date":
				ok++
			default:
				failed++
			}
			lines = append(lines, fmt.Sprintf("%s：%s — %s", repo, res.Status, res.Message))
		}
		c.Post(func() {
			summary := fmt.Sprintf("GitHub 升级结束：成功 %d，失败/未核验 %d", ok, failed)
			a.status.Set(summary)
			a.softwareMessage.Set(summary + "\n" + strings.Join(lines, "\n"))
			a.selectedGithub.Clear()
			a.loadSources(c)
			if ok > 0 {
				a.loadApps(c)
			}
			a.loadAudit(c)
		})
	}()
}
