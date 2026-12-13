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
func submoduleMenu(proc *app.Process, host *app.Host, actOps app.OpsMod, actApp toastActs, m menu, r *app.Repo, p string) {
	s, _ := r.Submodule(p)
	inited := s.Inited()
	m.Item(i18n.T("添加为仓库…")).Disabled(!inited).Do(func() {
		actOps.AddSubmoduleRepo(r, p)
	})
	m.Item(i18n.T("在新窗口中打开")).Disabled(!inited).Do(func() {
		actOps.SubmoduleWindow(r, p)
	})
	m.Separator()
	if !inited {
		m.Item(i18n.T("初始化并更新…")).Do(func() {
			actOps.InitSubmodule(r, p)
		})
	} else {
		m.Item(i18n.T("更新到父仓库记录的提交…")).Do(func() {
			actOps.UpdateSubmodule(r, p)
		})
	}
	m.Separator()
	m.Item(i18n.T("在 Finder 中显示")).Do(func() {
		if dir, ok := actOps.SubmoduleDir(r, p); ok {
			host.InFinder(dir)
		}
	})
	m.Item(i18n.T("复制 URL")).Disabled(s.URL == "").Do(func() {
		proc.CopyText(s.URL)
		actApp.ShowToast(i18n.Tf("已复制 %s 的地址", p))
	})
	m.Item(i18n.T("复制仓库内路径")).Do(func() {
		proc.CopyText(p)
	})
}

// submoduleItems 是仓库菜单里"子模块"下面的：每个子模块一项（点了在文件树里选中它），最后全部初始化并更新。
func submoduleItems(initAllSubmodules func(r *app.Repo), reveal func(r *app.Repo, rel string), m menu, r *app.Repo) {
	if len(r.Extra.Subs) == 0 {
		m.Item(i18n.T("没有子模块")).Disabled(true)
		return
	}
	for _, s := range r.Extra.Subs {
		m.Item(s.Path + " · " + git.Short(s.Head) + " · " + s.StateText()).Do(func() {
			reveal(r, s.Path)
		})
	}
	m.Separator()
	m.Item(i18n.T("全部初始化并更新…")).Do(func() {
		initAllSubmodules(r)
	})
}

// subDiff 是子模块那一项的 Diff 标签：两次提交（d.Info），下面添加为仓库 / 在新窗口中打开它。
func subDiff(addSubmoduleRepo func(r *app.Repo, p string), repoOf func(d *docs.Doc) *app.Repo, submoduleWindow func(r *app.Repo, p string), d *docs.Doc) {
	r := repoOf(d)
	wui.Column().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Center), style.Justify(style.Center), style.Gap(6), style.Padding(16)).Children(func() {
		wui.Icon(iconSubmodule).Style(style.FontSize(iconEmpty), style.TextColor(style.Palette.TextMuted.Alpha(0.8)))
		wui.Text(d.Info).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.Align(style.Center), style.Justify(style.Center))
		wui.Text(i18n.T("子模块是另一个仓库：父仓库只记着它的一次提交，里面的改动在它自己那边看")).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted.Alpha(0.8)), style.Align(style.Center), style.Justify(style.Center))
		if r == nil {
			return
		}
		p := d.Change.Path
		wui.Row().Style(style.Gap(8), style.Padding(6, 0, 0, 0)).Children(func() {
			wui.Button(i18n.T("添加为仓库…")).Style(style.FontSize(11.5)).Tooltip(i18n.T("把子模块添加为工作区里的仓库，和别的仓库一起看")).OnClick(func() {
				addSubmoduleRepo(r, p)
			})
			wui.Button(i18n.T("在新窗口中打开子模块")).Style(style.FontSize(11.5)).Tooltip(i18n.T("在新窗口里把子模块当工作区打开")).OnClick(func() {
				submoduleWindow(r, p)
			})
		})
	})
}
