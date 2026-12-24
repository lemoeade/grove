package ui

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
)

// ctxMenus 是窗口里的菜单（右键的，和标题栏按钮点开的）：同一个菜单在几处出现，每一处都从它这里开。
type ctxMenus struct {
	win     *app.Window
	wsp     *app.Workspace
	app     menuActs
	ed      app.EdMod
	git     app.GitMod
	hist    app.HistMod
	md      app.MDMod
	ops     app.OpsMod
	palette app.PaletteMod
	repos   app.ReposMod
	search  app.SearchMod
	space   app.SpaceMod
	term    app.TermMod
	tree    app.TreeMod
	focus   app.WinMod
	wt      app.WtMod
}

// wsMenu 是标题栏工作区按钮的菜单。
// 换工作区的在上面：打开文件夹 / 工作区文件、最近的工作区（直接列出来，点了换过去）、清除最近工作区。
func (c *ctxMenus) wsMenu(m menu) {
	shortcut(m.Item(i18n.T("打开文件夹…")), "file.openFolder").Do(func() {
		c.space.ChooseFolder()
	})
	m.Item(i18n.T("打开工作区文件…")).Do(func() {
		c.space.ChooseWsFile()
	})
	shortcut(m.Item(i18n.T("在新窗口中打开…")), "file.openFolderNewWindow").Do(func() {
		c.space.ChooseFolderNewWindow()
	})
	m.Separator()
	if recent := c.space.RecentWorkspaces(); len(recent) > 0 {
		m.Item(i18n.T("最近的工作区")).Disabled(true)
		for _, w := range recent {
			why := ""
			if w.Gone { // 灰着留在这里：多半是硬盘没接上，接上就能点
				why = app.WsGone()
			}
			whyItem(m, app.WsLabel(w.Path), why).Do(func() {
				c.space.OpenWorkspace(w.Path)
			})
		}
		m.Item(i18n.T("清除最近工作区")).Do(func() {
			c.space.ClearRecentWs()
		})
		m.Separator()
	}
	none := c.wsp.WsPath == "" // 空工作区
	shortcut(m.Item(i18n.T("添加仓库…")), "repo.add").Disabled(none).Do(func() {
		c.repos.ChooseRepoDir()
	})
	m.Item(i18n.T("克隆仓库…")).Do(func() { // 空工作区也能：克隆完当工作区打开
		c.ops.OpenClone()
	})
	if hidden := c.repos.HiddenRepos(); len(hidden) == 0 {
		m.Item(i18n.T("显示移除的工作区仓库")).Disabled(true)
	} else {
		m.Submenu(i18n.T("显示移除的工作区仓库"), func(m menu) {
			for _, h := range hidden {
				m.Item(h.Label).Do(func() { c.repos.ShowRepo(h.Root) })
			}
			if len(hidden) > 1 {
				m.Separator()
				m.Item(i18n.T("全部")).Do(c.repos.ShowAllRepos)
			}
		})
	}
	m.Item(i18n.T("刷新所有仓库")).Disabled(len(c.wsp.Repos) == 0).Do(func() {
		c.app.Exec("git.refresh")
	})
	m.Separator()
	show, cp := i18n.T("在 Finder 中显示工作区文件"), i18n.T("复制工作区文件路径")
	if c.wsp.IsFolder() {
		show, cp = i18n.T("在 Finder 中显示"), i18n.T("复制路径")
	}
	m.Item(show).Disabled(none).Do(func() {
		c.win.Host.InFinder(c.wsp.WsPath)
	})
	m.Item(cp).Disabled(none).Do(func() {
		c.win.Proc.CopyText(c.wsp.WsPath)
	})
}

const badMenuMax = 60 // "读取失败"的菜单里原因最多写几个字

// badMenu 是标题栏上"读取失败"的菜单：git 说了什么、再读一次、复制、去终端里看。
func (c *ctxMenus) badMenu(m menu, r *app.Repo) {
	line, _, _ := strings.Cut(badWhy(r), "\n") // git 的话可以有好几行，菜单里只放得下第一行的开头
	if cs := []rune(line); len(cs) > badMenuMax {
		line = string(cs[:badMenuMax]) + "…"
	}
	m.Item(line).Disabled(true)
	m.Separator()
	shortcut(m.Item(i18n.T("重试")), "git.refresh").Do(func() {
		c.app.Exec("git.refresh")
	})
	m.Item(i18n.T("复制错误")).Do(func() {
		c.win.Proc.CopyText(badWhy(r))
	})
	m.Item(i18n.T("在此打开终端")).Do(func() {
		c.term.NewTerminal(r, r.Root)
	})
}

// plainMenu 是标题栏上"无 Git"的菜单。
func (c *ctxMenus) plainMenu(m menu, r *app.Repo) {
	m.Item(i18n.Tf("%s 不是 Git 仓库", r.Name)).Disabled(true)
	m.Separator()
	m.Item(i18n.T("新建仓库（git init）")).Do(func() {
		c.ops.InitRepo(r)
	})
}

// gitMenu 是标题栏"Git 操作"的菜单，是菜单栏的 Git 菜单里常用的那些，键也一样。
func (c *ctxMenus) gitMenu(m menu, r *app.Repo) {
	if repoBusy(r) {
		queueMenu(c.wsp.NetView(), c.ops, m, r)
		m.Separator()
	}
	shortcut(whyItem(m, i18n.T("抓取（fetch --prune）"), app.FetchWhy(r)), "git.fetch").Do(func() {
		c.ops.Fetch(r)
	})
	shortcut(whyItem(m, i18n.T("拉取"), app.PullWhy(r)), "git.pull").Do(func() {
		c.ops.Pull(r)
	})
	push := i18n.T("推送")
	if app.Upstream(r) == "" {
		push = i18n.T("推送并设置上游")
	}
	shortcut(whyItem(m, push, app.PushWhy(r)), "git.push").Do(func() {
		c.ops.Push(r)
	})
	pushMenu(c.ops, m, r)
	m.Separator()
	shortcut(whyItem(m, i18n.T("暂存全部"), app.StageAllWhy(r)), "git.stageAll").Do(func() {
		c.ops.StageAll(r)
	})
	shortcut(whyItem(m, i18n.T("取消全部暂存"), app.UnstageAllWhy(r)), "git.unstageAll").Do(func() {
		c.ops.UnstageAll(r)
	})
	shortcut(whyItem(m, i18n.T("丢弃所有未暂存改动…"), app.DiscardAllWhy(r)), "git.discardAll").Danger().Do(func() {
		c.ops.DiscardAll(r)
	})
	m.Separator()
	shortcut(whyItem(m, i18n.T("贮藏改动（stash）…"), app.StashWhy(r)), "git.stash").Do(func() {
		c.git.Stash(r)
	})
	shortcut(whyItem(m, i18n.T("弹出贮藏（stash pop）"), app.StashPopWhy(r)), "git.stashPop").Do(func() {
		c.git.StashPop(r)
	})
	if w := c.git.WebOf(r); w.OK() {
		m.Separator()
		m.Item(i18n.Tf("在 %s 打开仓库", w.Site())).Do(func() {
			c.git.OpenWeb(w.Base)
		})
	}
	m.Separator()
	shortcut(m.Item(i18n.T("新建分支…")), "git.newBranch").Do(func() {
		c.ops.OpenNewBranch(r, "")
	})
	shortcut(m.Item(i18n.T("运行 git 命令…")), "git.command").Do(func() {
		c.palette.OpenPalette(">git ")
	})
}

