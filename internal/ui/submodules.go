package ui

import (
	"github.com/egoist/mygo/style"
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

// submoduleMenu 是文件树里子模块那一行的右键菜单。
func (c *ctxMenus) submoduleMenu(m menu, r *app.Repo, p string) {
	s, _ := r.Submodule(p)
	inited, why := s.Inited(), ""
	if !inited {
		why = i18n.T("还没初始化")
	}
	whyItem(m, i18n.T("添加为仓库…"), why).Do(func() {
		c.ops.AddSubmoduleRepo(r, p)
	})
	whyItem(m, i18n.T("在新窗口中打开"), why).Do(func() {
		c.ops.SubmoduleWindow(r, p)
	})
	m.Separator()
	if !inited {
		m.Item(i18n.T("初始化并更新…")).Do(func() {
			c.ops.InitSubmodule(r, p)
		})
	} else {
		m.Item(i18n.T("更新到父仓库记录的提交…")).Do(func() {
			c.ops.UpdateSubmodule(r, p)
		})
	}
	m.Separator()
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

// subDiff 是子模块那一项的 Diff 标签：两次提交（d.Info），下面添加为仓库 / 在新窗口中打开它。
func subDiff(addSubmoduleRepo func(r *app.Repo, p string), repoOf func(d *docs.Doc) *app.Repo, submoduleWindow func(r *app.Repo, p string), d *docs.Doc) {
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
			pushButton(i18n.T("添加为仓库…"), btnPlain).Tooltip(i18n.T("把子模块添加为工作区里的仓库，和别的仓库一起看")).OnClick(func() {
				addSubmoduleRepo(r, p)
			})
			pushButton(i18n.T("在新窗口中打开子模块"), btnPlain).Tooltip(i18n.T("在新窗口里把子模块当工作区打开")).OnClick(func() {
				submoduleWindow(r, p)
			})
		})
	})
}
