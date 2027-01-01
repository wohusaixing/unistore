package gui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"unistore/internal/appicon"
	"unistore/internal/audit"
	"unistore/internal/cleanup"
	"unistore/internal/cli"
	"unistore/internal/config"
	"unistore/internal/inventory"
	"unistore/internal/software"
	"unistore/internal/toolchain"
)

var (
	pageStyle    = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(12), s.Background(s.Palette.Background))
	paneStyle    = s.Of(s.Grow(1), s.Gap(12), s.Padding(18), s.Background(s.Palette.Surface), s.Radius(12))
	rowStyle     = s.Of(s.Direction(s.Horizontal), s.Gap(8), s.Align(s.Center), s.Wrap(true))
	titleStyle   = s.Of(s.FontSize(24), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent))
	sectionStyle = s.Of(s.FontSize(15), s.FontWeight(s.Bold))
	mutedStyle   = s.TextColor(s.Palette.TextMuted)
	smallStyle   = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	fillList     = s.Of(s.Grow(1), s.Height(0))
	outputBox    = s.Of(s.Height(150), s.Width(s.Fill))
	inputWide    = s.Of(s.Width(280))
	inputMid     = s.Of(s.Width(200))
	residualList = s.Of(s.Height(170), s.Width(s.Fill))
)

type guiApp struct {
	core *cli.App

	tab    *ui.Signal[int]
	status *ui.Signal[string]

	apps            *ui.Signal[[]inventory.App]
	appQuery        *ui.Signal[string]
	selectedApps    *ui.Set[string]
	installID       *ui.Signal[string]
	upgradeID       *ui.Signal[string]
	softwareMessage *ui.Signal[string]
	softwareDetails *ui.Signal[string]
	pendingApps     *ui.Signal[[]inventory.App]
	autoResidual    *ui.Signal[bool]
	uninstallAsk    *ui.Signal[bool]
	installSource   *ui.Signal[int]
	installScope    *ui.Signal[int]
	installVersion  *ui.Signal[string]
	residualRows    *ui.Signal[[]residualRow]

	icons            map[string]*ui.Signal[ui.ImageSource]
	sourceFilter     *ui.Signal[int]
	sourceSummary    *ui.Signal[string]
	githubRows       *ui.Signal[[]githubSourceRow]
	selectedGithub   *ui.Set[string]
	officialRows     *ui.Signal[[]officialSourceRow]
	customSourceJSON *ui.Signal[string]
	sourceQuery      *ui.Signal[string]
	searchRows       *ui.Signal[[]sourceSearchRow]
	selectedSearch   *ui.Signal[string]
	searchMsg        *ui.Signal[string]
	settingsMsg      *ui.Signal[string]
	serviceStatus    *ui.Signal[string]
	serviceBusy      *ui.Signal[bool]

	softwareView     *ui.Signal[int]
	upgradeRows      *ui.Signal[[]softwareUpgradeRow]
	selectedUpgrades *ui.Set[string]
	upgradeMsg       *ui.Signal[string]
	upgradeProgress  *ui.Signal[string]
	upgradeLog       *ui.Signal[string]
	upgradeBusy      *ui.Signal[bool]

	toolchains        *ui.Signal[[]toolchain.Status]
	selectedTools     *ui.Set[string]
	toolchainMsg      *ui.Signal[string]
	toolchainProgress *ui.Signal[string]
	toolchainLog      *ui.Signal[string]
	toolchainActive   *ui.Signal[string]

	deepRoot     *ui.Signal[string]
	deepScanID   *ui.Signal[string]
	deepKind     *ui.Signal[string]
	deepRows     *ui.Signal[[]deepRow]
	selectedDeep *ui.Set[string]
	deepMsg      *ui.Signal[string]

	catBuild    *ui.Signal[bool]
	catAI       *ui.Signal[bool]
	catSystem   *ui.Signal[bool]
	catCustom   *ui.Signal[bool]
	scanRoots   *ui.Signal[string]
	minAge      *ui.Signal[string]
	scanResult  *ui.Signal[*cleanup.ScanResult]
	selected    *ui.Set[string]
	cleanupMode *ui.Signal[int]
	cleanupMsg  *ui.Signal[string]
	cleanupAsk  *ui.Signal[bool]

	diskRoot     *ui.Signal[string]
	diskMsg      *ui.Signal[string]
	diskEntries  *ui.Signal[[]cleanup.DiskEntry]
	selectedDisk *ui.Set[string]

	rules         *ui.Signal[[]config.Rule]
	selectedRules *ui.Set[string]
	ruleName      *ui.Signal[string]
	rulePattern   *ui.Signal[string]
	ruleReason    *ui.Signal[string]
	ruleDefault   *ui.Signal[bool]
	rulesMsg      *ui.Signal[string]
	auditEvents   *ui.Signal[[]audit.Event]
	auditMsg      *ui.Signal[string]
	auditText     *ui.Signal[string]
	registry      *registryPane
	startupOnce   sync.Once
}