// branchMenu 是分支按钮的菜单：本地分支（最多 30 个）、远程分支子菜单（最多 60 个）、标签子菜单（最多 60 个）、
// 合并 / 变基到、新建分支、改名 / 发布当前分支、删除分支 / 远程分支。
func (c *ctxMenus) branchMenu(m menu, r *app.Repo) {
	local, remote := branchesOf(r, false), branchesOf(r, true)
	for _, b := range local[:min(30, len(local))] {
		label := b.Name
		if b.Upstream != "" {
			label += "  → " + b.Upstream
		}
		why := app.SwitchWhy(r, b)
		if b.CheckedOutElsewhere(r.Root) { // 在别的工作树里检出着，git switch 会拒绝
			label = b.Name + " · " + why
		}
		m.Item(label).Checked(b.Current).Disabled(why != "").Do(func() {
			c.ops.SwitchBranch(r, b)
		})
	}
	if more := len(local) - 30; more > 0 {
		m.Item(app.KeyHint("git.command", "…还有 %s 个本地分支（%s 运行 git branch 看全部）", "…还有 %s 个本地分支（运行 git branch 看全部）",
			strconv.Itoa(more))).Disabled(true)
	}
	if len(local) == 0 {
		m.Item(i18n.T("没有本地分支")).Disabled(true)
	}
	m.Separator()
	if len(remote) > 0 {
		m.Submenu(i18n.T("远程分支"), func(m menu) {
			firstItems(m, remote, 60, func(b git.Branch) {
				m.Item(b.Name).Do(func() {
					c.ops.SwitchBranch(r, b)
				})
			})
		})
	}
	m.Submenu(i18n.T("标签"), func(m menu) { c.tagItems(m, r) })
	m.Separator()
	why := app.RefWhy(r)
	m.Submenu(withWhy(i18n.T("合并到当前分支"), why), func(m menu) {
		refItems(m, r, app.MergeWhy, func(b git.Branch) { c.ops.Merge(r, b) })
	}).Disabled(why != "")
	m.Submenu(withWhy(i18n.T("把当前分支变基到"), why), func(m menu) {
		refItems(m, r, app.RebaseOntoWhy, func(b git.Branch) { c.ops.RebaseOnto(r, b) })
	}).Disabled(why != "")
	m.Separator()
	shortcut(m.Item(i18n.T("新建分支…")), "git.newBranch").Do(func() {
		c.ops.OpenNewBranch(r, "")
	})
	cur, onBranch := app.CurrentBranch(r)
	whyItem(m, i18n.T("重命名当前分支…"), app.RenameBranchWhy(r)).Do(func() {
		c.ops.OpenRenameBranch(r)
	})
	if onBranch && cur.Upstream == "" && app.HasRemote(r, "origin") {
		m.Item(i18n.T("发布到 origin（推送并设置上游）")).Do(func() {
			c.ops.Push(r)
		})
	}
	m.Submenu(i18n.T("删除分支"), func(m menu) { c.deleteBranchItems(m, r) }).Danger()
	if len(remote) > 0 {
		m.Submenu(i18n.T("删除远程分支"), func(m menu) {
			firstItems(m, remote, 60, func(b git.Branch) {
				m.Item(b.Name).Do(func() {
					c.ops.DeleteRemoteBranch(r, b) // 它先问
				})
			})
		})
	}
}

// branchesOf 是 r 的本地分支，remote 为真时是远程分支。
func branchesOf(r *app.Repo, remote bool) []git.Branch {
	return slices.DeleteFunc(slices.Clone(r.Branches), func(b git.Branch) bool { return b.Remote != remote })
}

// firstItems 是菜单里长的一串：前 limit 个各由 item 画一项，还有多的写一行"…还有 N 个"。
func firstItems[T any](m menu, list []T, limit int, item func(T)) {
	for _, x := range list[:min(limit, len(list))] {
		item(x)
	}
	if more := len(list) - limit; more > 0 {
		m.Item(i18n.Tf("…还有 %s 个", strconv.Itoa(more))).Disabled(true)
	}
}

// otherBranches 是当前分支以外的本地分支（最多 30 个，item 各画一项），没有时写一行。
func otherBranches(m menu, r *app.Repo, item func(b git.Branch)) {
	others := slices.DeleteFunc(branchesOf(r, false), func(b git.Branch) bool { return b.Current })
	firstItems(m, others, 30, item)
	if len(others) == 0 {
		m.Item(i18n.T("没有别的本地分支")).Disabled(true)
	}
}

// deleteBranchItems 是分支菜单"删除分支"子菜单的内容：当前分支以外的本地分支（最多 30 个），
// 在别的工作树里检出着的灰着带原因；选了先问（app.DeleteBranch 数过提交再问）。
func (c *ctxMenus) deleteBranchItems(m menu, r *app.Repo) {
	otherBranches(m, r, func(b git.Branch) {
		whyItem(m, b.Name, app.DeleteBranchWhy(r, b)).Do(func() {
			c.ops.DeleteBranch(r, b)
		})
	})
}

// refItems 是"合并到当前分支 / 把当前分支变基到"子菜单的内容：别的本地分支（最多 30 个）、分隔、远程分支
// （最多 60 个），当前分支不列；why（MergeWhy / RebaseOntoWhy）不空的灰着带原因，选了一个就 pick 它。
func refItems(m menu, r *app.Repo, why func(*app.Repo, git.Branch) string, pick func(b git.Branch)) {
	item := func(b git.Branch) {
		whyItem(m, b.Name, why(r, b)).Do(func() {
			pick(b)
		})
	}
	otherBranches(m, r, item)
	if remote := branchesOf(r, true); len(remote) > 0 {
		m.Separator()
		firstItems(m, remote, 60, item)
	}
}

// tagItems 是分支菜单"标签"子菜单的内容：新的在前（最多 60 个），"v0.9.0 · 3 天前"，选一个右栏看它往前的历史；
// 底下新建标签、推送标签、删除标签。
func (c *ctxMenus) tagItems(m menu, r *app.Repo) {
	tagList(m, r, func(t git.Tag) {
		label := t.Name
		if ago := git.Ago(t.Date); ago != "" {
			label += " · " + ago
		}
		m.Item(label).Checked(app.HistOf(r).ViewingTag(t.Name)).Do(func() {
			c.hist.ShowTagHistory(r, t)
		})
	})
	if len(r.Tags) == 0 {
		m.Item(i18n.T("没有标签")).Disabled(true)
	}
	m.Separator()
	m.Item(i18n.T("新建标签…")).Disabled(r.Extra.Head == "").Do(func() {
		c.ops.OpenNewTag(r, "")
	})
	rm := app.TagRemote(r)
	pushWhy := app.PushTagWhy(r)
	push := i18n.T("推送标签")
	if rm != "" {
		push = i18n.Tf("推送标签到 %s", rm)
	}
	m.Submenu(withWhy(push, pushWhy), func(m menu) {
		tagList(m, r, func(t git.Tag) {
			m.Item(t.Name).Do(func() { c.ops.PushTag(r, t.Name) })
		})
		m.Separator()
		m.Item(i18n.T("全部（--tags）")).Do(func() {
			c.ops.PushTag(r, "")
		})
	}).Disabled(pushWhy != "")
	m.Submenu(i18n.T("删除标签"), func(m menu) {
		tagList(m, r, func(t git.Tag) {
			m.Item(t.Name).Do(func() { c.ops.OpenDeleteTag(r, t) })
		})
	}).Disabled(len(r.Tags) == 0).Danger()
}

