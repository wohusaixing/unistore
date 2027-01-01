package gui

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"unistore/internal/githubreleases"
	"unistore/internal/officialsite"
	"unistore/internal/packages"
)

type sourceSearchRow struct {
	Key     string
	Kind    string
	Name    string
	ID      string
	Version string
	Detail  string
}

func wingetSearchRows(rows []packages.Package) []sourceSearchRow {
	out := make([]sourceSearchRow, 0, len(rows))
	for _, p := range rows {
		out = append(out, sourceSearchRow{
			Key: "winget/" + p.ID, Kind: "Winget", Name: p.Name, ID: p.ID,
			Version: p.Version, Detail: p.Source,
		})
	}
	return out
}

func githubSearchRows(rows []githubreleases.Repo) []sourceSearchRow {
	out := make([]sourceSearchRow, 0, len(rows))
	for _, repo := range rows {
		detail := repo.Description
		if detail == "" {
			detail = repo.Language
		}
		out = append(out, sourceSearchRow{
			Key: "github/" + repo.FullName, Kind: "GitHub", Name: repo.FullName, ID: repo.FullName,
			Version: repo.UpdatedAt, Detail: detail,
		})
	}
	return out
}

func officialSearchRows(rows []officialsite.Manifest, query string) []sourceSearchRow {
	query = strings.ToLower(strings.TrimSpace(query))
	out := make([]sourceSearchRow, 0, len(rows))
	for _, manifest := range rows {
		if query != "" {
			haystack := strings.ToLower(manifest.ID + " " + manifest.Name + " " + manifest.Publisher + " " + manifest.DetectName)
			if !strings.Contains(haystack, query) {
				continue
			}
		}
		channels := make([]string, 0, len(manifest.Channels))
		for channel := range manifest.Channels {
			channels = append(channels, channel)
		}
		sort.Strings(channels)
		out = append(out, sourceSearchRow{
			Key: "official/" + manifest.ID, Kind: "官网", Name: manifest.Name, ID: manifest.ID,
			Version: strings.Join(channels, " / "), Detail: manifest.Publisher,
		})
	}
	return out
}

func (a *guiApp) searchSources(c *ui.Context) {
	query := strings.TrimSpace(a.sourceQuery.Get())
	if query == "" {
		c.Toast("请输入软件名称")
		return
	}
	source := a.installSource.Get()
	a.searchMsg.Set("正在按名称搜索 …")
	go func() {
		ctx := context.Background()
		var rows []sourceSearchRow
		var err error
		switch source {
		case 1:
			var repos []githubreleases.Repo
			repos, err = a.core.Github.Search(ctx, query, 20)
			rows = githubSearchRows(repos)
		case 2:
			rows = officialSearchRows(a.core.Official.List(), query)
		default:
			var pkgs []packages.Package
			pkgs, err = a.core.Software.Search(ctx, query, 20)
			rows = wingetSearchRows(pkgs)
		}
		c.Post(func() {
			if err != nil {
				a.searchRows.Set(nil)
				a.searchMsg.Set("搜索失败：" + err.Error())
				a.status.Set("搜索失败：" + err.Error())
				return
			}
			a.searchRows.Set(rows)
			a.selectedSearch.Set("")
			if len(rows) == 0 {
				a.searchMsg.Set("没有找到匹配的软件")
				a.status.Set("搜索结果：0 个")
				return
			}
			a.searchMsg.Set(fmt.Sprintf("找到 %d 个结果；双击填入，或选中后点“安装 / 升级所选结果”。", len(rows)))
			a.status.Set(fmt.Sprintf("搜索结果：%d 个", len(rows)))
		})
	}()
}

func (a *guiApp) applySearchResult(row sourceSearchRow) {
	switch row.Kind {
	case "GitHub":
		a.installSource.Set(1)
		a.installID.Set(row.ID)
		a.installVersion.Set("")
	case "官网":
		a.installSource.Set(2)
		a.installID.Set(row.ID)
		a.installVersion.Set(firstOfficialChannel(row.Version))
	default:
		a.installSource.Set(0)
		a.installID.Set(row.ID)
		a.installVersion.Set("")
	}
	a.softwareMessage.Set("已填入 " + row.Kind + " 来源：" + row.Name + "（" + row.ID + "）；点击“安装 / 升级”开始。")
}

func (a *guiApp) installSelectedSearch(c *ui.Context) {
	key := a.selectedSearch.Get()
	if key == "" {
		c.Toast("请先选中搜索结果")
		return
	}
	for _, row := range a.searchRows.Get() {
		if row.Key == key {
			a.applySearchResult(row)
			a.runInstallAny(c)
			return
		}
	}
	c.Toast("搜索结果已变化，请重新搜索")
}