func newGUIApp() *guiApp {
	core := cli.New()
	app := &guiApp{
		core:              core,
		tab:               ui.NewSignal(0),
		status:            ui.NewSignal("就绪"),
		apps:              ui.NewSignalFunc([]inventory.App{}, nil),
		appQuery:          ui.NewSignal(""),
		selectedApps:      ui.NewSet[string](),
		installID:         ui.NewSignal(""),
		upgradeID:         ui.NewSignal(""),
		softwareMessage:   ui.NewSignal(""),
		softwareDetails:   ui.NewSignal("卸载/残留清理结果会显示在这里。"),
		pendingApps:       ui.NewSignalFunc([]inventory.App{}, nil),
		autoResidual:      ui.NewSignal(true),
		uninstallAsk:      ui.NewSignal(false),
		installSource:     ui.NewSignal(0),
		installScope:      ui.NewSignal(0),
		installVersion:    ui.NewSignal(""),
		residualRows:      ui.NewSignalFunc([]residualRow{}, nil),
		icons:             map[string]*ui.Signal[ui.ImageSource]{},
		sourceFilter:      ui.NewSignal(0),
		sourceSummary:     ui.NewSignal("来源统计加载中 …"),
		githubRows:        ui.NewSignalFunc([]githubSourceRow{}, nil),
		selectedGithub:    ui.NewSet[string](),
		officialRows:      ui.NewSignalFunc([]officialSourceRow{}, nil),
		customSourceJSON:  ui.NewSignal("{\n  \"manifests\": []\n}\n"),
		sourceQuery:       ui.NewSignal(""),
		searchRows:        ui.NewSignalFunc([]sourceSearchRow{}, nil),
		selectedSearch:    ui.NewSignal(""),
		searchMsg:         ui.NewSignal("输入软件名称搜索（大小写不敏感）；双击结果填入，或选中后直接安装。"),
		settingsMsg:       ui.NewSignal("配置修改会在保存后立即生效；所有配置也可通过资源管理器直接编辑文件。"),
		serviceStatus:     ui.NewSignal("尚未检查管理员服务状态（可选服务）。"),
		serviceBusy:       ui.NewSignal(false),
		softwareView:      ui.NewSignal(0),
		upgradeRows:       ui.NewSignalFunc([]softwareUpgradeRow{}, nil),
		selectedUpgrades:  ui.NewSet[string](),
		upgradeMsg:        ui.NewSignal("点击“检查软件更新”读取 Winget 可升级软件；无需填写包 ID，勾选后点击“升级所选软件”。"),
		upgradeProgress:   ui.NewSignal("就绪：检查更新后勾选要升级的软件，再点击“升级所选软件”。"),
		upgradeLog:        ui.NewSignal("日志：尚无操作。\n"),
		upgradeBusy:       ui.NewSignal(false),
		toolchains:        ui.NewSignalFunc([]toolchain.Status{}, nil),
		selectedTools:     ui.NewSet[string](),
		toolchainMsg:      ui.NewSignal("点击“检查工具链更新”读取本机版本、最新版本与可升级状态。"),
		toolchainProgress: ui.NewSignal("就绪：勾选可升级工具后点击“升级所选工具链”。"),
		toolchainLog:      ui.NewSignal("日志：尚无操作。\n"),
		toolchainActive:   ui.NewSignal(""),
		deepRoot:          ui.NewSignal(""),
		deepScanID:        ui.NewSignal(""),
		deepKind:          ui.NewSignal(""),
		deepRows:          ui.NewSignalFunc([]deepRow{}, nil),
		selectedDeep:      ui.NewSet[string](),
		deepMsg:           ui.NewSignal("选择目录后扫描重复文件或空目录/空文件；勾选条目后清理（默认送回收站）。"),
		catBuild:          ui.NewSignal(true),
		catAI:             ui.NewSignal(false),
		catSystem:         ui.NewSignal(true),
		catCustom:         ui.NewSignal(true),
		scanRoots:         ui.NewSignal(""),
		minAge:            ui.NewSignal("3"),
		scanResult:        ui.NewSignal[*cleanup.ScanResult](nil),
		selected:          ui.NewSet[string](),
		cleanupMode:       ui.NewSignal(0),
		cleanupMsg:        ui.NewSignal("尚未扫描。默认勾选构建缓存与系统缓存；AI 生成目录默认不勾选。"),
		cleanupAsk:        ui.NewSignal(false),
		diskRoot:          ui.NewSignal("C:\\"),
		diskMsg:           ui.NewSignal("选择盘符后点击“分析”，结果会按大小列出目录与文件；选中后点“打开位置”。"),
		diskEntries:       ui.NewSignalFunc([]cleanup.DiskEntry{}, nil),
		selectedDisk:      ui.NewSet[string](),
		rules:             ui.NewSignalFunc([]config.Rule{}, nil),
		selectedRules:     ui.NewSet[string](),
		ruleName:          ui.NewSignal(""),
		rulePattern:       ui.NewSignal(""),
		ruleReason:        ui.NewSignal(""),
		ruleDefault:       ui.NewSignal(false),
		rulesMsg:          ui.NewSignal(""),
		auditEvents:       ui.NewSignalFunc([]audit.Event{}, nil),
		auditMsg:          ui.NewSignal(""),
		auditText:         ui.NewSignal(""),
	}
	return app
}