// tagList 是 r 的标签，新的在前，最多 60 个，item 各画一项。
func tagList(m menu, r *app.Repo, item func(t git.Tag)) {
	for _, t := range r.Tags[:min(60, len(r.Tags))] {
		item(t)
	}
	if n := len(r.Tags) - 60; n > 0 {
		more := strconv.Itoa(n)
		if len(r.Tags) == git.MaxTags { // 只读了最新的 MaxTags 个
			more += "+"
		}
		m.Item(i18n.Tf("…还有 %s 个", more)).Disabled(true)
	}
}

// remoteItems 是仓库菜单"远程"子菜单的内容：每个远程一段，"origin  地址"（复制地址）、"抓取 origin"，
// 推送地址不一样时再一行灰的"推送：地址"，再是改名 / 删除；最底下"添加远程…"。
func (c *ctxMenus) remoteItems(m menu, r *app.Repo) {
	for i, rm := range r.Extra.Remotes {
		if i > 0 {
			m.Separator()
		}
		m.Item(rm.Name + "  " + app.RedactURL(rm.URL)).Do(func() { // 显示的遮掉令牌，复制的是原样的
			c.win.Proc.CopyText(rm.URL)
			c.app.Say(i18n.Tf("已复制 %s 的地址", rm.Name))
		})
		m.Item(i18n.Tf("抓取 %s", rm.Name)).Do(func() {
			c.ops.FetchRemote(r, rm.Name)
		})
		if rm.Push != "" {
			m.Item(i18n.Tf("推送：%s", app.RedactURL(rm.Push))).Disabled(true)
		}
		m.Item(i18n.Tf("把 %s 改名…", rm.Name)).Do(func() {
			c.ops.OpenRenameRemote(r, rm.Name)
		})
		m.Item(i18n.Tf("删除 %s…", rm.Name)).Danger().Do(func() {
			c.ops.DeleteRemote(r, rm.Name) // 它先问
		})
	}
	if len(r.Extra.Remotes) == 0 {
		m.Item(i18n.T("没有远程")).Disabled(true)
	}
	m.Separator()
	m.Item(i18n.T("添加远程…")).Do(func() {
		c.ops.OpenAddRemote(r)
	})
}

// repoMenu 是仓库行的右键菜单（文件树、Git 栏、历史）。tree 是文件树里的：多了展开 / 收起那组和粘贴。
func (c *ctxMenus) repoMenu(m menu, r *app.Repo, tree bool) {
	// 顶层只放常用的（14 项以内），不常用的收进"更多"。
	m.Item(i18n.T("在此打开终端")).Do(func() {
		c.term.NewTerminal(r, r.Root)
	})
	m.Item(i18n.T("在此搜索")).Do(func() {
		c.search.SearchIn(r, "")
	})
	c.diskItems(m, r.Root)
	if !r.Plain {
		m.Separator()
		m.Submenu(i18n.T("分支"), func(m menu) { c.branchMenu(m, r) })
	}
	if r.Extra.Head != "" {
		c.lastCommitItems(m, r)
	}
	if op := r.Extra.Ongoing; op != git.NoOp {
		m.Item(op.ContinueLabel()).Disabled(r.Status.Conflicts > 0).Do(func() {
			c.ops.ContinueOngoing(r)
		})
		if op.SkipArgs() != nil {
			skipItem(m, c.ops, r)
		}
		abortItem(m, c.ops, r)
	}
	m.Separator()
	c.newItems(m, r, "")
	if !r.Plain {
		m.Item(i18n.T("新建工作树…")).Disabled(!r.Loaded || r.Err != nil).Do(func() {
			c.wt.NewWorktree(r)
		})
	}
	if tree {
		shortcut(m.Item(i18n.T("粘贴")), "tree.paste").Disabled(!c.tree.CanPaste()).Do(func() {
			c.tree.PasteInto(r, "")
		})
	}
	m.Separator()
	m.Submenu(i18n.T("更多"), func(m menu) {
		c.repoMoreItems(m, r, tree)
	})
	m.Separator()
	m.Item(i18n.T("从列表移除")).Danger().Do(func() {
		c.app.AfterFrame(func() { c.repos.RemoveRepo(r) })
	})
}

// repoMoreItems 是仓库菜单的"更多"子菜单：刷新、重启终端、展开 / 收起、上移下移、远程、子模块、被忽略的文件、主仓库、网页。
func (c *ctxMenus) repoMoreItems(m menu, r *app.Repo, tree bool) {
	refresh := i18n.T("刷新 Git 状态")
	if r.Plain {
		refresh = i18n.T("刷新")
	}
	m.Item(refresh).Disabled(r.Loading).Do(func() {
		c.repos.RefreshRepo(r, app.WhyManual)
	})
	m.Item(i18n.T("重新启动终端")).Do(func() {
		c.term.RestartTerm(r)
	})
	if tree {
		m.Item(i18n.T("展开有改动的目录")).Disabled(!app.HasChanges(r)).Do(func() {
			c.tree.ExpandChanged(r)
		})
		m.Item(i18n.T("收起其他仓库")).Disabled(len(c.wsp.Repos) < 2).Do(func() {
			c.tree.CollapseOtherRepos(r)
		})
	}
	// 和拖仓库行一样（MoveRepo）：只在同一组里挪，到头了灰着。键盘走法：文件树里光标停在仓库行上按 ⇧F10 / 菜单键，
	// 在那一行下面打开 Grove 画的这份菜单（第一项高亮），↑↓ 挪到"更多"、→ 进去，再挪到上移 / 下移、回车
	m.Separator()
	at := func() int { return slices.Index(c.wsp.Repos, r) } // 点的时候再找：菜单开着时列表可能变了
	m.Item(i18n.T("上移")).Disabled(!c.repos.CanMoveRepo(r, at()-1)).Do(func() {
		c.app.AfterFrame(func() { c.repos.MoveRepo(r, at()-1) })
	})
	m.Item(i18n.T("下移")).Disabled(!c.repos.CanMoveRepo(r, at()+1)).Do(func() {
		c.app.AfterFrame(func() { c.repos.MoveRepo(r, at()+1) })
	})
	if !r.Plain {
		m.Separator()
		m.Submenu(i18n.T("远程"), func(m menu) { c.remoteItems(m, r) })
		m.Submenu(i18n.T("子模块"), func(m menu) { c.submoduleItems(m, r) })
		m.Item(i18n.T("显示被忽略的文件")).Checked(c.win.Shared.Settings.ShowIgnored).Do(func() {
			c.tree.ToggleShowIgnored()
		})
		if r.Wt.Linked {
			m.Item(i18n.T("打开主仓库")).Disabled(r.Wt.MainRoot == "").Do(func() {
				c.wt.OpenMainRepo(r)
			})
		}
	}
	if w := c.git.WebOf(r); w.OK() {
		m.Item(i18n.Tf("在 %s 打开", w.Site())).Do(func() {
			c.git.OpenWeb(w.Base)
		})
	}
}

