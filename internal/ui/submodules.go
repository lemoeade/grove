package ui

import (
	"path/filepath"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 子模块的界面：文件树里那一行的提示和右键菜单、仓库菜单里的"子模块"、Git 栏里子模块那一项的 Diff。
// 操作都在 app/submodules.go。

// subTip 是文件树里初始化过的子模块那一行的提示：记的哪次提交、状态、双击做什么。
func subTip(r *app.Repo, p string) string {
	s, _ := r.Submodule(p)
	return i18n.Tf("子模块 · 记录的是 %s · %s\n双击添加为工作区里的仓库", git.Short(s.Head), s.StateText())
}

// submoduleMenuOpsActs 是 submoduleMenu 要Git 操作模块做的事（app.OpsMod 满足它）。
type submoduleMenuOpsActs interface {
	AddSubmoduleRepo(r *app.Repo, p string)
	InitSubmodule(r *app.Repo, p string)
	SubmoduleWindow(r *app.Repo, p string)
	UpdateSubmodule(r *app.Repo, p string)
}

// submoduleMenuAppActs 是 submoduleMenu 要应用做的事（*app.App 满足它）。
type submoduleMenuAppActs interface {
	ShowToast(msg string)
}

// submoduleMenu 是文件树里子模块那一行的右键菜单。
func submoduleMenu(proc *app.Process, host *app.Host, actOps submoduleMenuOpsActs, actApp submoduleMenuAppActs, m menu, r *app.Repo, p string) {
	s, _ := r.Submodule(p)
	inited := s.Inited()
	if m.Item(i18n.T("添加为仓库…")).Disabled(!inited).Chosen() {
		actOps.AddSubmoduleRepo(r, p)
	}
	if m.Item(i18n.T("在新窗口中打开")).Disabled(!inited).Chosen() {
		actOps.SubmoduleWindow(r, p)
	}
	m.Separator()
	if !inited {
		if m.Item(i18n.T("初始化并更新…")).Chosen() {
			actOps.InitSubmodule(r, p)
		}
	} else if m.Item(i18n.T("更新到父仓库记录的提交…")).Chosen() {
		actOps.UpdateSubmodule(r, p)
	}
	m.Separator()
	if m.Item(i18n.T("在 Finder 中显示")).Chosen() {
		host.InFinder(filepath.Join(r.Root, filepath.FromSlash(p)))
	}
	if m.Item(i18n.T("复制 URL")).Disabled(s.URL == "").Chosen() {
		proc.CopyText(s.URL)
		actApp.ShowToast(i18n.Tf("已复制 %s 的地址", p))
	}
	if m.Item(i18n.T("复制仓库内路径")).Chosen() {
		proc.CopyText(p)
	}
}

// submoduleItems 是仓库菜单里"子模块"下面的：每个子模块一项（点了在文件树里选中它），最后全部初始化并更新。
func submoduleItems(initAllSubmodules func(r *app.Repo), reveal func(r *app.Repo, rel string), m menu, r *app.Repo) {
	if len(r.Extra.Subs) == 0 {
		m.Item(i18n.T("没有子模块")).Disabled(true)
		return
	}
	for _, s := range r.Extra.Subs {
		if m.Item(s.Path + " · " + git.Short(s.Head) + " · " + s.StateText()).Chosen() {
			reveal(r, s.Path)
		}
	}
	m.Separator()
	if m.Item(i18n.T("全部初始化并更新…")).Chosen() {
		initAllSubmodules(r)
	}
}

// subDiff 是子模块那一项的 Diff 标签：两次提交（d.Info），下面添加为仓库 / 在新窗口中打开它。
func subDiff(addSubmoduleRepo func(r *app.Repo, p string), repoOf func(d *docs.Doc) *app.Repo, submoduleWindow func(r *app.Repo, p string), c *wui.Context, d *docs.Doc) {
	t := c.Theme()
	r := repoOf(d)
	wui.Column(c).Grow(1).MinHeight(0).AlignItems(wui.Center).Justify(wui.Center).Gap(6).Padding(16).Children(func() {
		wui.Icon(c, iconSubmodule).FontSize(iconEmpty).TextColor(t.TextMuted.Alpha(0.8))
		wui.Text(c, d.Info).FontSize(13).FontWeight(600).TextColor(t.TextMuted).Center()
		wui.Text(c, i18n.T("子模块是另一个仓库：父仓库只记着它的一次提交，里面的改动在它自己那边看")).FontSize(11).TextColor(t.TextMuted.Alpha(0.8)).Center()
		if r == nil {
			return
		}
		p := d.Change.Path
		wui.Row(c).Gap(8).Padding(6, 0, 0, 0).Children(func() {
			if wui.Button(c, i18n.T("添加为仓库…")).FontSize(11.5).Tooltip(i18n.T("把子模块添加为工作区里的仓库，和别的仓库一起看")).Clicked() {
				addSubmoduleRepo(r, p)
			}
			if wui.Button(c, i18n.T("在新窗口中打开子模块")).FontSize(11.5).Tooltip(i18n.T("在新窗口里把子模块当工作区打开")).Clicked() {
				submoduleWindow(r, p)
			}
		})
	})
}