// Run opens the native MyGo window.
func Run() error {
	mygo.App.WhenReady(func() {
		app := newGUIApp()
		mygo.NewWindow(mygo.WindowOptions{
			Title:     "UniStore — 软件管理与磁盘清理",
			Width:     1180,
			Height:    820,
			MinWidth:  920,
			MinHeight: 640,
			StateKey:  "main",
			Content:   ui.View(app.view),
		})
	})
	return mygo.App.Run()
}

func (a *guiApp) view() {
	c := ui.Current()
	ui.Column().Style(pageStyle).Children(func() {
		ui.Row().Style(rowStyle).Children(func() {
			ui.Text("UniStore").Style(titleStyle)
			ui.Text("软件安装 / 升级 / 卸载 · GitHub / 官网源 · 工具链升级 · 残留自动清理 · 磁盘分析").Style(mutedStyle)
			ui.Spacer()
			ui.Text(a.status).Style(smallStyle)
		})
		ui.Tabs(a.tab, "软件管理", "升级与工具链", "清理中心", "深度清理", "磁盘分析", "规则与审计", "设置与配置")
		ui.TabPanels(a.tab, a.softwarePane, a.upgradePane, a.cleanupPane, a.deepPane, a.diskPane, a.rulesPane, a.settingsPane)
		a.dialogs()
	})
	a.startup(c)
}

func (a *guiApp) startup(c *ui.Context) {
	a.startupOnce.Do(func() {
		a.loadApps(c)
		a.loadSources(c)
		a.loadRules(c)
		a.loadAudit(c)
	})
}

func (a *guiApp) loadApps(c *ui.Context) {
	go func() {
		apps, err := a.core.Software.List()
		if err != nil {
			c.Post(func() { a.status.Set("读取已安装软件失败：" + err.Error()) })
			return
		}
		ctx := context.Background()
		var marks []inventory.SourceMark
		if pkgs, werr := a.core.Software.WingetPackages(ctx); werr == nil {
			for _, p := range pkgs {
				marks = append(marks, inventory.SourceMark{Kind: "winget", SourceID: p.ID, DisplayName: p.Name})
			}
		}
		for _, inst := range a.core.Github.List() {
			name := strings.TrimSpace(inst.DisplayName)
			if name == "" {
				name = strings.TrimSpace(inst.Name)
			}
			marks = append(marks, inventory.SourceMark{Kind: "github", SourceID: inst.Repo, DisplayName: name, InstallDir: inst.InstallDir})
		}
		for _, m := range a.core.Official.List() {
			kind := "official"
			if m.Custom {
				kind = "custom"
			}
			marks = append(marks, inventory.SourceMark{Kind: kind, SourceID: m.ID, DisplayName: m.Name, DetectName: m.DetectName})
		}
		apps = inventory.MarkSources(apps, marks)
		iconPNGs := make(map[string][]byte, len(apps))
		for _, app := range apps {
			iconPNGs[app.ID] = appicon.PNG(app)
		}
		c.Post(func() {
			a.updateIcons(iconPNGs)
			a.apps.Set(apps)
			counts := map[string]int{}
			for _, app := range apps {
				counts[normalizeAppSource(app.Source)]++
			}
			a.sourceSummary.Set(fmt.Sprintf("共 %d 项：Winget %d · GitHub %d · 官网 %d · 自定义 %d · 注册表 %d",
				len(apps), counts["winget"], counts["github"], counts["official"], counts["custom"], counts["registry"]))
			a.status.Set(fmt.Sprintf("已加载 %d 个已安装软件", len(apps)))
		})
	}()
}

func (a *guiApp) loadRules(c *ui.Context) {
	go func() {
		rules, err := a.core.Cleanup.ListRules()
		c.Post(func() {
			if err != nil {
				a.rulesMsg.Set("读取规则失败：" + err.Error())
				return
			}
			a.rules.Set(rules)
			a.rulesMsg.Set(fmt.Sprintf("%d 条自定义规则", len(rules)))
		})
	}()
}

func (a *guiApp) loadAudit(c *ui.Context) {
	go func() {
		events := a.core.Audit.Tail(100)
		c.Post(func() {
			a.auditEvents.Set(events)
			a.auditMsg.Set(fmt.Sprintf("最近 %d 条审计事件", len(events)))
			var b strings.Builder
			for _, ev := range events {
				fmt.Fprintf(&b, "%s  [%s]  %s\n", ev.Time.Local().Format("2006-01-02 15:04:05"), ev.Event, ev.Message)
			}
			a.auditText.Set(b.String())
		})
	}()
}

func (a *guiApp) softwarePane() {
	ui.Column().Style(paneStyle).Children(func() {
		ui.Tabs(a.softwareView, "已安装软件", "可升级软件", "来源与安装")
		ui.TabPanels(a.softwareView, a.installedAppsPane, a.upgradableAppsPane, a.sourceInstallPane)
	})
}