// newItems 是右键菜单里的"新建文件… / 新建文件夹…"，建在仓库的 dir 目录下。
func (c *ctxMenus) newItems(m menu, r *app.Repo, dir string) {
	shortcut(m.Item(i18n.T("新建文件…")), "file.new").Do(func() {
		c.tree.StartNew(r, dir, false)
	})
	shortcut(m.Item(i18n.T("新建文件夹…")), "file.newFolder").Do(func() {
		c.tree.StartNew(r, dir, true)
	})
}

// fileMenu 是文件树里文件和目录的右键菜单。顶层只放常用的（14 项以内），不常用的收进"更多"。
// 分组：打开查看（目录是展开 / 收起、终端、搜索、新建）| 暂存（有改动才有）| 访达和路径 |
// 复制粘贴 | 重命名、废纸篓 | 更多。指向目录的链接能展开，别的和文件一样。链接里面的行见 linkedMenu。
func (c *ctxMenus) fileMenu(m menu, r *app.Repo, row files.Row) {
	if row.Sub != 0 {
		c.submoduleMenu(m, r, row.Path)
		return
	}
	if row.Linked {
		c.linkedMenu(m, r, row)
		return
	}
	tr := app.TreeRow{Repo: r, Row: row}
	full := filepath.Join(r.Root, filepath.FromSlash(row.Path))
	isLink := tr.DirLink()
	asDir := row.Dir && !isLink
	c.openItems(m, r, row)
	if row.Dir {
		m.Item(i18n.T("在此打开终端")).Do(func() {
			c.term.NewTerminal(r, full)
		})
		if !isLink {
			m.Item(i18n.T("在此搜索")).Do(func() {
				c.search.SearchIn(r, row.Path)
			})
			m.Separator()
			c.newItems(m, r, row.Path)
		}
	} else {
		noDiff := ""
		if row.Code == 0 {
			noDiff = i18n.T("没有改动")
		}
		whyItem(m, i18n.T("查看 diff"), noDiff).Do(func() {
			c.ed.ShowDiffFor(r, row.Path)
		})
		m.Item(i18n.T("查看文件历史")).Disabled(row.Code == '?' || r.Plain).Do(func() {
			c.hist.ShowFileHistory(r, row.Path, false)
		})
	}
	if !r.Plain && !asDir {
		sep := true
		for _, ch := range r.Status.Changes {
			if ch.Path == row.Path && ch.Kind != git.InCommit {
				if sep {
					m.Separator()
					sep = false
				}
				c.stageItems(m, r, ch, true)
			}
		}
	}
	m.Separator()
	c.diskItems(m, full)
	m.Item(i18n.T("复制仓库内路径")).Do(func() {
		c.win.Proc.CopyText(row.Path)
	})
	m.Separator()
	c.clipItems(m, tr, []app.TreeRow{tr})
	m.Separator()
	shortcut(m.Item(i18n.T("重命名…")), "tree.rename").Do(func() {
		c.tree.StartRename(r, row.Path, asDir)
	})
	shortcut(m.Item(i18n.T("移到废纸篓…")).Danger(), "tree.trash").Do(func() {
		c.tree.TrashPath(r, row.Path, asDir)
	})
	m.Separator()
	m.Submenu(i18n.T("更多"), func(m menu) { c.fileMoreItems(m, tr, full) })
}

// fileMoreItems 是文件和目录菜单的"更多"子菜单：目录的收起和历史，文件的本地历史、运行、比较 |
// .gitignore | 快速查看、默认应用、网页。
func (c *ctxMenus) fileMoreItems(m menu, tr app.TreeRow, full string) {
	r, row := tr.Repo, tr.Row
	isLink := tr.DirLink()
	if row.Dir {
		m.Item(i18n.T("收起所有目录")).Do(func() {
			c.tree.CollapseAll()
		})
		if isLink {
			m.Item(i18n.T("查看文件历史")).Disabled(row.Code == '?' || r.Plain).Do(func() {
				c.hist.ShowFileHistory(r, row.Path, false)
			})
		} else {
			m.Item(i18n.T("查看目录历史")).Disabled(r.Plain).Do(func() {
				c.hist.ShowFileHistory(r, row.Path, true)
			})
		}
	} else {
		c.localHistItem(m, full)
		if tks := c.term.TasksOf(r, row.Path); len(tks) > 0 { // 仓库根的 package.json / Makefile / justfile……：挑一个跑
			m.Submenu(i18n.T("运行"), func(m menu) {
				for _, tk := range tks {
					m.Item(tk.Cmd).Do(func() {
						c.term.RunTask(r, tk)
					})
				}
			})
		}
		m.Separator()
		c.compareItems(m, r, row.Path)
	}
	if !r.Plain {
		m.Separator()
		m.Item(i18n.T("添加到 .gitignore")).Disabled(!app.CanIgnore([]app.TreeRow{tr})).Do(func() {
			c.tree.IgnoreRows([]app.TreeRow{tr})
		})
	}
	w := c.git.WebOf(r)
	m.Separator()
	shortcut(m.Item(i18n.T("快速查看")), "tree.quickLook").Do(func() {
		c.tree.QuickLook(full)
	})
	if !row.Dir {
		m.Item(i18n.T("用默认应用打开")).Do(func() {
			openWithDefault(c.win.Hooks(), c.app.Fail, full)
		})
	}
	if w.OK() {
		m.Item(i18n.Tf("在 %s 打开", w.Site())).Disabled(row.Code == '?' || row.Code == 'A').Do(func() {
			c.git.OpenWeb(w.File(r.WebRef(), row.Path, row.Dir && !isLink))
		})
	}
}

// openItems 是文件树一行的菜单最上面的：目录是展开 / 收起，文件是打开、在侧边打开。
func (c *ctxMenus) openItems(m menu, r *app.Repo, row files.Row) {
	if row.Dir {
		m.Item(foldLabel(row.Open)).Do(func() {
			c.tree.ToggleDir(r, row.Path)
		})
		return
	}
	m.Item(i18n.T("打开")).Do(func() {
		c.ed.OpenFile(r, row.Path, true)
	})
	shortcut(m.Item(i18n.T("在侧边打开")), "tree.openSide").Do(func() {
		c.ed.OpenFileSide(r, row.Path)
	})
}

// foldLabel 是展开 / 收起那一项现在写哪个。
func foldLabel(open bool) string {
	if open {
		return i18n.T("收起")
	}
	return i18n.T("展开")
}

