package ui

import (
	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 子模块的界面：文件树里那一行的提示和右键菜单、仓库菜单里的"子模块"、Git 栏里子模块那一项的右键菜单和 Diff。
// 操作都在 app/submodules.go。

// subTip 是文件树里初始化过的子模块那一行的提示：记的哪次提交、状态、双击做什么。
func subTip(ops app.OpsMod, r *app.Repo, p string) string {
	s, _ := r.Submodule(p)
	if ops.SubmoduleRepo(r, p) != nil {
		return i18n.Tf("子模块 · 记录的是 %s · %s\n双击跳到它的仓库", git.Short(s.Head), s.StateText())
	}
	return i18n.Tf("子模块 · 记录的是 %s · %s\n双击添加为工作区里的仓库", git.Short(s.Head), s.StateText())
}

// addSubLabel 是把子模块添加为仓库的那个按钮、那一项的字：已经添加过的是跳过去。
func addSubLabel(ops app.OpsMod, r *app.Repo, p string) string {
	if ops.SubmoduleRepo(r, p) != nil {
		return i18n.T("跳到仓库")
	}
	return i18n.T("添加为仓库")
}

// submoduleMenu 是文件树里子模块那一行的右键菜单。
func (c *ctxMenus) submoduleMenu(m menu, r *app.Repo, p string) {
	c.subOpenItems(m, r, p)
	m.Separator()
	c.subUpdateItem(m, r, p, "")
	m.Separator()
	c.subPathItems(m, r, p)
}

// subChangeMenu 是 Git 栏里子模块那一项的右键菜单：文件树里的那一套，加上历史和暂存。没有"丢弃改动…"：
// 子模块的丢弃就是更新到记录的提交。里面的改动在这里暂存不了，也更新不掉，那两项灰着说原因。
func (c *ctxMenus) subChangeMenu(m menu, r *app.Repo, ch git.Change) {
	c.subOpenItems(m, r, ch.Path)
	cmdItem(m, "file.history", app.FileHistoryWhy(r, false)).Do(func() {
		c.hist.ShowFileHistory(r, ch.Path, false)
	})
	m.Separator()
	if ch.Kind == git.Staged {
		c.stageItems(m, r, ch, false)
	} else {
		why := ""
		if !ch.SubMoved() && ch.Code != 'D' {
			why = i18n.T("检出的就是记录的提交，里面的改动要到子模块自己里处理")
		}
		whyItem(m, i18n.T("暂存"), why).Do(func() { c.ops.Stage(r, ch.Path) })
		c.subUpdateItem(m, r, ch.Path, why)
	}
	m.Separator()
	c.subPathItems(m, r, ch.Path)
}

// subOpenItems 是打开子模块 p 的两项：添加为仓库（添加过的跳过去）、在新窗口中打开。
func (c *ctxMenus) subOpenItems(m menu, r *app.Repo, p string) {
	why := ""
	if s, ok := r.Submodule(p); !ok {
		why = i18n.T(".gitmodules 里没有它")
	} else if !s.Inited() {
		why = i18n.T("还没初始化")
	}
	whyItem(m, addSubLabel(c.ops, r, p), why).Do(func() {
		c.ops.AddSubmoduleRepo(r, p)
	})
	whyItem(m, i18n.T("在新窗口中打开"), why).Do(func() {
		c.ops.SubmoduleWindow(r, p)
	})
}

// subUpdateItem 是让子模块 p 回到父仓库记录的提交的那一项，没初始化的是初始化。why 是不能更新的原因。
func (c *ctxMenus) subUpdateItem(m menu, r *app.Repo, p, why string) {
	if s, _ := r.Submodule(p); !s.Inited() {
		m.Item(i18n.T("初始化并更新…")).Do(func() {
			c.ops.InitSubmodule(r, p)
		})
		return
	}
	whyItem(m, i18n.T("更新到父仓库记录的提交…"), why).Do(func() {
		c.ops.UpdateSubmodule(r, p)
	})
}

// subPathItems 是子模块 p 在哪：访达、地址、仓库内路径。
func (c *ctxMenus) subPathItems(m menu, r *app.Repo, p string) {
	s, _ := r.Submodule(p)
	m.Item(i18n.T("在 Finder 中显示")).Do(func() {
		if dir, ok := c.ops.SubmoduleDir(r, p); ok {
			c.win.Hooks().InFinder(dir)
		}
	})
	noURL := ""
	if s.URL == "" {
		noURL = i18n.T(".gitmodules 里没写它的地址")
	}
	whyItem(m, i18n.T("复制 URL"), noURL).Do(func() {
		c.win.Proc.CopyText(s.URL)
		c.app.Say(i18n.Tf("已复制 %s 的地址", p))
	})
	m.Item(i18n.T("复制仓库内路径")).Do(func() {
		c.win.Proc.CopyText(p)
	})
}

// submoduleItems 是仓库菜单里"子模块"下面的：每个子模块一项（点了在文件树里选中它），最后全部初始化并更新。
// 读不出来时头一项是灰的一句，原因在提示里。
func (c *ctxMenus) submoduleItems(m menu, r *app.Repo) {
	if err := r.Extra.SubsErr; err != nil {
		whyItem(m, i18n.T("子模块读不出来"), err.Error())
		if len(r.Extra.Subs) == 0 {
			return
		}
		m.Separator()
	}
	if len(r.Extra.Subs) == 0 {
		m.Item(i18n.T("没有子模块")).Disabled(true)
		return
	}
	for _, s := range r.Extra.Subs {
		m.Item(s.Path + " · " + git.Short(s.Head) + " · " + s.StateText()).Do(func() {
			c.tree.Reveal(r, s.Path)
		})
	}
	m.Separator()
	m.Item(i18n.T("全部初始化并更新…")).Do(func() {
		c.ops.InitAllSubmodules(r)
	})
}

// subDiff 是子模块那一项的 Diff 标签：两次提交（d.Info），下面添加为仓库（添加过的跳过去）、在新窗口中打开它；
// 检出的不是记录的那次时还能更新回去。
func subDiff(ops app.OpsMod, repoOf func(d *docs.Doc) *app.Repo, d *docs.Doc) {
	r := repoOf(d)
	wui.Column().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Center), style.Justify(style.Center), style.Gap(6), style.Padding(16)).Children(func() {
		wui.Icon(iconSubmodule).Style(style.FontSize(iconEmpty), style.TextColor(faintIcon(theme())))
		wui.Text(d.Info).Style(style.FontSize(bodyFont), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.Align(style.Center), style.Justify(style.Center))
		wui.Text(i18n.T("子模块是另一个仓库：父仓库只记着它的一次提交，里面的改动在它自己那边看")).Style(style.FontSize(capFont), style.TextColor(faintInk(theme())), style.Align(style.Center), style.Justify(style.Center))
		if r == nil {
			return
		}
		p := d.Change.Path
		wui.Row().Style(style.Gap(8), style.Padding(6, 0, 0, 0)).Children(func() {
			pushButton(read(func() string { return addSubLabel(ops, r, p) }), btnPlain).Tooltip(func() string {
				if ops.SubmoduleRepo(r, p) != nil {
					return ""
				}
				return i18n.T("把子模块添加为工作区里的仓库，和别的仓库一起看")
			}).OnClick(func() {
				ops.AddSubmoduleRepo(r, p)
			})
			pushButton(i18n.T("在新窗口中打开子模块"), btnPlain).Tooltip(i18n.T("在新窗口里把子模块当工作区打开")).OnClick(func() {
				ops.SubmoduleWindow(r, p)
			})
			when(func() bool { return d.Change.Kind == git.Unstaged && d.Change.SubMoved() }, func() {
				pushButton(i18n.T("更新到父仓库记录的提交…"), btnPlain).OnClick(func() { ops.UpdateSubmodule(r, p) })
			})
		})
	})
}