func (a *guiApp) installedAppsPane() {
	ui.Column().Style(s.Of(s.Grow(1), s.Height(0), s.Gap(12))).Children(func() {
		ui.Row().Style(rowStyle).Children(func() {
			ui.TextInput(a.appQuery).Placeholder("按名称/发布者过滤").Style(inputWide)
			ui.Button("刷新列表").OnClick(func() { a.loadApps(ui.Current()) })
			ui.Button("检查软件更新").OnClick(func() { a.openSoftwareUpdates(ui.Current()) })
			ui.Spacer()
			ui.Textf("共 %d 项", ui.NewMemo(func() int { return len(a.filteredApps().Get()) })).Style(smallStyle)
		})
		ui.Row().Style(rowStyle).Children(func() {
			ui.Text("来源筛选").Style(smallStyle)
			ui.Segmented(a.sourceFilter, "全部", "Winget", "GitHub", "官网", "自定义", "注册表")
			ui.Spacer()
			ui.Text(a.sourceSummary).Style(smallStyle)
		})
		ui.Table(a.filteredApps(), func(app inventory.App) string { return app.ID }, []ui.TableColumn{
			selectionTableColumn(),
			{Title: "程序", Sortable: true},
			{Title: "来源", Width: 92},
			{Title: "版本", Width: 150, Sortable: true},
			{Title: "发布者", Width: 180, Sortable: true},
			{Title: "范围", Width: 120},
			{Title: "安装位置", Width: 230},
		}, func(app inventory.App, col int) {
			switch col {
			case 0:
				selectionCell(a.selectedApps, app.ID, app.Name)
			case 1:
				ui.Row().Style(s.Of(s.Direction(s.Horizontal), s.Gap(8), s.Align(s.Center))).Children(func() {
					ui.Image(a.iconSignal(app)).Style(s.Of(s.Width(20), s.Height(20)))
					ui.Text(app.Name).Style(s.NoWrap(true))
				})
			case 2:
				ui.Text(appSourceLabel(app.Source)).Style(s.NoWrap(true))
			case 3:
				ui.Text(app.Version)
			case 4:
				ui.Text(app.Publisher).Style(s.NoWrap(true))
			case 5:
				ui.Text(app.Scope + " / " + app.Architecture)
			case 6:
				location := app.InstallLocation
				if strings.TrimSpace(location) == "" {
					location = "—"
				}
				ui.Text(location).Style(s.NoWrap(true))
			}
		}).SelectMany(a.selectedApps).HeaderCell(selectionHeaderCell(a.selectedApps, a.appSelectionIDs)).RowLabel(func(app inventory.App) string { return app.Name }).Label("已安装软件").Style(fillList).Scrollbars(true).ScrollbarAxes(true, true).
			OnActivate(func(app inventory.App) {
				a.selectedApps.Clear()
				a.selectedApps.Add(app.ID)
				a.askUninstall(ui.Current())
			})
		ui.Row().Style(rowStyle).Children(func() {
			ui.Button("卸载所选…").OnClick(func() { a.askUninstall(ui.Current()) })
			ui.Button("清空选择").OnClick(func() { a.selectedApps.Clear() })
			ui.Checkbox(a.autoResidual, "卸载后自动清理高置信度残留（文件进回收站，注册表先备份）")
			ui.Spacer()
			ui.Text("安装 / 升级其他来源请切到“来源与安装”页").Style(smallStyle)
		})
		ui.Text(a.softwareMessage).Style(smallStyle)
		ui.Table(a.residualRows, func(row residualRow) string { return row.ID }, []ui.TableColumn{
			{Title: "动作", Width: 80},
			{Title: "类别", Width: 120},
			{Title: "项目", Width: 320},
			{Title: "所属软件 / 说明 / 备份", Sortable: true},
		}, func(row residualRow, col int) {
			switch col {
			case 0:
				ui.Text(residualActionLabel(row.Action)).Style(residualActionStyle(row.Action))
			case 1:
				ui.Text(row.Category)
			case 2:
				ui.Text(row.Name).Style(s.NoWrap(true))
			case 3:
				text := row.App + " · " + row.Message
				if row.BackupID != "" {
					text += " · 备份 " + row.BackupID
				}
				ui.Text(text).Style(s.NoWrap(true))
			}
		}).RowLabel(func(row residualRow) string { return row.Name }).Label("卸载残留明细").Style(residualList)
	})
}

func (a *guiApp) filteredApps() *ui.Memo[[]inventory.App] {
	return ui.NewMemoFunc(func() []inventory.App {
		apps := a.apps.Get()
		q := strings.ToLower(strings.TrimSpace(a.appQuery.Get()))
		filter := a.sourceFilter.Get()
		out := make([]inventory.App, 0, len(apps))
		for _, app := range apps {
			if !matchesSourceFilter(app.Source, filter) {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(app.Name+" "+app.Publisher), q) {
				continue
			}
			out = append(out, app)
		}
		return out
	}, nil)
}

func (a *guiApp) askUninstall(c *ui.Context) {
	keys := a.selectedApps.Keys()
	if len(keys) == 0 {
		c.Toast("请先在列表中选择要卸载的软件")
		return
	}
	apps := make([]inventory.App, 0, len(keys))
	names := make([]string, 0, len(keys))
	for _, id := range keys {
		app, err := a.core.Software.Details(id)
		if err != nil {
			c.Toast("读取应用失败：" + err.Error())
			continue
		}
		apps = append(apps, app)
		names = append(names, app.Name)
	}
	if len(apps) == 0 {
		return
	}
	a.pendingApps.Set(apps)
	a.softwareMessage.Set(fmt.Sprintf("将卸载 %d 个软件：%s", len(apps), strings.Join(names, "、")))
	a.softwareDetails.Set("确认后执行：卸载 → 回读核验 → 自动扫描并清理该软件的高置信度残留。\n" +
		"文件送入回收站；注册表先备份再删除，可用 registry-restore 恢复。\n" +
		"低置信度、共享目录、其他已安装软件仍在使用的项只列出，不自动删除。")
	a.uninstallAsk.Set(true)
}