// diskItems 是在访达中显示、复制磁盘上的 path。
func (c *ctxMenus) diskItems(m menu, path string) {
	m.Item(i18n.T("在 Finder 中显示")).Do(func() {
		c.win.Host.InFinder(path)
	})
	m.Item(i18n.T("复制路径")).Do(func() {
		c.win.Proc.CopyText(path)
	})
}

// linkedMenu 是指向目录的链接里面的行的右键菜单：只能展开 / 打开、在访达中显示、复制路径
// （它们在链接指向的地方：不新建、不重命名、不删，也没有 git 状态）。
func (c *ctxMenus) linkedMenu(m menu, r *app.Repo, row files.Row) {
	full := filepath.Join(r.Root, filepath.FromSlash(row.Path))
	c.openItems(m, r, row)
	m.Separator()
	c.diskItems(m, full)
}

// clipItems 是复制 / 粘贴 / 创建副本：复制、创建副本对 rows，粘贴到 at 那行（PasteDir），⌘C 记下的没有时灰着。
func (c *ctxMenus) clipItems(m menu, at app.TreeRow, rows []app.TreeRow) {
	copyLabel, dupLabel := i18n.T("复制"), i18n.T("创建副本")
	if len(rows) > 1 {
		copyLabel, dupLabel = i18n.Tn("复制 %d 项", len(rows)), i18n.Tn("创建 %d 个副本", len(rows))
	}
	shortcut(m.Item(copyLabel), "tree.copy").Do(func() {
		c.tree.CopyRows(rows)
	})
	shortcut(m.Item(i18n.T("粘贴")), "tree.paste").Disabled(!c.tree.CanPaste()).Do(func() {
		c.tree.PasteInto(at.Repo, app.PasteDir(at))
	})
	shortcut(m.Item(dupLabel), "tree.duplicate").Do(func() {
		c.tree.DuplicateRows(rows)
	})
}

// compareItems 是文件行右键里比较的三项：选择以进行比较、与已选的比较（选过别的文件才有）、与剪贴板比较
// （建菜单时不读剪贴板：读系统剪贴板要回主线程，空着的点了再说）。
func (c *ctxMenus) compareItems(m menu, r *app.Repo, rel string) {
	m.Item(i18n.T("选择以进行比较")).Do(func() {
		c.tree.SelectForCompare(r, rel)
	})
	if c.tree.CanCompareWithSel(r, rel) {
		m.Item(i18n.Tf("与 %s 比较", c.tree.CompareSelName())).Do(func() {
			c.tree.CompareWithSel(r, rel)
		})
	}
	m.Item(i18n.T("与剪贴板比较")).Do(func() {
		c.tree.CompareClipboard(r, rel)
	})
}

// chosenMenu 是文件树里选了多行、右键其中一行（at）时的菜单：作用于选中的全部（可以跨仓库），粘贴到 at 那行。
// 看历史、重命名只对一项，灰着；选中里有仓库行时不能移到废纸篓。选中里有链接目录里面的行时只能打开、
// 在访达中显示、复制路径（同 linkedMenu）。
func (c *ctxMenus) chosenMenu(m menu, at app.TreeRow, rows []app.TreeRow) {
	n, nf, nc := len(rows), app.Files(rows), app.Changed(rows)
	m.Item(i18n.Tn("打开 %d 个文件", nf)).Disabled(nf == 0).Do(func() {
		c.tree.OpenRows(rows)
	})
	shortcut(m.Item(i18n.Tn("在侧边打开 %d 个文件", nf)), "tree.openSide").Disabled(nf == 0).Do(func() {
		c.tree.OpenRowsSide(rows)
	})
	if app.CanCompareRows(rows) {
		m.Item(i18n.T("比较这两个文件")).Do(func() {
			c.tree.CompareRows(rows)
		})
	}
	if app.HasLinked(rows) {
		m.Separator()
		m.Item(i18n.T("在 Finder 中显示")).Do(func() {
			c.tree.RevealRows(rows)
		})
		m.Item(i18n.Tn("复制 %d 个路径", n)).Do(func() {
			c.win.Proc.CopyText(app.RowPaths(rows, false))
		})
		return
	}
	m.Item(i18n.Tn("查看 %d 个文件的 diff", nc)).Disabled(nc == 0).Do(func() {
		c.tree.DiffRows(rows)
	})
	whyItem(m, i18n.T("查看文件历史"), i18n.T("只能查看一个文件的历史"))
	m.Separator()
	m.Item(i18n.T("添加到 .gitignore")).Disabled(!app.CanIgnore(rows)).Do(func() {
		c.tree.IgnoreRows(rows)
	})
	m.Separator()
	m.Item(i18n.T("在 Finder 中显示")).Do(func() {
		c.tree.RevealRows(rows)
	})
	m.Item(i18n.Tn("复制 %d 个路径", n)).Do(func() {
		c.win.Proc.CopyText(app.RowPaths(rows, false))
	})
	m.Item(i18n.Tn("复制 %d 个仓库内路径", n)).Do(func() {
		c.win.Proc.CopyText(app.RowPaths(rows, true))
	})
	m.Separator()
	c.clipItems(m, at, rows)
	m.Separator()
	shortcut(whyItem(m, i18n.T("重命名…"), i18n.T("一次只能重命名一项")), "tree.rename")
	shortcut(m.Item(i18n.Tn("把 %d 项移到废纸篓…", n)).Danger(), "tree.trash").Disabled(app.HasRoot(rows)).Do(func() {
		c.tree.TrashRows(rows)
	})
}

// chosenChangeMenu 是 Git 栏里选了好几项变更、右键其中一项时的菜单：作用于选中的全部（可以跨仓库）；冲突不暂存、不丢弃。
func (c *ctxMenus) chosenChangeMenu(m menu, rows []app.ChangeRow) {
	n := len(rows)
	ns, nu := app.CountChanges(rows, app.CanStage), app.CountChanges(rows, app.CanUnstage)
	m.Item(i18n.Tn("查看 %d 个文件的 diff", n)).Shortcut(0, wui.KeyEnter).Do(func() {
		c.git.OpenDiffs(rows)
	})
	m.Separator()
	m.Item(i18n.Tn("暂存 %d 项", ns)).Disabled(ns == 0).Do(func() {
		c.git.StageChanges(rows)
	})
	m.Item(i18n.Tn("取消暂存 %d 项", nu)).Disabled(nu == 0).Do(func() {
		c.git.UnstageChanges(rows)
	})
	m.Item(i18n.Tn("丢弃 %d 项改动…", ns)).Disabled(ns == 0).Danger().Do(func() {
		c.git.DiscardChanges(rows)
	})
	stash, why := app.CanStash(rows)
	label := i18n.Tn("贮藏选中的 %d 个文件…", stash)
	if stash == 0 { // 选的全是冲突、子模块
		label = i18n.T("贮藏选中的文件…")
	}
	whyItem(m, label, why).Do(func() { c.git.StashChanges(rows) })
	m.Separator()
	m.Item(i18n.T("在 Finder 中显示")).Disabled(n > 10).Do(func() { // 每个目录一个访达窗口，多了只是一串窗口
		c.git.RevealChanges(rows)
	})
	m.Item(i18n.Tn("复制 %d 个路径", n)).Do(func() {
		c.win.Proc.CopyText(app.ChangePaths(rows, false))
	})
	m.Item(i18n.Tn("复制 %d 个仓库内路径", n)).Do(func() {
		c.win.Proc.CopyText(app.ChangePaths(rows, true))
	})
}

