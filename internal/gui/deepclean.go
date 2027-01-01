package gui

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"unistore/internal/cleanup"
)

type deepRow struct {
	ID        string
	Kind      string
	Path      string
	SizeBytes int64
	Note      string
}

func (a *guiApp) deepPane() {
	ui.Column().Style(paneStyle).Children(func() {
		ui.Row().Style(rowStyle).Children(func() {
			ui.TextInput(a.deepRoot).Placeholder("要扫描的目录，例如 D:\\Projects 或 %USERPROFILE%\\Downloads").Style(s.Of(s.Width(420)))
			ui.Button("扫描重复文件").OnClick(func() { a.scanDeepDuplicates(ui.Current()) })
			ui.Button("扫描空目录/空文件").OnClick(func() { a.scanDeepEmpty(ui.Current()) })
			ui.Button("清理所选（回收站）").OnClick(func() { a.cleanDeep(ui.Current()) })
		})
		ui.Text("重复文件按大小 + SHA-256 判断，清理时保留每组第一个副本；空目录/空文件清理只删除扫描到的条目。").Style(smallStyle)
		ui.Table(a.deepRows, func(row deepRow) string { return row.ID }, []ui.TableColumn{
			{Title: "类型", Width: 110},
			{Title: "路径 / 保留副本", Width: 420, Sortable: true},
			{Title: "大小", Width: 110, Align: s.End, Sortable: true},
			{Title: "说明", Sortable: true},
		}, func(row deepRow, col int) {
			switch col {
			case 0:
				ui.Text(row.Kind)
			case 1:
				ui.Text(row.Path).Style(s.NoWrap(true))
			case 2:
				ui.Text(cleanup.FormatBytes(row.SizeBytes))
			case 3:
				ui.Text(row.Note).Style(s.NoWrap(true))
			}
		}).SelectMany(a.selectedDeep).RowLabel(func(row deepRow) string { return row.Path }).Label("深度清理结果").Style(fillList)
		ui.Text(a.deepMsg).Style(smallStyle)
	})
}

func (a *guiApp) scanDeepDuplicates(c *ui.Context) {
	root := strings.TrimSpace(a.deepRoot.Get())
	if root == "" {
		c.Toast("请输入要扫描的目录")
		return
	}
	a.status.Set("正在扫描重复文件 …")
	a.deepMsg.Set("扫描中：按文件大小分组，再计算 SHA-256 …")
	go func() {
		res, err := a.core.Deep.ScanDuplicates(root, 1024, 200000)
		c.Post(func() {
			if err != nil {
				a.deepMsg.Set("重复文件扫描失败：" + err.Error())
				a.status.Set("重复文件扫描失败")
				return
			}
			rows := make([]deepRow, 0, len(res.Groups))
			for _, group := range res.Groups {
				rows = append(rows, deepRow{
					ID: group.ID, Kind: "duplicate", Path: group.Keep, SizeBytes: group.WastedBytes,
					Note: fmt.Sprintf("%d 个相同文件；保留第一个；可释放 %s", len(group.Files), cleanup.FormatBytes(group.WastedBytes)),
				})
			}
			a.deepRows.Set(rows)
			a.deepScanID.Set(res.ScanID)
			a.deepKind.Set("duplicates")
			a.selectedDeep.Clear()
			a.deepMsg.Set(fmt.Sprintf("重复文件扫描完成：%d 组，可释放 %s；文件数 %d，耗时记录见 JSON。勾选组后清理。",
				res.GroupCount, cleanup.FormatBytes(res.WastedBytes), res.FilesConsidered))
			a.status.Set(fmt.Sprintf("重复文件：%d 组 / %s", res.GroupCount, cleanup.FormatBytes(res.WastedBytes)))
			a.loadAudit(c)
		})
	}()
}

func (a *guiApp) scanDeepEmpty(c *ui.Context) {
	root := strings.TrimSpace(a.deepRoot.Get())
	if root == "" {
		c.Toast("请输入要扫描的目录")
		return
	}
	a.status.Set("正在扫描空目录/空文件 …")
	a.deepMsg.Set("扫描中：查找空目录和零字节文件 …")
	go func() {
		res, err := a.core.Deep.ScanEmpty(root)
		c.Post(func() {
			if err != nil {
				a.deepMsg.Set("空目录/空文件扫描失败：" + err.Error())
				a.status.Set("空目录扫描失败")
				return
			}
			rows := make([]deepRow, 0, len(res.Entries))
			for _, entry := range res.Entries {
				note := "空目录"
				kind := "empty-dir"
				if entry.Kind == "file" {
					note = "零字节文件"
					kind = "empty-file"
				}
				rows = append(rows, deepRow{ID: entry.ID, Kind: kind, Path: entry.Path, SizeBytes: entry.SizeBytes, Note: note})
			}
			a.deepRows.Set(rows)
			a.deepScanID.Set(res.ScanID)
			a.deepKind.Set("empty")
			a.selectedDeep.Clear()
			a.deepMsg.Set(fmt.Sprintf("空目录/空文件扫描完成：%d 项；勾选后清理（默认送回收站）。", res.EntryCount))
			a.status.Set(fmt.Sprintf("空目录/空文件：%d 项", res.EntryCount))
			a.loadAudit(c)
		})
	}()
}

func (a *guiApp) cleanDeep(c *ui.Context) {
	ids := a.selectedDeep.Keys()
	if len(ids) == 0 {
		c.Toast("请先勾选要清理的重复组或空项")
		return
	}
	scanID := strings.TrimSpace(a.deepScanID.Get())
	kind := strings.TrimSpace(a.deepKind.Get())
	if scanID == "" {
		c.Toast("没有可执行的扫描结果")
		return
	}
	a.status.Set(fmt.Sprintf("正在清理 %d 个深度清理项 …", len(ids)))
	go func() {
		var msg string
		var err error
		if kind == "duplicates" {
			res, e := a.core.Deep.CleanDuplicates(scanID, ids, "recycle")
			err = e
			if e == nil {
				msg = fmt.Sprintf("重复文件清理：成功 %d，跳过 %d，失败 %d，释放 %s", res.Succeeded, res.Skipped, res.Failed, cleanup.FormatBytes(res.FreedBytes))
			}
		} else {
			res, e := a.core.Deep.CleanEmpty(scanID, ids, "recycle")
			err = e
			if e == nil {
				msg = fmt.Sprintf("空目录/空文件清理：成功 %d，跳过 %d，失败 %d", res.Succeeded, res.Skipped, res.Failed)
			}
		}
		c.Post(func() {
			if err != nil {
				a.deepMsg.Set("清理失败：" + err.Error())
				a.status.Set("深度清理失败")
				return
			}
			a.deepMsg.Set(msg + "（已送回收站，可从回收站恢复）")
			a.status.Set(msg)
			a.deepRows.Set(nil)
			a.selectedDeep.Clear()
			a.loadAudit(c)
		})
	}()
}