func (a *guiApp) runUninstall(c *ui.Context) {
	apps := a.pendingApps.Get()
	if len(apps) == 0 {
		return
	}
	ids := make([]string, 0, len(apps))
	for _, app := range apps {
		ids = append(ids, app.ID)
	}
	auto := a.autoResidual.Get()
	a.status.Set(fmt.Sprintf("正在卸载 %d 个软件，并%s残留 …", len(ids), map[bool]string{true: "自动清理", false: "跳过"}[auto]))
	go func() {
		result, err := a.core.Software.UninstallBatch(context.Background(), software.UninstallBatchRequest{
			AppIDs: ids, Silent: true, SkipResidualCleanup: !auto,
		})
		c.Post(func() {
			if err != nil {
				a.status.Set("批量卸载失败：" + err.Error())
				a.softwareMessage.Set("批量卸载失败：" + err.Error())
				return
			}
			summary := fmt.Sprintf("批量卸载：共 %d，成功 %d，失败 %d；残留清理：清理 %d，跳过 %d，失败 %d",
				result.Total, result.Verified, result.Failed, result.ResidualCleaned, residualSkipped(result.Outcomes), result.ResidualFailed)
			var b strings.Builder
			fmt.Fprintf(&b, "%s\n", summary)
			lines := 0
			for _, out := range result.Outcomes {
				name := out.AppName
				if name == "" {
					name = out.AppID
				}
				fmt.Fprintf(&b, "\n[%s] %s — %s\n", out.Uninstall.Status, name, out.Uninstall.Message)
				lines += 2
				if out.Residual == nil {
					if out.Uninstall.Status == "verified" && !auto {
						b.WriteString("  （已关闭自动残留清理）\n")
					}
					continue
				}
				fmt.Fprintf(&b, "  残留扫描 %d 项：清理 %d，跳过 %d，失败 %d\n", out.Residual.Scanned, out.Residual.Cleaned, out.Residual.Skipped, out.Residual.Failed)
				lines++
				for _, item := range out.Residual.Items {
					if lines > 180 {
						b.WriteString("  …（结果过多，已截断；完整结果见 audit 日志）\n")
						break
					}
					fmt.Fprintf(&b, "  - [%s] %s / %s", item.Action, item.Category, item.Name)
					if item.BackupID != "" {
						fmt.Fprintf(&b, "（备份 %s）", item.BackupID)
					}
					if item.Message != "" {
						fmt.Fprintf(&b, " — %s", item.Message)
					}
					b.WriteString("\n")
					lines++
				}
			}
			rows := make([]residualRow, 0)
			for _, out := range result.Outcomes {
				if out.Residual == nil {
					continue
				}
				for _, item := range out.Residual.Items {
					rows = append(rows, residualRow{
						ID: fmt.Sprintf("%s|%s|%s", out.AppID, item.CandidateID, item.Name), App: out.AppName,
						Action: item.Action, Category: item.Category, Name: item.Name, Message: item.Message, BackupID: item.BackupID,
					})
				}
			}
			a.residualRows.Set(rows)
			a.softwareDetails.Set(b.String())
			a.softwareMessage.Set(summary)
			a.status.Set(summary)
			a.selectedApps.Clear()
			a.pendingApps.Set([]inventory.App{})
			if result.Verified > 0 {
				a.loadApps(c)
			}
		})
	}()
}

func residualSkipped(outcomes []software.UninstallOutcome) int {
	total := 0
	for _, out := range outcomes {
		if out.Residual != nil {
			total += out.Residual.Skipped
		}
	}
	return total
}

func (a *guiApp) runInstall(c *ui.Context) {
	id := strings.TrimSpace(a.installID.Get())
	if id == "" {
		c.Toast("请输入 Winget 包 ID")
		return
	}
	a.status.Set("正在安装 " + id + " …")
	go func() {
		result, err := a.core.Software.Install(context.Background(), id, "", "", "")
		c.Post(func() {
			if err != nil {
				a.status.Set("安装失败：" + err.Error())
				return
			}
			a.status.Set(result.Status + "：" + result.Message)
			a.softwareMessage.Set(result.Message)
			if result.Status == "verified" {
				a.loadApps(c)
			}
		})
	}()
}

func (a *guiApp) runUpgrade(c *ui.Context) {
	id := strings.TrimSpace(a.upgradeID.Get())
	if id == "" {
		keys := a.selectedApps.Keys()
		if len(keys) == 0 {
			c.Toast("请先在“可升级软件”页勾选后升级，或输入 Winget 包 ID")
			return
		}
		a.status.Set("请先在“可升级软件”页勾选要升级的软件，或输入 Winget 包 ID")
		_ = keys
		return
	}
	a.status.Set("正在升级 " + id + " …")
	go func() {
		result, err := a.core.Software.Upgrade(context.Background(), id, "", "", "")
		c.Post(func() {
			if err != nil {
				a.status.Set("升级失败：" + err.Error())
				return
			}
			a.status.Set(result.Status + "：" + result.Message)
			a.softwareMessage.Set(result.Message)
			if result.Status == "verified" {
				a.loadApps(c)
			}
		})
	}()
}