// stageItems 是一项变更的暂存那几项：Git 栏的变更行和文件树的文件行共用（一样的命令、一样的确认）。
// tree 是文件树里的：没跟踪的文件只有暂存，删掉它用"移到废纸篓"。
func (c *ctxMenus) stageItems(m menu, r *app.Repo, ch git.Change, tree bool) {
	if ch.Kind == git.Conflict {
		c.takeItems(m, r, ch)
		m.Item(i18n.T("标记为已解决")).Do(func() {
			c.ops.MarkResolvedPath(r, ch.Path)
		})
		return
	}
	for _, it := range fileActs(ch.Kind, tree) {
		it.item(m).Do(func() {
			switch it.act {
			case text.StageChange:
				c.ops.Stage(r, ch.Path)
			case text.UnstageChange:
				c.ops.Unstage(r, ch.Path)
			case text.DiscardChange:
				c.ops.Discard(r, ch)
			}
		})
	}
}

// fileAct 是对一个文件的改动整个做的一项：暂存、取消暂存、丢弃。
type fileAct struct {
	act   text.Command
	id    string // 在它的 Diff 里管它的命令
	label string
}

// fileActs 是没提交的一项改动（kind，不算冲突）能整个做什么；tree 见 stageItems。
func fileActs(kind git.Kind, tree bool) []fileAct {
	stage := fileAct{text.StageChange, "diff.stageLines", i18n.T("暂存")}
	discard := fileAct{text.DiscardChange, "diff.discardLines", i18n.T("丢弃改动…")}
	switch kind {
	case git.Staged:
		return []fileAct{{text.UnstageChange, "diff.unstageLines", i18n.T("取消暂存")}}
	case git.Unstaged:
		return []fileAct{stage, discard}
	case git.Untracked:
		stage.label, discard.label = i18n.T("暂存（git add）"), i18n.T("删除文件…")
		if tree {
			return []fileAct{stage}
		}
		return []fileAct{stage, discard}
	}
	return nil
}

func (f fileAct) item(m menu) menuItem {
	it := m.Item(f.label)
	if f.act == text.DiscardChange {
		it.Danger()
	}
	return it
}

// changeMenu 是 Git 栏变更行、右栏提交文件行的右键菜单。没提交的子模块有自己的（subChangeMenu）。
func (c *ctxMenus) changeMenu(m menu, r *app.Repo, ch git.Change) {
	if ch.Sub != "" && (ch.Kind == git.Unstaged || ch.Kind == git.Staged) {
		c.subChangeMenu(m, r, ch)
		return
	}
	full := filepath.Join(r.Root, filepath.FromSlash(ch.Path))
	if ch.Work != "" { // 审查工作树时有没提交改动的：说的是它磁盘上的那个文件
		full = workPath(ch)
		m.Item(i18n.T("在编辑器中打开")).Disabled(ch.Code == 'D').Do(func() {
			c.ed.OpenPath(full)
		})
	} else if ch.Kind == git.InCommit {
		m.Item(i18n.T("查看此版本")).Disabled(ch.Code == 'D' || ch.Sub != "").Do(func() {
			c.ed.OpenVersion(r, ch)
		})
		m.Item(i18n.T("打开当前文件")).Disabled(ch.Sub != "").Do(func() {
			c.ed.OpenFile(r, ch.Path, true)
		})
	} else if ch.Kind == git.Conflict {
		m.Item(i18n.T("在编辑器中解决冲突")).Do(func() {
			c.ops.OpenConflict(r, ch, true)
		})
		m.Item(i18n.T("查看 diff（HEAD ↔ 工作区）")).Do(func() {
			c.ed.OpenDiff(r, ch, true)
		})
		m.Item(i18n.T("两边的 diff")).Do(func() {
			c.ops.OpenStagesDiff(r, ch.Path)
		})
	} else {
		m.Item(i18n.T("打开")).Disabled(ch.Code == 'D' || ch.Dir).Do(func() { // 未跟踪的目录开不成文件
			c.ed.OpenFile(r, ch.Path, true)
		})
	}
	m.Item(i18n.T("查看文件历史")).Disabled(ch.Kind == git.Untracked).Do(func() {
		c.hist.ShowFileHistory(r, ch.Path, false)
	})
	m.Separator()
	c.stageItems(m, r, ch, false)
	if ch.Kind != git.InCommit && ch.Kind != git.Conflict {
		row := []app.ChangeRow{{Kind: app.RowChange, Repo: r, Change: ch}}
		label := i18n.T("贮藏这个文件…")
		if ch.Dir {
			label = i18n.T("贮藏这个目录…")
		}
		_, why := app.CanStash(row)
		whyItem(m, label, why).Do(func() { c.git.StashChanges(row) })
	}
	if ch.Kind != git.InCommit {
		m.Separator()
	}
	c.diskItems(m, full)
	m.Item(i18n.T("复制仓库内路径")).Do(func() {
		c.win.Proc.CopyText(ch.Path)
	})
	m.Separator()
	m.Item(i18n.T("用默认应用打开")).Disabled(ch.Code == 'D').Do(func() {
		openWithDefault(c.win.Hooks(), c.app.Fail, full)
	})
	if w := c.git.WebOf(r); w.OK() {
		u, ok := w.File(r.WebRef(), ch.Path, false), ch.Kind != git.Untracked && ch.Code != 'A'
		if ch.Kind == git.InCommit { // 这次提交里的那个版本（删掉的看父提交里的）
			ref := ch.Commit
			if ch.Code == 'D' {
				ref = ch.Parent
			}
			u, ok = w.File(ref, ch.Path, false), ref != "" && ch.Work == "" && c.hist.Pushed(r, ch.Commit) && !app.PanelOf(r).InStash(ch)
		}
		m.Item(i18n.Tf("在 %s 打开", w.Site())).Disabled(!ok).Do(func() {
			c.git.OpenWeb(u)
		})
	}
}

