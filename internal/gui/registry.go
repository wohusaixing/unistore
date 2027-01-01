package gui

import (
	"context"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"unistore/internal/cli"
	"unistore/internal/privileged"
	"unistore/internal/registryclean"
)

type registryPane struct {
	core     *cli.App
	scan     *ui.Signal[*registryclean.ScanResult]
	selected *ui.Set[string]
	message  *ui.Signal[string]
	backups  *ui.Signal[[]registryclean.BackupInfo]
	selBack  *ui.Set[string]
	service  *ui.Signal[string]
	ask      *ui.Signal[bool]
}

func newRegistryPane(core *cli.App) *registryPane {
	return &registryPane{
		core:     core,
		scan:     ui.NewSignal[*registryclean.ScanResult](nil),
		selected: ui.NewSet[string](),
		message:  ui.NewSignal("尚未扫描。HKCU 项可直接清理；HKLM 项需要管理员服务。"),
		backups:  ui.NewSignalFunc([]registryclean.BackupInfo{}, nil),
		selBack:  ui.NewSet[string](),
		service:  ui.NewSignal("管理员服务状态未知"),
		ask:      ui.NewSignal(false),
	}
}

func (r *registryPane) pane() {
	ui.Column().Style(paneStyle).Children(func() {
		ui.Row().Style(rowStyle).Children(func() {
			ui.Button("扫描注册表残留").OnClick(func() { r.scanLocal(ui.Current()) })
			ui.Button("执行所选（HKCU）…").OnClick(func() {
				if r.selected.Len() == 0 {
					ui.Current().Toast("请选择要清理的注册表项")
					return
				}
				r.ask.Set(true)
			})
			ui.Button("刷新备份").OnClick(func() { r.loadBackups(ui.Current()) })
			ui.Button("恢复所选备份").OnClick(func() { r.restore(ui.Current()) })
			ui.Spacer()
			ui.Button("检查管理员服务").OnClick(func() { r.checkService(ui.Current()) })
			ui.Text(r.service).Style(smallStyle)
		})
		ui.Table(r.items(), func(c registryclean.Candidate) string { return c.ID }, []ui.TableColumn{
			{Title: "名称", Width: 220, Sortable: true},
			{Title: "类型", Width: 100},
			{Title: "注册表位置", Sortable: true},
			{Title: "状态", Width: 110},
		}, func(c registryclean.Candidate, col int) {
			switch col {
			case 0:
				ui.Text(c.Name).Style(s.NoWrap(true))
			case 1:
				ui.Text(string(c.Kind))
			case 2:
				ui.Text(c.RegistryPath).Style(s.NoWrap(true))
			case 3:
				if !c.Selectable {
					ui.Text("需管理员").Style(s.TextColor(s.Palette.Danger))
				} else if c.DefaultSelected {
					ui.Text("默认勾选")
				} else {
					ui.Text("需确认").Style(smallStyle)
				}
			}
		}).SelectMany(r.selected).RowLabel(func(c registryclean.Candidate) string { return c.Name }).Label("注册表残留候选").Style(fillList)
		ui.TextArea(r.message).Style(outputBox)
		ui.Table(r.backups, func(b registryclean.BackupInfo) string { return b.ID }, []ui.TableColumn{
			{Title: "备份", Width: 170},
			{Title: "项目", Width: 180},
			{Title: "位置", Sortable: true},
			{Title: "时间", Width: 150},
		}, func(b registryclean.BackupInfo, col int) {
			switch col {
			case 0:
				ui.Text(b.ID)
			case 1:
				ui.Text(b.Name)
			case 2:
				ui.Text(b.Hive + `\` + b.KeyPath).Style(s.NoWrap(true))
			case 3:
				ui.Text(b.CreatedUTC.Local().Format("2006-01-02 15:04:05"))
			}
		}).SelectMany(r.selBack).RowLabel(func(b registryclean.BackupInfo) string { return b.Name }).Label("注册表备份").Style(s.Of(s.Grow(1), s.Height(180)))
		ui.AlertDialog(r.ask, "确认清理注册表项？", "会先逐项备份；HKCU 项删除后可通过备份恢复。",
			ui.AlertButton{Label: "取消"},
			ui.AlertButton{Label: "执行清理", Destructive: true, OnClick: func() { r.execute(ui.Current()) }},
		)
	})
}

func (r *registryPane) items() *ui.Memo[[]registryclean.Candidate] {
	return ui.NewMemoFunc(func() []registryclean.Candidate {
		if sr := r.scan.Get(); sr != nil {
			return sr.Candidates
		}
		return nil
	}, nil)
}

func (r *registryPane) scanLocal(c *ui.Context) {
	r.message.Set("正在扫描注册表残留 …")
	go func() {
		result, err := r.core.Registry.Scan(registryclean.ScanRequest{})
		c.Post(func() {
			if err != nil {
				r.message.Set("扫描失败：" + err.Error())
				return
			}
			r.scan.Set(&result)
			r.selected.Clear()
			r.message.Set(fmt.Sprintf("扫描完成：%d 项。HKCU 可直接执行；HKLM 需要管理员服务。", len(result.Candidates)))
		})
	}()
}

func (r *registryPane) execute(c *ui.Context) {
	sr := r.scan.Get()
	if sr == nil {
		c.Toast("请先扫描")
		return
	}
	ids := r.selected.Keys()
	if len(ids) == 0 {
		c.Toast("没有选中的注册表项")
		return
	}
	r.message.Set("正在执行注册表清理 …")
	go func() {
		result, err := r.core.Registry.Execute(sr.ScanID, ids)
		c.Post(func() {
			if err != nil {
				r.message.Set("执行失败：" + err.Error())
				return
			}
			r.message.Set(fmt.Sprintf("清理完成：成功 %d，失败 %d，跳过 %d。备份可在下方恢复。", result.Succeeded, result.Failed, result.Skipped))
			r.selected.Clear()
			r.loadBackups(c)
		})
	}()
}

func (r *registryPane) loadBackups(c *ui.Context) {
	go func() {
		backups, err := r.core.Registry.ListBackups()
		c.Post(func() {
			if err != nil {
				r.message.Set("读取备份失败：" + err.Error())
				return
			}
			r.backups.Set(backups)
		})
	}()
}

func (r *registryPane) restore(c *ui.Context) {
	keys := r.selBack.Keys()
	if len(keys) == 0 {
		c.Toast("请选择要恢复的备份")
		return
	}
	r.message.Set("正在恢复备份 …")
	go func() {
		item, err := r.core.Registry.Restore(keys[0])
		c.Post(func() {
			if err != nil {
				r.message.Set("恢复失败：" + err.Error())
				return
			}
			r.message.Set("已恢复：" + item.Name)
			r.loadBackups(c)
		})
	}()
}

func (r *registryPane) checkService(c *ui.Context) {
	r.service.Set("正在检查管理员服务 …")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		status := privileged.NewClient().Status(ctx)
		c.Post(func() {
			if status.Running {
				r.service.Set("管理员服务：运行中（" + strings.TrimSpace(status.User) + "）")
			} else {
				r.service.Set("管理员服务：未运行（一次性安装后可用）")
			}
		})
	}()
}