func (a *guiApp) cleanupPane() {
	ui.Column().Style(paneStyle).Children(func() {
		ui.Row().Style(rowStyle).Children(func() {
			ui.Checkbox(a.catBuild, "构建缓存")
			ui.Checkbox(a.catAI, "AI 生成目录（默认不勾选）")
			ui.Checkbox(a.catSystem, "系统缓存")
			ui.Checkbox(a.catCustom, "自定义规则")
			ui.Spacer()
			ui.TextInput(a.scanRoots).Placeholder("扫描根（可选，多个用 ; 分隔）").Style(inputWide)
			ui.Text("最小年龄(天)").Style(smallStyle)
			ui.TextInput(a.minAge).Style(s.Of(s.Width(54)))
			ui.Button("扫描").OnClick(func() { a.scan(ui.Current()) })
		})
		ui.Row().Style(rowStyle).Children(func() {
			ui.Segmented(a.cleanupMode, "回收站（可恢复）", "永久删除")
			ui.Button("全选默认项").OnClick(func() {
				sr := a.scanResult.Get()
				if sr == nil {
					return
				}
				for _, item := range sr.Items {
					if item.Selectable && item.DefaultSelected {
						a.selected.Add(item.ID)
					}
				}
			})
			ui.Button("清空选择").OnClick(func() { a.selected.Clear() })
			ui.Spacer()
			ui.Button("执行所选…").OnClick(func() {
				if a.selected.Len() == 0 && !a.hasDefaultSelection() {
					ui.Current().Toast("没有选中的清理项")
					return
				}
				a.cleanupAsk.Set(true)
			})
		})
		ui.Table(a.cleanupItems(), func(item cleanup.Item) string { return item.ID }, []ui.TableColumn{
			{Title: "名称", Width: 180, Sortable: true},
			{Title: "类别", Width: 90},
			{Title: "大小", Width: 100, Align: s.End, Sortable: true},
			{Title: "状态", Width: 130},
			{Title: "路径 / 原因", Sortable: true},
		}, func(item cleanup.Item, col int) {
			switch col {
			case 0:
				ui.Text(item.Name).Style(s.NoWrap(true))
			case 1:
				ui.Text(string(item.Category))
			case 2:
				ui.Text(cleanup.FormatBytes(item.SizeBytes))
			case 3:
				ui.Text(cleanupStatus(item)).Style(cleanupStatusStyle(item))
			case 4:
				ui.Text(item.Path + "  —  " + item.Reason).Style(s.NoWrap(true))
			}
		}).SelectMany(a.selected).RowLabel(func(item cleanup.Item) string { return item.Name }).Label("清理候选").Style(fillList)
		ui.TextArea(a.cleanupMsg).Style(outputBox)
	})
}

func (a *guiApp) hasDefaultSelection() bool {
	sr := a.scanResult.Get()
	if sr == nil {
		return false
	}
	for _, item := range sr.Items {
		if item.Selectable && item.DefaultSelected {
			return true
		}
	}
	return false
}

func cleanupStatus(item cleanup.Item) string {
	if !item.Selectable {
		return "不可选"
	}
	if item.DefaultSelected {
		return "默认勾选"
	}
	return "需确认"
}

func cleanupStatusStyle(item cleanup.Item) s.Attr {
	if !item.Selectable {
		return s.TextColor(s.Palette.Danger)
	}
	return smallStyle
}

func (a *guiApp) cleanupItems() *ui.Memo[[]cleanup.Item] {
	return ui.NewMemoFunc(func() []cleanup.Item {
		if sr := a.scanResult.Get(); sr != nil {
			return sr.Items
		}
		return nil
	}, nil)
}

func (a *guiApp) scan(c *ui.Context) {
	cats := []string{}
	if a.catBuild.Get() {
		cats = append(cats, "build")
	}
	if a.catAI.Get() {
		cats = append(cats, "ai")
	}
	if a.catSystem.Get() {
		cats = append(cats, "system")
	}
	if a.catCustom.Get() {
		cats = append(cats, "custom")
	}
	if len(cats) == 0 {
		c.Toast("至少选择一个清理类别")
		return
	}
	var roots []string
	for _, part := range strings.Split(a.scanRoots.Get(), ";") {
		if p := strings.TrimSpace(part); p != "" {
			roots = append(roots, p)
		}
	}
	req := cleanup.ScanRequest{Categories: cats, Roots: roots}
	if n, err := strconv.Atoi(strings.TrimSpace(a.minAge.Get())); err == nil && n >= 0 {
		req.MinAgeDays = &n
	}
	a.status.Set("正在扫描清理候选 …")
	a.cleanupMsg.Set("扫描中…")
	go func() {
		result, err := a.core.Cleanup.Scan(req)
		c.Post(func() {
			if err != nil {
				a.cleanupMsg.Set("扫描失败：" + err.Error())
				a.status.Set("扫描失败")
				return
			}
			a.scanResult.Set(&result)
			a.selected.Clear()
			for _, item := range result.Items {
				if item.Selectable && item.DefaultSelected {
					a.selected.Add(item.ID)
				}
			}
			a.cleanupMsg.Set(fmt.Sprintf("扫描完成：%d 项，共 %s；默认勾选 %d 项 / %s。\n删除前请确认列表；需要管理员权限的项目已标为不可选。",
				result.TotalItems, cleanup.FormatBytes(result.TotalBytes), result.DefaultSelectedCount, cleanup.FormatBytes(result.DefaultSelectedBytes)))
			a.status.Set(fmt.Sprintf("扫描完成：%d 项 / %s", result.TotalItems, cleanup.FormatBytes(result.TotalBytes)))
		})
	}()
}

