package gui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"unistore/internal/config"
	"unistore/internal/privileged"
)

// settingsPane is the GUI settings and configuration center. It explains the
// legacy BC-UniStore paths, exposes convenient config editors/buttons, and lets
// users inspect and install/uninstall the optional privileged service on demand.
func (a *guiApp) settingsPane() {
	paths := a.core.Paths
	servicePaths := config.ServicePaths()
	officialPath := a.core.Official.CustomPath()
	ui.ScrollView().Style(s.Of(s.Grow(1), s.Height(0))).Children(func() {
		ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(12))).Children(func() {
			ui.Text("设置与配置").Style(sectionStyle)
			ui.Text("常用配置都可以在这里完成，无需手动查找文件；下方同时保留打开目录与直接编辑文件入口。").Style(smallStyle)

			ui.Text("数据与配置目录").Style(sectionStyle)
			ui.Text("用户数据目录：" + paths.Root).Style(s.NoWrap(true))
			ui.Text("说明：BC-UniStore 是早期历史兼容目录名，为避免已有配置、审计与备份丢失，当前版本继续沿用；它不影响使用，也不是运行依赖。").Style(smallStyle)
			ui.Row().Style(rowStyle).Children(func() {
				ui.Button("打开数据目录").OnClick(func() { a.openSettingsPath(paths.Root, false) })
				ui.Button("打开备份目录").OnClick(func() { a.openSettingsPath(paths.RegistryBackupsDir, false) })
				ui.Button("显示规则配置文件").OnClick(func() { a.openSettingsPath(paths.ConfigFile, true) })
				ui.Spacer()
				ui.Text("规则配置：" + paths.ConfigFile).Style(smallStyle)
			})
			ui.Text("审计日志：" + paths.AuditFile).Style(smallStyle)
			ui.Text("官网源配置：" + officialPath).Style(smallStyle)

			ui.Text("自定义官网源（可视化编辑）").Style(sectionStyle)
			ui.Text("直接在下方编辑 official-sites.json 的 manifests JSON；保存即校验并热重载。也可打开目录后用外部编辑器修改文件。").Style(smallStyle)
			ui.Row().Style(rowStyle).Children(func() {
				ui.Button("从磁盘读取").OnClick(func() { a.reloadSettingsOfficialJSON() })
				ui.Button("保存并重载").OnClick(func() { a.saveSettingsOfficialJSON(ui.Current()) })
				ui.Button("恢复默认（清空自定义）").OnClick(func() {
					a.customSourceJSON.Set("{\n  \"manifests\": []\n}\n")
					a.saveSettingsOfficialJSON(ui.Current())
				})
				ui.Spacer()
				ui.Button("打开官网源目录").OnClick(func() { a.openSettingsPath(filepath.Dir(officialPath), false) })
			})
			ui.TextArea(a.customSourceJSON).Style(s.Of(s.Height(140), s.Width(s.Fill)))

			ui.Text("自定义清理规则").Style(sectionStyle)
			ui.Row().Style(rowStyle).Children(func() {
				ui.Text(ui.NewMemo(func() string {
					return fmt.Sprintf("当前 %d 条自定义规则；可视化添加/删除/启停在“规则与审计”页完成，配置保存在 %s。", len(a.rules.Get()), paths.ConfigFile)
				})).Style(smallStyle)
				ui.Spacer()
				ui.Button("打开规则与审计").OnClick(func() { a.tab.Set(5) })
				ui.Button("重新加载规则").OnClick(func() { a.loadRules(ui.Current()) })
			})

			ui.Text("管理员服务（可选）").Style(sectionStyle)
			ui.Text("是什么：一个以 LocalSystem 运行的本地服务，帮助 UniStore 执行需要管理员权限的机器级操作（HKLM 注册表、Program Files、系统级清理），装一次后无需反复确认 UAC。").Style(smallStyle)
			ui.Text("什么时候需要：普通用户级安装、卸载、清理不需要它；只有机器级操作才需要。安装/卸载会弹出 Windows UAC 确认；服务数据保存在 " + servicePaths.Root + "（BC- 同样是历史兼容名）。").Style(smallStyle)
			ui.Text(a.serviceStatus).Style(s.Of(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent)))
			ui.Row().Style(rowStyle).Children(func() {
				ui.Button("检查服务状态").OnClick(func() { a.checkServiceStatus(ui.Current()) })
				ui.Button("安装并启动服务（管理员）").OnClick(func() { a.runServiceAction(ui.Current(), "install") })
				ui.Button("卸载服务（管理员）").OnClick(func() { a.runServiceAction(ui.Current(), "uninstall") })
				ui.Button("打开服务数据目录").OnClick(func() { a.openSettingsPath(servicePaths.Root, false) })
			})
			ui.Text(a.settingsMsg).Style(smallStyle)
		})
	})
}

func (a *guiApp) reloadSettingsOfficialJSON() {
	a.customSourceJSON.Set(a.core.Official.CustomJSON())
	a.settingsMsg.Set("已从磁盘读取官网源配置；如修改了文件内容，请点击“保存并重载”让校验与来源列表生效。")
}