// commitMenu 是右栏提交行的右键菜单。
func (c *ctxMenus) commitMenu(m menu, r *app.Repo, cm git.Commit) {
	// 菜单里的操作都落在这个提交的仓库上，并把当前仓库切到它（"所有仓库"视图里它不一定是当前的）
	pick := func(it menuItem, fn func()) {
		it.Do(func() {
			c.app.UseRepo(r)
			fn()
		})
	}
	pick(m.Item(i18n.T("复制提交哈希")), func() {
		c.win.Proc.CopyText(cm.Hash)
	})
	pick(m.Item(i18n.Tf("复制短哈希 %s", cm.Short)), func() {
		c.win.Proc.CopyText(cm.Short)
	})
	if w := c.git.WebOf(r); w.OK() {
		pick(m.Item(i18n.Tf("在 %s 打开", w.Site())).Disabled(!c.hist.Pushed(r, cm.Hash)), func() {
			c.git.OpenWeb(w.Commit(cm.Hash))
		})
	}
	pick(m.Item(i18n.T("复制提交信息")), func() {
		msg := cm.Subject
		if cm.Body != "" {
			msg += "\n\n" + cm.Body
		}
		c.win.Proc.CopyText(msg)
	})
	m.Separator()
	pick(m.Item(i18n.T("从这里新建分支…")), func() {
		c.ops.OpenNewBranch(r, cm.Short)
	})
	pick(m.Item(i18n.T("在这里打标签…")), func() {
		c.ops.OpenNewTag(r, cm.Short)
	})
	pick(m.Item(i18n.T("检出这个提交（分离 HEAD）…")), func() {
		c.ops.Checkout(r, cm) // 它先问
	})
	pick(whyItem(m, i18n.T("拣选这个提交"), app.PickWhy(r, cm)), func() {
		c.ops.CherryPick(r, cm)
	})
	pick(whyItem(m, i18n.T("还原这个提交…"), app.RevertWhy(r, cm)), func() {
		c.ops.Revert(r, cm) // 它先问
	})
	why := app.ResetWhy(r, cm)
	m.Submenu(withWhy(i18n.T("重置到这个提交"), why), func(m menu) {
		for _, mode := range []app.ResetMode{app.ResetSoft, app.ResetMixed, app.ResetHard} {
			it := m.Item(mode.Label())
			if mode == app.ResetHard {
				it.Danger()
			}
			pick(it, func() {
				c.ops.ResetTo(r, cm, mode) // 三档都先问
			})
		}
	}).Disabled(why != "")
	if c.hist.RebaseView(r) { // 只在当前分支的历史里（不筛、不是所有分支 / 所有仓库）
		m.Separator()
		pick(whyItem(m, i18n.T("从这里开始交互式变基…"), c.ops.RebaseWhy(r, cm)), func() {
			c.ops.OpenRebase(r, cm)
		})
	}
	m.Separator()
	from := app.HistOf(r).CompareFrom
	pick(m.Item(i18n.T("标记为比较起点")).Checked(from != nil && from.Hash == cm.Hash), func() {
		c.hist.MarkCompareFrom(r, cm)
	})
	if from != nil && from.Hash != cm.Hash {
		pick(m.Item(i18n.Tf("与 %s 比较", from.Short)), func() {
			c.hist.CompareCommits(r, *from, cm)
		})
	}
}

// stashesMenu 是 Git 栏贮藏组头的右键菜单：再贮藏一份、把最新的弹出来、以后不显示这一组。
func (c *ctxMenus) stashesMenu(m menu, r *app.Repo) {
	shortcut(whyItem(m, i18n.T("贮藏改动…"), app.StashWhy(r)), "git.stash").Do(func() { c.git.Stash(r) })
	pop := i18n.T("弹出贮藏")
	if len(r.Extra.Stashes) > 1 { // 先挑一条
		pop = i18n.T("弹出贮藏…")
	}
	shortcut(whyItem(m, pop, app.StashPopWhy(r)), "git.stashPop").Do(func() { c.git.StashPop(r) })
	m.Separator()
	m.Item(i18n.T("隐藏这一组")).Do(func() { c.app.Exec("view.stashes") })
}

// stashMenu 是 Git 栏里一条贮藏的右键菜单。
func (c *ctxMenus) stashMenu(m menu, r *app.Repo, s git.Stash) {
	look := i18n.T("查看改动")
	if app.PanelOf(r).StashOpen[s.Hash] {
		look = i18n.T("收起")
	}
	m.Item(look).Do(func() {
		c.git.ToggleStash(r, s)
	})
	m.Separator()
	m.Item(i18n.T("应用贮藏")).Do(func() {
		c.git.StashApply(r, s)
	})
	m.Item(i18n.T("弹出贮藏")).Do(func() {
		c.git.StashPopRef(r, s)
	})
	m.Separator()
	m.Item(i18n.T("丢弃贮藏…")).Danger().Do(func() {
		c.git.StashDrop(r, s)
	})
	m.Separator()
	m.Item(i18n.Tf("复制名字 %s", s.Ref)).Do(func() {
		c.win.Proc.CopyText(s.Ref)
	})
}

// tabMenu 是标签的右键菜单。
func (c *ctxMenus) tabMenu(m menu, d *docs.Doc) {
	g := c.ed.GroupOf(d)
	if g == nil {
		return // 菜单开着时标签关了（⌘W）：什么也不加，空菜单不开
	}
	ds, _ := c.ed.GroupDocs(g)
	m.Item(i18n.T("关闭")).Do(func() {
		c.ed.CloseDoc(d)
	})
	// 关其他 / 已保存的 / 全部都只在这个标签那一组里：先把键盘换过去
	m.Item(i18n.T("关闭其他")).Disabled(len(ds) < 2).Do(func() {
		c.ed.FocusGroup(g)
		c.ed.CloseOthers(d)
	})
	saved := m.Item(i18n.T("关闭已保存的"))
	if g == c.ed.FocusedGroup() { // ⌥⌘W 关的是键盘所在那组：标签在别的组时不标（同 splitItems）
		shortcut(saved, "file.closeSaved")
	}
	saved.Do(func() {
		c.ed.FocusGroup(g)
		c.ed.CloseSaved()
	})
	m.Item(i18n.T("关闭全部")).Do(func() {
		c.ed.FocusGroup(g)
		c.ed.CloseOthers(nil)
	})
	if r, tt := c.term.TermTabOf(d); tt != nil { // 编辑器区的终端：同底栏终端标签的那几项，加挪回底栏
		m.Separator()
		m.Item(i18n.T("重命名…")).Do(func() {
			c.term.StartRenameTerm(r, tt)
		})
		m.Item(i18n.T("挪回底栏")).Do(func() {
			c.term.MoveTermToBottom(d)
		})
		p := tt.Current()
		m.Item(i18n.T("把终端内容开成标签")).Disabled(p.Term == nil).Do(func() {
			c.term.OpenPaneText(r, tt, p)
		})
		m.Item(i18n.T("复制全部输出")).Disabled(p.Term == nil).Do(func() {
			c.term.CopyPaneOutput(p)
		})
	}
	if app.IsSidePreview(d) { // 并排的 Markdown 预览：锁定了就不跟着换到别的 Markdown 标签
		m.Separator()
		shortcut(m.Item(i18n.T("锁定预览")).Checked(app.PreviewLocked(d)), "view.markdownLockPreview").Do(func() {
			c.ed.LockPreview(d)
		})
	}
	m.Separator()
	c.splitItems(m, d)
	m.Item(i18n.T("固定标签")).Disabled(d.Pinned).Do(func() {
		c.ed.PinTab(d)
	})
	if d.IsFile() && c.ed.RepoOf(d) != nil {
		m.Item(i18n.T("在文件树里显示")).Do(func() {
			c.app.AfterFrame(func() { c.app.RevealDoc(d) })
		})
	}
	if (d.IsFile() || d.FromGit()) && d.Snapshot == 0 { // Zed 的 View File History 也在标签的右键里
		m.Item(i18n.T("查看文件历史")).Disabled(!c.hist.CanShowDocHistory(d)).Do(func() {
			c.hist.ShowDocHistory(d)
		})
	}
	if d.IsFile() && d.Snapshot == 0 {
		c.localHistItem(m, d.Abs)
	}
	c.pathItems(m, d)
}