func (a *guiApp) executeCleanup(c *ui.Context) {
	sr := a.scanResult.Get()
	if sr == nil {
		c.Toast("请先扫描")
		return
	}
	ids := a.selected.Keys()
	if len(ids) == 0 {
		for _, item := range sr.Items {
			if item.Selectable && item.DefaultSelected {
				ids = append(ids, item.ID)
			}
		}
	}
	if len(ids) == 0 {
		c.Toast("没有可执行的清理项")
		return
	}
	mode := "recycle"
	if a.cleanupMode.Get() == 1 {
		mode = "permanent"
	}
	a.status.Set("正在执行清理 …")
	go func() {
		result, err := a.core.Cleanup.Execute(sr.ScanID, ids, mode)
		c.Post(func() {
			if err != nil {
				a.cleanupMsg.Set("执行失败：" + err.Error())
				a.status.Set("执行失败")
				return
			}
			var b strings.Builder
			fmt.Fprintf(&b, "清理完成：成功 %d，失败 %d，跳过 %d，释放 %s（模式 %s）\n", result.Succeeded, result.Failed, result.Skipped, cleanup.FormatBytes(result.FreedBytes), result.Mode)
			for _, item := range result.Items {
				if !item.Success {
					fmt.Fprintf(&b, "- 失败/跳过 %s：%s %s\n", item.Name, item.Status, item.Message)
				}
			}
			a.cleanupMsg.Set(b.String())
			a.status.Set(fmt.Sprintf("清理完成：释放 %s", cleanup.FormatBytes(result.FreedBytes)))
			a.loadAudit(c)
		})
	}()
}

func (a *guiApp) diskPane() {
	ui.Column().Style(paneStyle).Children(func() {
		ui.Row().Style(rowStyle).Children(func() {
			ui.TextInput(a.diskRoot).Placeholder("要分析的目录，例如 C:\\ 或 D:\\").Style(s.Of(s.Width(420)))
			ui.Button("分析").OnClick(func() { a.analyzeDisk(ui.Current()) })
			ui.Button("打开所选位置").OnClick(func() { a.openDiskLocation(ui.Current()) })
			ui.Text("只读分析；选中一项后可打开资源管理器定位").Style(smallStyle)
		})
		ui.Text(a.diskMsg).Style(mutedStyle)
		ui.Table(a.diskEntries, func(e cleanup.DiskEntry) string { return e.Path }, []ui.TableColumn{
			{Title: "类型", Width: 70},
			{Title: "大小", Width: 110, Align: s.End, Sortable: true},
			{Title: "文件数", Width: 90, Align: s.End},
			{Title: "路径", Sortable: true},
		}, func(e cleanup.DiskEntry, col int) {
			switch col {
			case 0:
				if e.IsDir {
					ui.Text("目录")
				} else {
					ui.Text("文件")
				}
			case 1:
				ui.Text(cleanup.FormatBytes(e.SizeBytes))
			case 2:
				ui.Textf("%d", e.FileCount)
			case 3:
				ui.Text(e.Path).Style(s.NoWrap(true))
			}
		}).SelectMany(a.selectedDisk).RowLabel(func(e cleanup.DiskEntry) string { return e.Path }).Label("占用排行（Top 30）").Style(fillList)
	})
}

func (a *guiApp) analyzeDisk(c *ui.Context) {
	root := strings.TrimSpace(a.diskRoot.Get())
	if root == "" {
		c.Toast("请输入目录")
		return
	}
	a.status.Set("正在分析磁盘占用 …")
	a.diskMsg.Set("分析中…")
	go func() {
		result, err := a.core.Cleanup.AnalyzeDisk(root, 30)
		c.Post(func() {
			if err != nil {
				a.diskMsg.Set("分析失败：" + err.Error())
				a.status.Set("分析失败")
				return
			}
			a.diskEntries.Set(result.Entries)
			a.selectedDisk.Clear()
			a.diskMsg.Set(fmt.Sprintf("%s 总计 %s，%d 个文件；下面按占用从大到小排列，选中后点“打开所选位置”。", result.Root, cleanup.FormatBytes(result.TotalBytes), result.TotalFiles))
			a.status.Set("磁盘分析完成")
		})
	}()
}