func (a *guiApp) saveSettingsOfficialJSON(c *ui.Context) {
	raw := a.customSourceJSON.Get()
	a.settingsMsg.Set("正在保存官网源配置 …")
	go func() {
		err := a.core.Official.SaveCustomJSON(raw)
		if err != nil {
			c.Post(func() {
				a.settingsMsg.Set("保存官网源配置失败：" + err.Error())
				a.status.Set("保存官网源配置失败")
			})
			return
		}
		c.Post(func() {
			a.customSourceJSON.Set(a.core.Official.CustomJSON())
			a.settingsMsg.Set("官网源配置已保存并热重载。")
			a.status.Set("官网源配置已保存")
			a.loadSources(c)
		})
	}()
}

func (a *guiApp) openSettingsPath(path string, reveal bool) {
	path = strings.TrimSpace(path)
	if path == "" {
		return
	}
	if reveal {
		if _, err := os.Stat(path); err == nil {
			_ = exec.Command("explorer.exe", "/select,"+path).Start()
			return
		}
		path = filepath.Dir(path)
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		a.settingsMsg.Set("无法创建/打开目录：" + err.Error())
		return
	}
	if err := exec.Command("explorer.exe", path).Start(); err != nil {
		a.settingsMsg.Set("无法打开目录：" + err.Error())
	}
}

func formatServiceStatus(st privileged.ServiceStatus) string {
	if !st.Running {
		return "服务状态：未运行（可选；可能尚未安装或未启动，普通用户级功能不受影响）"
	}
	elevated := "否"
	if st.Elevated {
		elevated = "是"
	}
	user := strings.TrimSpace(st.User)
	if user == "" {
		user = "-"
	}
	version := strings.TrimSpace(st.Version)
	if version == "" {
		version = "-"
	}
	return fmt.Sprintf("服务状态：运行中（管理员权限=%s，用户=%s，版本=%s）", elevated, user, version)
}

func (a *guiApp) checkServiceStatus(c *ui.Context) {
	a.serviceStatus.Set("正在检查管理员服务状态 …")
	go func() {
		st := privileged.NewClient().Status(context.Background())
		c.Post(func() {
			a.serviceStatus.Set(formatServiceStatus(st))
			if st.Running {
				a.status.Set("管理员服务：运行中")
			} else {
				a.status.Set("管理员服务：未运行（可选）")
			}
		})
	}()
}

func (a *guiApp) runServiceAction(c *ui.Context, action string) {
	if a.serviceBusy.Get() {
		c.Toast("服务操作正在进行中，请等待完成")
		return
	}
	scriptName, verb := "install-service.ps1", "安装并启动"
	if action == "uninstall" {
		scriptName, verb = "uninstall-service.ps1", "卸载"
	}
	script, err := findServiceScript(scriptName)
	if err != nil {
		a.settingsMsg.Set("无法执行：" + err.Error())
		c.Toast("找不到服务脚本")
		return
	}
	a.serviceBusy.Set(true)
	a.serviceStatus.Set("正在等待管理员确认（UAC）并" + verb + "服务 …")
	a.settingsMsg.Set("即将通过 Windows UAC 运行：" + script)
	go func() {
		out, runErr := runElevatedPowerShellScript(context.Background(), script)
		st := privileged.NewClient().Status(context.Background())
		c.Post(func() {
			a.serviceBusy.Set(false)
			a.serviceStatus.Set(formatServiceStatus(st))
			if runErr != nil {
				msg := "服务操作未完成（可能取消了 UAC 或脚本失败）：" + compactSettingsText(out+" "+runErr.Error(), 400)
				a.settingsMsg.Set(msg)
				a.status.Set("管理员服务操作未完成")
				return
			}
			a.settingsMsg.Set(verb + "服务操作完成；当前状态：" + formatServiceStatus(st) + "。安装日志：%ProgramData%\\BC-UniStore\\install-service.log")
			a.status.Set("管理员服务：" + verb + "完成")
		})
	}()
}

func compactSettingsText(text string, max int) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) <= max {
		return text
	}
	return text[:max] + "…"
}

func runElevatedPowerShellScript(ctx context.Context, script string) (string, error) {
	quoted := `"` + script + `"`
	arg := strings.ReplaceAll(quoted, "'", "''")
	command := fmt.Sprintf(`$p = Start-Process -FilePath 'powershell.exe' -Verb RunAs -ArgumentList @('-NoProfile','-ExecutionPolicy','Bypass','-File','%s') -PassThru -Wait; exit $p.ExitCode`, arg)
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", command)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func findServiceScript(name string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	cwd, _ := os.Getwd()
	return findServiceScriptIn(filepath.Dir(exe), cwd, name)
}

// findServiceScriptIn accepts both layouts: release zip (unistore.exe next to
// scripts\) and repository development (bin\unistore.exe with ..\scripts\).
func findServiceScriptIn(exeDir, cwd, name string) (string, error) {
	candidates := []string{
		filepath.Join(exeDir, "scripts", name),
		filepath.Join(exeDir, "..", "scripts", name),
		filepath.Join(cwd, "scripts", name),
	}
	for _, candidate := range candidates {
		p, err := filepath.Abs(candidate)
		if err != nil {
			continue
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("未找到服务脚本 %s（应位于 unistore.exe 同目录或上级目录的 scripts\\ 中）", name)
}