// openEditorsMenu 是"打开的编辑器"那一行的右键菜单：管所有组的标签（标签自己的右键只管它那一组）。
func (c *ctxMenus) openEditorsMenu(m menu) {
	n := len(c.ed.AllDocs())
	none := ""
	if n == 0 {
		none = i18n.T("没有打开的文件")
	}
	saved, save := none, none
	if n > 0 && c.ed.UnsavedEditors() == n {
		saved = i18n.T("都有没保存的改动")
	}
	if n > 0 && c.ed.DirtyDocs() == 0 {
		save = i18n.T("都保存了")
	}
	shortcut(whyItem(m, i18n.T("全部保存"), save), "file.saveAll").Do(func() { c.app.Exec("file.saveAll") })
	m.Separator()
	whyItem(m, i18n.T("关闭已保存的"), saved).Do(c.ed.CloseSavedEditors)
	whyItem(m, i18n.T("关闭全部"), none).Do(c.ed.CloseAllEditors)
	m.Separator()
	m.Item(i18n.T("隐藏这一段")).Do(func() { c.app.Exec("view.openEditors") })
}

// localHistItem 是标签、编辑器、文件树文件行右键里的"查看本地历史"：仓库外、未跟踪的也能用。
func (c *ctxMenus) localHistItem(m menu, abs string) {
	if abs != "" {
		m.Item(i18n.T("查看本地历史")).Disabled(c.hist.LocalHist() == nil).Do(func() {
			c.hist.ShowLocalHistory(abs)
		})
	}
}

// lspWriteItems 是编辑器右键菜单里语言服务器的写操作，跟在查找引用后面：重命名符号（F2）、代码操作（⌘.）。
// 这种文件开着语言服务器时才列（都关着时菜单和以前一样）；还没就绪、服务器不支持、文件只读时灰着写原因。
func lspWriteItems(actLSP langclient.Mod, actEd app.EdMod, m menu, d *docs.Doc) {
	if !actLSP.HasLSP(d) {
		return
	}
	cur := actEd.CurrentDoc() == d
	rename := whyItem(m, i18n.T("重命名符号…"), actLSP.RenameSymbolWhy(d))
	if cur {
		shortcut(rename, "editor.rename")
	}
	rename.Do(func() {
		actLSP.RenameSymbol(d)
	})
	action := whyItem(m, i18n.T("代码操作…"), actLSP.CodeActionWhy(d))
	if cur {
		shortcut(action, "editor.codeAction")
	}
	action.Do(func() {
		actLSP.CodeAction(d)
	})
}

// formatItem 是“格式化文档”（能改的文件才有；这种语言没有命令时照样能点，提示里说为什么）。
func formatItem(currentDoc func() *docs.Doc, format func(d *docs.Doc), m menu, d *docs.Doc) {
	if !d.IsFile() || !d.Editable() {
		return
	}
	it := m.Item(i18n.T("格式化文档")).Disabled(!langclient.CanFormat(d) || langclient.FormatOf(d).Running)
	if currentDoc() == d {
		shortcut(it, "editor.format")
	}
	it.Do(func() {
		format(d)
	})
}

// splitItems 是标签和编辑器右键菜单里的"拆分"子菜单：把 d 搬进它那组某一边新分出的一组，键盘跟过去。
// 放不下的方向灰；那组只有它一个（哪边都分不了）整项灰。⌘\ / ⌥⌘\（改过的键照改后的）只在 d 是键盘所在组的当前标签时标出来，
// 不然按了分的是别的标签。文件标签后面跟一项“在另一组里再开一份”（镜像，⇧⌘\）。
func (c *ctxMenus) splitItems(m menu, d *docs.Doc) {
	cur := c.ed.CurrentDoc() == d
	m.Submenu(i18n.T("拆分"), func(m menu) {
		item := func(label string, s app.Side, id string) {
			it := m.Item(label).Disabled(!c.ed.CanSplit(d, s))
			if cur && id != "" {
				shortcut(it, id)
			}
			it.Do(func() {
				c.ed.SplitDoc(d, s)
			})
		}
		item(i18n.T("向右拆分"), app.SideRight, "view.splitRight")
		item(i18n.T("向下拆分"), app.SideBottom, "view.splitDown")
		item(i18n.T("向左拆分"), app.SideLeft, "")
		item(i18n.T("向上拆分"), app.SideTop, "")
	}).Disabled(!c.ed.CanSplit(d, app.SideRight) && !c.ed.CanSplit(d, app.SideBottom))
	if d.IsFile() { // 镜像：同一个文件在另一组里再开一份
		it := m.Item(i18n.T("在另一组里再开一份")).Disabled(!c.ed.CanMirror(d))
		if cur {
			shortcut(it, "view.openInOtherGroup")
		}
		it.Do(func() {
			c.ed.OpenMirror(d)
		})
	}
}

func (c *ctxMenus) pathItems(m menu, d *docs.Doc) {
	if d.Abs == "" {
		return
	}
	m.Separator()
	m.Item(i18n.T("在 Finder 中显示")).Do(func() {
		c.win.Hooks().InFinder(d.Abs)
	})
	if u, ok := c.git.WebLines(d); u != "" {
		m.Item(i18n.Tf("在 %s 打开这几行", c.git.WebOf(c.ed.RepoOf(d)).Site())).Disabled(!ok).Do(func() {
			c.git.OpenWeb(u)
		})
	}
	m.Item(i18n.T("复制路径")).Do(func() {
		c.win.Proc.CopyText(d.Abs)
	})
}

// openWithDefault 用默认应用打开 path：经 a.ShowPath（测试里换掉），打不开的弹应用自己的提示。
func openWithDefault(host *app.Host, fail func(title string, err error), path string) {
	if err := host.ShowPath(path); err != nil {
		fail(i18n.T("打开文件失败"), err)
	}
}

// lastCommitItems 是对上一次提交的两项（有提交才有）：修改、撤销。提交框 ▾ 和仓库右键都有。
func (c *ctxMenus) lastCommitItems(m menu, r *app.Repo) {
	why := ""
	if app.Committing(r) {
		why = i18n.T("提交在队列里")
	}
	whyItem(m, i18n.T("修改上一次提交…"), why).Checked(app.PanelOf(r).Amend).Do(func() {
		c.git.SetAmend(r, !app.PanelOf(r).Amend)
		c.git.ShowCommit(r)
	})
	whyItem(m, i18n.T("撤销上次提交"), app.UndoWhy(r)).Do(func() {
		c.ops.UndoCommit(r)
	})
}

// workPath 是审查工作树时 ch 这个有没提交改动的文件在磁盘上的路径。
func workPath(ch git.Change) string { return filepath.Join(ch.Work, filepath.FromSlash(ch.Path)) }