func (a *guiApp) rulesPane() {
	ui.Column().Style(paneStyle).Children(func() {
		ui.Row().Style(rowStyle).Children(func() {
			ui.TextInput(a.ruleName).Placeholder("规则名称").Style(inputMid)
			ui.TextInput(a.rulePattern).Placeholder("路径或通配符（支持 %TEMP%、*、?、**）").Style(s.Of(s.Width(380)))
			ui.TextInput(a.ruleReason).Placeholder("说明（可选）").Style(inputMid)
			ui.Checkbox(a.ruleDefault, "默认勾选")
			ui.Button("添加规则").OnClick(func() { a.addRule(ui.Current()) })
			ui.Button("删除所选").OnClick(func() { a.removeRules(ui.Current()) })
			ui.Button("启用/停用所选").OnClick(func() { a.toggleRules(ui.Current()) })
			ui.Spacer()
			ui.Button("刷新审计").OnClick(func() { a.loadAudit(ui.Current()) })
		})
		ui.Table(a.rules, func(rule config.Rule) string { return rule.ID }, []ui.TableColumn{
			{Title: "名称", Width: 160},
			{Title: "模式", Width: 420},
			{Title: "最小年龄", Width: 90, Align: s.End},
			{Title: "默认", Width: 70},
			{Title: "状态", Width: 70},
		}, func(rule config.Rule, col int) {
			switch col {
			case 0:
				ui.Text(rule.Name)
			case 1:
				ui.Text(rule.Pattern).Style(s.NoWrap(true))
			case 2:
				ui.Textf("%d 天", rule.MinAgeDays)
			case 3:
				if rule.DefaultSelected {
					ui.Text("是")
				} else {
					ui.Text("否")
				}
			case 4:
				if rule.Enabled {
					ui.Text("启用")
				} else {
					ui.Text("停用").Style(smallStyle)
				}
			}
		}).SelectMany(a.selectedRules).RowLabel(func(rule config.Rule) string { return rule.Name }).Label("自定义清理规则").Style(s.Of(s.Grow(1), s.Height(220)))
		ui.Text(a.rulesMsg).Style(smallStyle)
		ui.Text(a.auditMsg).Style(smallStyle)
		ui.TextArea(a.auditText).Style(s.Of(s.Grow(1), s.Height(0), s.Width(s.Fill)))
	})
}

func (a *guiApp) addRule(c *ui.Context) {
	name := strings.TrimSpace(a.ruleName.Get())
	pattern := strings.TrimSpace(a.rulePattern.Get())
	if name == "" || pattern == "" {
		c.Toast("规则名称和路径不能为空")
		return
	}
	a.status.Set("正在添加规则 …")
	go func() {
		rule, err := a.core.Cleanup.AddRule(name, pattern, 0, a.ruleDefault.Get(), a.ruleReason.Get())
		c.Post(func() {
			if err != nil {
				a.rulesMsg.Set("添加规则失败：" + err.Error())
				a.status.Set("添加规则失败")
				return
			}
			a.rulesMsg.Set("已添加规则：" + rule.Name)
			a.ruleName.Set("")
			a.rulePattern.Set("")
			a.ruleReason.Set("")
			a.loadRules(c)
		})
	}()
}

func (a *guiApp) removeRules(c *ui.Context) {
	ids := a.selectedRules.Keys()
	if len(ids) == 0 {
		c.Toast("请选择要删除的规则")
		return
	}
	go func() {
		var firstErr error
		for _, id := range ids {
			if err := a.core.Cleanup.RemoveRule(id); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		c.Post(func() {
			if firstErr != nil {
				a.rulesMsg.Set("删除规则失败：" + firstErr.Error())
			} else {
				a.rulesMsg.Set(fmt.Sprintf("已删除 %d 条规则", len(ids)))
			}
			a.loadRules(c)
		})
	}()
}

func (a *guiApp) toggleRules(c *ui.Context) {
	ids := a.selectedRules.Keys()
	if len(ids) == 0 {
		c.Toast("请选择规则")
		return
	}
	rules := a.rules.Get()
	enabledByID := map[string]bool{}
	for _, r := range rules {
		enabledByID[r.ID] = r.Enabled
	}
	go func() {
		var firstErr error
		for _, id := range ids {
			if _, err := a.core.Cleanup.SetRuleEnabled(id, !enabledByID[id]); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		c.Post(func() {
			if firstErr != nil {
				a.rulesMsg.Set("更新规则失败：" + firstErr.Error())
			} else {
				a.rulesMsg.Set("规则状态已更新")
			}
			a.loadRules(c)
		})
	}()
}

func (a *guiApp) dialogs() {
	ui.AlertDialog(a.uninstallAsk, "确认批量卸载并自动清理残留？", "将通过 Winget 或各软件的注册表卸载命令执行，逐个回读核验；每个成功卸载后自动扫描并清理其高置信度残留（文件进回收站，注册表先备份）。低置信度/共享项只列出不删除。第三方卸载器可能弹出自己的窗口。",
		ui.AlertButton{Label: "取消"},
		ui.AlertButton{Label: "卸载并清理", Destructive: true, OnClick: func() { a.runUninstall(ui.Current()) }},
	)
	ui.AlertDialog(a.cleanupAsk, "确认执行清理？", "回收站模式可恢复；永久删除不可恢复。只处理列表中已选/默认勾选且可选的项。",
		ui.AlertButton{Label: "取消"},
		ui.AlertButton{Label: "执行清理", Destructive: true, OnClick: func() { a.executeCleanup(ui.Current()) }},
	)
}

var _ = time.Now
