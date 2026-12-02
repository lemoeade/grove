package ui

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	lhist "github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/i18n"
)

// wsMenuAppActs 是 wsMenu（连同它传下去的函数）用到的 App 方法。
type wsMenuAppActs interface {
	Exec(id string)
}

// wsMenu 是标题栏工作区按钮的菜单。
// 换工作区的在上面：打开文件夹 / 工作区文件、最近的工作区（直接列出来，点了换过去）、清除最近工作区。
func wsMenu(win *app.Window, wsp *app.Workspace, actApp wsMenuAppActs, actOps app.OpsMod, actRepos app.ReposMod, actSpace app.SpaceMod, m menu) {
	if shortcut(m.Item(i18n.T("打开文件夹…")), "file.openFolder").Chosen() {
		actSpace.ChooseFolder()
	}
	if m.Item(i18n.T("打开工作区文件…")).Chosen() {
		actSpace.ChooseWsFile()
	}
	if shortcut(m.Item(i18n.T("在新窗口中打开…")), "file.openFolderNewWindow").Chosen() {
		actSpace.ChooseFolderNewWindow()
	}
	m.Separator()
	m.Item(i18n.T("最近的工作区")).Disabled(true)
	for _, p := range actSpace.RecentWorkspaces() {
		if m.Item("    " + app.WsLabel(p)).Chosen() {
			actSpace.OpenWorkspace(p)
		}
	}
	if m.Item(i18n.T("清除最近工作区")).Disabled(len(win.Shared.RecentWs) == 0).Chosen() {
		actSpace.ClearRecentWs()
	}
	m.Separator()
	none := wsp.WsPath == "" // 空工作区
	if shortcut(m.Item(i18n.T("添加仓库…")), "repo.add").Disabled(none).Chosen() {
		actRepos.ChooseRepoDir()
	}
	if m.Item(i18n.T("克隆仓库…")).Chosen() { // 空工作区也能：克隆完当工作区打开
		actOps.OpenClone()
	}
	if m.Item(i18n.T("显示移除的工作区仓库")).Disabled(none || len(wsp.Hidden) == 0).Chosen() {
		actRepos.ShowAllRepos()
	}
	if m.Item(i18n.T("刷新所有仓库")).Disabled(len(wsp.Repos) == 0).Chosen() {
		actApp.Exec("git.refresh")
	}
	m.Separator()
	if m.Item(i18n.T("在 Finder 中显示工作区文件")).Disabled(none).Chosen() {
		win.Host.InFinder(wsp.WsPath)
	}
	if m.Item(i18n.T("复制工作区文件路径")).Disabled(none).Chosen() {
		win.Proc.CopyText(wsp.WsPath)
	}
}

// gitMenuAppActs 是 gitMenu（连同它传下去的函数）用到的 App 方法。
type gitMenuAppActs interface {
	OpenNewBranch(r *app.Repo, from string)
}

// gitMenu 是标题栏"更多 git 操作"菜单，和菜单栏的 Git 菜单一样。
func gitMenu(wsp *app.Workspace, actApp gitMenuAppActs, actGit app.GitMod, actOps app.OpsMod, actPalette app.PaletteMod, m menu, r *app.Repo) {
	if r.Running() != nil || len(r.Ops.Queue) > 0 {
		queueMenu(wsp.NetView(), actOps, m, r)
		m.Separator()
	}
	if whyItem(m, i18n.T("抓取（fetch --prune）"), app.FetchWhy(r)).Chosen() {
		actOps.Fetch(r)
	}
	if whyItem(m, i18n.T("拉取"), app.PullWhy(r)).Chosen() {
		actOps.Pull(r)
	}
	push := i18n.T("推送")
	if app.Upstream(r) == "" {
		push = i18n.T("推送并设置上游")
	}
	if whyItem(m, push, app.PushWhy(r)).Chosen() {
		actOps.Push(r)
	}
	if whyItem(m, i18n.T("强制推送（--force-with-lease）…"), app.PushForceWhy(r)).Danger().Chosen() {
		actOps.PushForce(r)
	}
	if whyItem(m, i18n.T("同步（拉取再推送）"), app.SyncWhy(r)).Chosen() {
		actOps.Sync(r)
	}
	m.Separator()
	if whyItem(m, i18n.T("暂存全部"), app.StageAllWhy(r)).Chosen() {
		actOps.StageAll(r)
	}
	if whyItem(m, i18n.T("取消全部暂存"), app.UnstageAllWhy(r)).Chosen() {
		actOps.UnstageAll(r)
	}
	if whyItem(m, i18n.T("丢弃所有未暂存改动…"), app.DiscardAllWhy(r)).Danger().Chosen() {
		actOps.DiscardAll(r)
	}
	m.Separator()
	if whyItem(m, i18n.T("贮藏改动（stash）"), app.StashWhy(r)).Chosen() {
		actGit.Stash(r)
	}
	if whyItem(m, i18n.T("弹出贮藏（stash pop）"), app.StashPopWhy(r)).Chosen() {
		actGit.StashPop(r)
	}
	if w := actGit.WebOf(r); w.OK() {
		m.Separator()
		if m.Item(i18n.Tf("在 %s 打开仓库", w.Site())).Chosen() {
			actGit.OpenWeb(w.Base)
		}
	}
	m.Separator()
	if m.Item(i18n.T("新建分支…")).Chosen() {
		actApp.OpenNewBranch(r, "")
	}
	if m.Item(i18n.T("运行 git 命令…")).Chosen() {
		actPalette.OpenPalette(">git ")
	}
}

// branchMenuAppActs 是 branchMenu（连同它传下去的函数）用到的 App 方法。
type branchMenuAppActs interface {
	OpenNewBranch(r *app.Repo, from string)
}

// branchMenu 是分支按钮的菜单：本地分支（最多 30 个）、远程分支子菜单（最多 60 个）、标签子菜单（最多 60 个）、
// 合并 / 变基到、新建分支、改名 / 发布当前分支、删除分支 / 远程分支。
func branchMenu(actApp branchMenuAppActs, actHist app.HistMod, actOps app.OpsMod, m menu, r *app.Repo) {
	local, remote := 0, 0
	for _, b := range r.Branches {
		if b.Remote {
			remote++
			continue
		}
		local++
		if local > 30 {
			continue
		}
		label := b.Name
		if b.Upstream != "" {
			label += "  → " + b.Upstream
		}
		why := app.SwitchWhy(r, b)
		if b.CheckedOutElsewhere(r.Root) { // 在别的工作树里检出着，git switch 会拒绝
			label = b.Name + " · " + why
		}
		if m.Item(label).Checked(b.Current).Disabled(why != "").Chosen() {
			actOps.SwitchBranch(r, b)
		}
	}
	if local > 30 {
		m.Item(app.KeyHint("git.command", "…还有 %s 个本地分支（%s 运行 git branch 看全部）", "…还有 %s 个本地分支（运行 git branch 看全部）",
			strconv.Itoa(local-30))).Disabled(true)
	}
	if local == 0 {
		m.Item(i18n.T("没有本地分支")).Disabled(true)
	}
	if remote > 0 {
		m.Separator()
		m.Submenu(i18n.T("远程分支"), func(m menu) {
			n := 0
			for _, b := range r.Branches {
				if !b.Remote {
					continue
				}
				n++
				if n > 60 {
					m.Item(i18n.Tf("…还有 %s 个", strconv.Itoa(remote-60))).Disabled(true)
					break
				}
				if m.Item(b.Name).Chosen() {
					actOps.SwitchBranch(r, b)
				}
			}
		})
	}
	if remote == 0 {
		m.Separator()
	}
	m.Submenu(i18n.T("标签"), func(m menu) { tagItems(actOps, actHist, m, r) })
	m.Separator()
	why := app.RefWhy(r)
	m.Submenu(withWhy(i18n.T("合并到当前分支"), why), func(m menu) {
		refItems(m, r, app.MergeWhy, func(b git.Branch) { actOps.Merge(r, b) })
	}).Disabled(why != "")
	m.Submenu(withWhy(i18n.T("把当前分支变基到"), why), func(m menu) {
		refItems(m, r, app.RebaseOntoWhy, func(b git.Branch) { actOps.RebaseOnto(r, b) })
	}).Disabled(why != "")
	m.Separator()
	if m.Item(i18n.T("新建分支…")).Chosen() {
		actApp.OpenNewBranch(r, "")
	}
	cur, onBranch := app.CurrentBranch(r)
	if whyItem(m, i18n.T("重命名当前分支…"), app.RenameBranchWhy(r)).Chosen() {
		actOps.OpenRenameBranch(r)
	}
	if onBranch && cur.Upstream == "" && app.HasRemote(r, "origin") && m.Item(i18n.T("发布到 origin（推送并设置上游）")).Chosen() {
		actOps.Push(r)
	}
	m.Submenu(i18n.T("删除分支"), func(m menu) { deleteBranchItems(actOps.DeleteBranch, m, r) }).Danger()
	if remote > 0 {
		m.Submenu(i18n.T("删除远程分支"), func(m menu) {
			n := 0
			for _, b := range r.Branches {
				if !b.Remote {
					continue
				}
				if n++; n > 60 {
					m.Item(i18n.Tf("…还有 %s 个", strconv.Itoa(remote-60))).Disabled(true)
					break
				}
				if m.Item(b.Name).Chosen() {
					actOps.DeleteRemoteBranch(r, b) // 它先问
				}
			}
		})
	}
}

// deleteBranchItems 是分支菜单"删除分支"子菜单的内容：当前分支以外的本地分支（最多 30 个），
// 在别的工作树里检出着的灰着带原因；选了先问（app.DeleteBranch 数过提交再问）。
func deleteBranchItems(deleteBranch func(r *app.Repo, b git.Branch), m menu, r *app.Repo) {
	n := 0
	for _, b := range r.Branches {
		if b.Remote || b.Current {
			continue
		}
		if n++; n > 30 {
			continue
		}
		if whyItem(m, b.Name, app.DeleteBranchWhy(r, b)).Chosen() {
			deleteBranch(r, b)
		}
	}
	if n > 30 {
		m.Item(i18n.Tf("…还有 %s 个", strconv.Itoa(n-30))).Disabled(true)
	}
	if n == 0 {
		m.Item(i18n.T("没有别的本地分支")).Disabled(true)
	}
}

// withWhy 把灰着的原因括在菜单标签后面（原生菜单项没有悬停说明）；why 为空原样。
func withWhy(label, why string) string {
	if why == "" {
		return label
	}
	return strings.TrimSuffix(label, "…") + i18n.Paren(why)
}

// refItems 是"合并到当前分支 / 把当前分支变基到"子菜单的内容：别的本地分支（最多 30 个）、分隔、远程分支
// （最多 60 个），当前分支不列；why（MergeWhy / RebaseOntoWhy）不空的灰着带原因，选了一个就 pick 它。
func refItems(m menu, r *app.Repo, why func(*app.Repo, git.Branch) string, pick func(b git.Branch)) {
	local, remote := 0, 0
	for _, b := range r.Branches {
		if b.Current {
			continue
		}
		if b.Remote {
			remote++
			continue
		}
		local++
		if local <= 30 && whyItem(m, b.Name, why(r, b)).Chosen() {
			pick(b)
		}
	}
	if local > 30 {
		m.Item(i18n.Tf("…还有 %s 个", strconv.Itoa(local-30))).Disabled(true)
	}
	if local == 0 {
		m.Item(i18n.T("没有别的本地分支")).Disabled(true)
	}
	if remote == 0 {
		return
	}
	m.Separator()
	n := 0
	for _, b := range r.Branches {
		if !b.Remote {
			continue
		}
		if n++; n > 60 {
			m.Item(i18n.Tf("…还有 %s 个", strconv.Itoa(remote-60))).Disabled(true)
			break
		}
		if whyItem(m, b.Name, why(r, b)).Chosen() {
			pick(b)
		}
	}
}

// tagItemsOpsActs 是 tagItems 要Git 操作模块做的事（app.OpsMod 满足它）。
type tagItemsOpsActs interface {
	OpenDeleteTag(r *app.Repo, t git.Tag)
	OpenNewTag(r *app.Repo, from string)
	PushTag(r *app.Repo, name string)
}

// tagItemsHistActs 是 tagItems 要历史模块做的事（app.HistMod 满足它）。
type tagItemsHistActs interface {
	ShowTagHistory(r *app.Repo, t git.Tag)
}

// tagItems 是分支菜单"标签"子菜单的内容：新的在前（最多 60 个），"v0.9.0 · 3 天前"，选一个右栏看它往前的历史；
// 底下新建标签、推送标签、删除标签。
func tagItems(actOps tagItemsOpsActs, actHist tagItemsHistActs, m menu, r *app.Repo) {
	for i, t := range r.Tags {
		if i == 60 {
			more := strconv.Itoa(len(r.Tags) - 60)
			if len(r.Tags) == git.MaxTags { // 只读了最新的 MaxTags 个
				more += "+"
			}
			m.Item(i18n.Tf("…还有 %s 个", more)).Disabled(true)
			break
		}
		label := t.Name
		if ago := git.Ago(t.Date); ago != "" {
			label += " · " + ago
		}
		if m.Item(label).Checked(app.HistOf(r).ViewingTag(t.Name)).Chosen() {
			actHist.ShowTagHistory(r, t)
		}
	}
	if len(r.Tags) == 0 {
		m.Item(i18n.T("没有标签")).Disabled(true)
	}
	m.Separator()
	if m.Item(i18n.T("新建标签…")).Disabled(r.Extra.Head == "").Chosen() {
		actOps.OpenNewTag(r, "")
	}
	rm := app.TagRemote(r)
	pushWhy := app.PushTagWhy(r)
	push := i18n.T("推送标签")
	if rm != "" {
		push = i18n.Tf("推送标签到 %s", rm)
	}
	m.Submenu(withWhy(push, pushWhy), func(m menu) {
		tagList(m, r, func(t git.Tag) { actOps.PushTag(r, t.Name) })
		m.Separator()
		if m.Item(i18n.T("全部（--tags）")).Chosen() {
			actOps.PushTag(r, "")
		}
	}).Disabled(pushWhy != "")
	m.Submenu(i18n.T("删除标签"), func(m menu) {
		tagList(m, r, func(t git.Tag) { actOps.OpenDeleteTag(r, t) })
	}).Disabled(len(r.Tags) == 0).Danger()
}

// tagList 是"推送标签 / 删除标签"子菜单里的标签名（新的在前，最多 60 个），选了一个就 pick 它。
func tagList(m menu, r *app.Repo, pick func(t git.Tag)) {
	for i, t := range r.Tags {
		if i == 60 {
			m.Item(i18n.Tf("…还有 %s 个", strconv.Itoa(len(r.Tags)-60))).Disabled(true)
			break
		}
		if m.Item(t.Name).Chosen() {
			pick(t)
		}
	}
}

// remoteItemsOpsActs 是 remoteItems 要Git 操作模块做的事（app.OpsMod 满足它）。
type remoteItemsOpsActs interface {
	DeleteRemote(r *app.Repo, name string)
	FetchRemote(r *app.Repo, name string)
	OpenAddRemote(r *app.Repo)
	OpenRenameRemote(r *app.Repo, name string)
}

// remoteItemsAppActs 是 remoteItems 要应用做的事（*app.App 满足它）。
type remoteItemsAppActs interface {
	ShowToast(msg string)
}

// remoteItems 是仓库菜单"远程"子菜单的内容：每个远程一段，"origin  地址"（复制地址）、"抓取 origin"，
// 推送地址不一样时再一行灰的"推送：地址"，再是改名 / 删除；最底下"添加远程…"。
func remoteItems(proc *app.Process, actOps remoteItemsOpsActs, actApp remoteItemsAppActs, m menu, r *app.Repo) {
	for i, rm := range r.Extra.Remotes {
		if i > 0 {
			m.Separator()
		}
		if m.Item(rm.Name + "  " + app.RedactURL(rm.URL)).Chosen() { // 显示的遮掉令牌，复制的是原样的
			proc.CopyText(rm.URL)
			actApp.ShowToast(i18n.Tf("已复制 %s 的地址", rm.Name))
		}
		if m.Item(i18n.Tf("抓取 %s", rm.Name)).Chosen() {
			actOps.FetchRemote(r, rm.Name)
		}
		if rm.Push != "" {
			m.Item(i18n.Tf("推送：%s", app.RedactURL(rm.Push))).Disabled(true)
		}
		if m.Item(i18n.Tf("把 %s 改名…", rm.Name)).Chosen() {
			actOps.OpenRenameRemote(r, rm.Name)
		}
		if m.Item(i18n.Tf("删除 %s…", rm.Name)).Danger().Chosen() {
			actOps.DeleteRemote(r, rm.Name) // 它先问
		}
	}
	if len(r.Extra.Remotes) == 0 {
		m.Item(i18n.T("没有远程")).Disabled(true)
	}
	m.Separator()
	if m.Item(i18n.T("添加远程…")).Chosen() {
		actOps.OpenAddRemote(r)
	}
}

// repoMenuAppActs 是 repoMenu（连同它传下去的函数）用到的 App 方法。
type repoMenuAppActs interface {
	AfterFrame(fn func())
	OpenNewBranch(r *app.Repo, from string)
	ShowToast(msg string)
}

// repoMenu 是仓库行的右键菜单（文件树、Git 栏、历史）。tree 是文件树里的：多了展开 / 收起那组和粘贴。
func repoMenu(win *app.Window, wsp *app.Workspace, actApp repoMenuAppActs, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWt app.WtMod, m menu, r *app.Repo, tree bool) {
	// 顶层只放常用的（14 项以内），不常用的收进"更多"。
	if m.Item(i18n.T("在此打开终端")).Chosen() {
		actTerm.NewTerminal(r, r.Root)
	}
	if m.Item(i18n.T("在此搜索")).Chosen() {
		actSearch.SearchIn(r, "")
	}
	if m.Item(i18n.T("在 Finder 中显示")).Chosen() {
		win.Host.InFinder(r.Root)
	}
	if m.Item(i18n.T("复制路径")).Chosen() {
		win.Proc.CopyText(r.Root)
	}
	if !r.Plain {
		m.Separator()
		m.Submenu(i18n.T("分支"), func(m menu) { branchMenu(actApp, actHist, actOps, m, r) })
	}
	if r.Extra.Head != "" {
		lastCommitItems(actGit.SetAmend, actGit.ShowCommit, actOps.UndoCommit, m, r)
	}
	if op := r.Extra.Ongoing; op != git.NoOp {
		if m.Item(op.ContinueLabel()).Disabled(r.Status.Conflicts > 0).Chosen() {
			actOps.ContinueOngoing(r)
		}
		if op.SkipArgs() != nil && m.Item(op.SkipLabel()+"…").Chosen() {
			actOps.SkipOngoing(r)
		}
		if m.Item(op.AbortLabel() + "…").Danger().Chosen() {
			actOps.AbortOngoing(r)
		}
	}
	m.Separator()
	newItems(actTree.StartNew, m, r, "")
	if !r.Plain {
		if m.Item(i18n.T("新建工作树…")).Disabled(!r.Loaded || r.Err != nil).Chosen() {
			actWt.NewWorktree(r)
		}
	}
	if tree && shortcut(m.Item(i18n.T("粘贴")), "tree.paste").Disabled(len(wsp.Tree.Clip) == 0).Chosen() {
		actTree.PasteInto(r, "")
	}
	m.Separator()
	m.Submenu(i18n.T("更多"), func(m menu) {
		repoMoreItems(win, wsp, actApp, actGit, actOps, actRepos, actTerm, actTree, actWt, m, r, tree)
	})
	m.Separator()
	if m.Item(i18n.T("从列表移除")).Danger().Chosen() {
		actApp.AfterFrame(func() { actRepos.RemoveRepo(r) })
	}
}

// repoMoreItemsAppActs 是 repoMoreItems（连同它传下去的函数）用到的 App 方法。
type repoMoreItemsAppActs interface {
	AfterFrame(fn func())
	ShowToast(msg string)
}

// repoMoreItems 是仓库菜单的"更多"子菜单：刷新、重启终端、展开 / 收起、上移下移、远程、子模块、被忽略的文件、主仓库、网页。
func repoMoreItems(win *app.Window, wsp *app.Workspace, actApp repoMoreItemsAppActs, actGit app.GitMod, actOps app.OpsMod, actRepos app.ReposMod, actTerm app.TermMod, actTree app.TreeMod, actWt app.WtMod, m menu, r *app.Repo, tree bool) {
	refresh := i18n.T("刷新 Git 状态")
	if r.Plain {
		refresh = i18n.T("刷新")
	}
	if m.Item(refresh).Disabled(r.Loading).Chosen() {
		actRepos.RefreshRepo(r, app.WhyManual)
	}
	if m.Item(i18n.T("重新启动终端")).Chosen() {
		actTerm.RestartTerm(r)
	}
	if tree {
		if m.Item(i18n.T("展开有改动的目录")).Disabled(!app.HasChanges(r)).Chosen() {
			actTree.ExpandChanged(r)
		}
		if m.Item(i18n.T("收起其他仓库")).Disabled(len(wsp.Repos) < 2).Chosen() {
			actTree.CollapseOtherRepos(r)
		}
	}
	// 和拖仓库行一样（MoveRepo）：只在同一组里挪，到头了灰着。键盘走法：文件树里光标停在仓库行上按 ⇧F10 / 菜单键，
	// 在那一行下面打开 Grove 画的这份菜单（第一项高亮），↑↓ 挪到"更多"、→ 进去，再挪到上移 / 下移、回车
	m.Separator()
	i := slices.Index(wsp.Repos, r)
	if m.Item(i18n.T("上移")).Disabled(!actRepos.CanMoveRepo(r, i-1)).Chosen() {
		actApp.AfterFrame(func() { actRepos.MoveRepo(r, i-1) })
	}
	if m.Item(i18n.T("下移")).Disabled(!actRepos.CanMoveRepo(r, i+1)).Chosen() {
		actApp.AfterFrame(func() { actRepos.MoveRepo(r, i+1) })
	}
	if !r.Plain {
		m.Separator()
		m.Submenu(i18n.T("远程"), func(m menu) { remoteItems(win.Proc, actOps, actApp, m, r) })
		m.Submenu(i18n.T("子模块"), func(m menu) { submoduleItems(actOps.InitAllSubmodules, actTree.Reveal, m, r) })
		if m.Item(i18n.T("显示被忽略的文件")).Checked(win.Shared.Settings.ShowIgnored).Chosen() {
			actTree.ToggleShowIgnored()
		}
		if r.Wt.Linked && m.Item(i18n.T("打开主仓库")).Disabled(r.Wt.MainRoot == "").Chosen() {
			actWt.OpenMainRepo(r)
		}
	}
	if w := actGit.WebOf(r); w.OK() && m.Item(i18n.Tf("在 %s 打开", w.Site())).Chosen() {
		actGit.OpenWeb(w.Base)
	}
}

// newItems 是右键菜单里的"新建文件… / 新建文件夹…"，建在仓库的 dir 目录下。
func newItems(startNew func(r *app.Repo, dir string, folder bool), m menu, r *app.Repo, dir string) {
	if shortcut(m.Item(i18n.T("新建文件…")), "file.new").Chosen() {
		startNew(r, dir, false)
	}
	if shortcut(m.Item(i18n.T("新建文件夹…")), "file.newFolder").Chosen() {
		startNew(r, dir, true)
	}
}

// fileMenuAppActs 是 fileMenu（连同它传下去的函数）用到的 App 方法。
type fileMenuAppActs interface {
	Fail(title string, err error)
	ShowToast(msg string)
}

// fileMenu 是文件树里文件和目录的右键菜单。顶层只放常用的（14 项以内），不常用的收进"更多"。
// 分组：打开查看（目录是展开 / 收起、终端、搜索、新建）| 暂存（有改动才有）| 访达和路径 |
// 复制粘贴 | 重命名、废纸篓 | 更多。指向目录的链接能展开，别的和文件一样。链接里面的行见 linkedMenu。
func fileMenu(win *app.Window, wsp *app.Workspace, actApp fileMenuAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, m menu, r *app.Repo, row files.Row) {
	if row.Sub != 0 {
		submoduleMenu(win.Proc, win.Hooks(), actOps, actApp, m, r, row.Path)
		return
	}
	if row.Linked {
		linkedMenu(win.Proc, win.Hooks(), actEd, actTree, m, r, row)
		return
	}
	tr := app.TreeRow{Repo: r, Row: row}
	full := filepath.Join(r.Root, filepath.FromSlash(row.Path))
	isLink := tr.DirLink()
	asDir := row.Dir && !isLink
	if row.Dir {
		label := i18n.T("展开")
		if row.Open {
			label = i18n.T("收起")
		}
		if m.Item(label).Chosen() {
			actTree.ToggleDir(r, row.Path)
		}
		if m.Item(i18n.T("在此打开终端")).Chosen() {
			actTerm.NewTerminal(r, full)
		}
		if !isLink {
			if m.Item(i18n.T("在此搜索")).Chosen() {
				actSearch.SearchIn(r, row.Path)
			}
			m.Separator()
			newItems(actTree.StartNew, m, r, row.Path)
		}
	} else {
		if m.Item(i18n.T("打开")).Chosen() {
			actEd.OpenFile(r, row.Path, true)
		}
		if shortcut(m.Item(i18n.T("在侧边打开")), "tree.openSide").Chosen() {
			actEd.OpenFileSide(r, row.Path)
		}
		if whyItem(m, i18n.T("查看 diff"), noDiffWhy(row.Code == 0)).Chosen() {
			actEd.ShowDiffFor(r, row.Path)
		}
		if m.Item(i18n.T("查看文件历史")).Disabled(row.Code == '?' || r.Plain).Chosen() {
			actHist.ShowFileHistory(r, row.Path, false)
		}
	}
	if !r.Plain && !asDir {
		sep := true
		for _, ch := range r.Status.Changes {
			if ch.Path == row.Path && ch.Kind != git.InCommit {
				if sep {
					m.Separator()
					sep = false
				}
				stageItems(actOps, m, r, ch, true)
			}
		}
	}
	m.Separator()
	if m.Item(i18n.T("在 Finder 中显示")).Chosen() {
		win.Host.InFinder(full)
	}
	if m.Item(i18n.T("复制路径")).Chosen() {
		win.Proc.CopyText(full)
	}
	if m.Item(i18n.T("复制仓库内路径")).Chosen() {
		win.Proc.CopyText(row.Path)
	}
	m.Separator()
	clipItems(wsp.TreeState(), actTree, m, tr, []app.TreeRow{tr})
	m.Separator()
	if shortcut(m.Item(i18n.T("重命名…")), "tree.rename").Chosen() {
		actTree.StartRename(r, row.Path, asDir)
	}
	if shortcut(m.Item(i18n.T("移到废纸篓…")).Danger(), "tree.trash").Chosen() {
		actTree.TrashPath(r, row.Path, asDir)
	}
	m.Separator()
	m.Submenu(i18n.T("更多"), func(m menu) { fileMoreItems(win, actApp, actGit, actHist, actTerm, actTree, m, tr, full) })
}

// fileMoreItemsAppActs 是 fileMoreItems（连同它传下去的函数）用到的 App 方法。
type fileMoreItemsAppActs interface {
	Fail(title string, err error)
}

// fileMoreItems 是文件和目录菜单的"更多"子菜单：目录的收起和历史，文件的本地历史、运行、比较 |
// .gitignore | 快速查看、默认应用、网页。
func fileMoreItems(win *app.Window, actApp fileMoreItemsAppActs, actGit app.GitMod, actHist app.HistMod, actTerm app.TermMod, actTree app.TreeMod, m menu, tr app.TreeRow, full string) {
	r, row := tr.Repo, tr.Row
	isLink := tr.DirLink()
	if row.Dir {
		if m.Item(i18n.T("收起所有目录")).Chosen() {
			actTree.CollapseAll()
		}
		if isLink {
			if m.Item(i18n.T("查看文件历史")).Disabled(row.Code == '?' || r.Plain).Chosen() {
				actHist.ShowFileHistory(r, row.Path, false)
			}
		} else if m.Item(i18n.T("查看目录历史")).Disabled(r.Plain).Chosen() {
			actHist.ShowFileHistory(r, row.Path, true)
		}
	} else {
		localHistItem(actHist.LocalHist, actHist.ShowLocalHistory, m, full)
		if tks := actTerm.TasksOf(r, row.Path); len(tks) > 0 { // 仓库根的 package.json / Makefile / justfile……：挑一个跑
			m.Submenu(i18n.T("运行"), func(m menu) {
				for _, tk := range tks {
					if m.Item(tk.Cmd).Chosen() {
						actTerm.RunTask(r, tk)
					}
				}
			})
		}
		m.Separator()
		compareItems(actTree, m, r, row.Path)
	}
	if !r.Plain {
		m.Separator()
		if m.Item(i18n.T("添加到 .gitignore")).Disabled(!app.CanIgnore([]app.TreeRow{tr})).Chosen() {
			actTree.IgnoreRows([]app.TreeRow{tr})
		}
	}
	w := actGit.WebOf(r)
	m.Separator()
	if shortcut(m.Item(i18n.T("快速查看")), "tree.quickLook").Chosen() {
		actTree.QuickLook(full)
	}
	if !row.Dir && m.Item(i18n.T("用默认应用打开")).Chosen() {
		openWithDefault(win.Hooks(), actApp.Fail, full)
	}
	if w.OK() && m.Item(i18n.Tf("在 %s 打开", w.Site())).Disabled(row.Code == '?' || row.Code == 'A').Chosen() {
		actGit.OpenWeb(w.File(r.WebRef(), row.Path, row.Dir && !isLink))
	}
}

// linkedMenuEdActs 是 linkedMenu 要编辑器模块做的事（app.EdMod 满足它）。
type linkedMenuEdActs interface {
	OpenFile(r *app.Repo, rel string, pin bool) *docs.Doc
	OpenFileSide(r *app.Repo, rel string) *docs.Doc
}

// linkedMenuTreeActs 是 linkedMenu 要文件树模块做的事（app.TreeMod 满足它）。
type linkedMenuTreeActs interface {
	ToggleDir(r *app.Repo, p string)
}

// linkedMenu 是指向目录的链接里面的行的右键菜单：只能展开 / 打开、在访达中显示、复制路径
// （它们在链接指向的地方：不新建、不重命名、不删，也没有 git 状态）。
func linkedMenu(proc *app.Process, host *app.Host, actEd linkedMenuEdActs, actTree linkedMenuTreeActs, m menu, r *app.Repo, row files.Row) {
	full := filepath.Join(r.Root, filepath.FromSlash(row.Path))
	if row.Dir {
		label := i18n.T("展开")
		if row.Open {
			label = i18n.T("收起")
		}
		if m.Item(label).Chosen() {
			actTree.ToggleDir(r, row.Path)
		}
	} else {
		if m.Item(i18n.T("打开")).Chosen() {
			actEd.OpenFile(r, row.Path, true)
		}
		if shortcut(m.Item(i18n.T("在侧边打开")), "tree.openSide").Chosen() {
			actEd.OpenFileSide(r, row.Path)
		}
	}
	m.Separator()
	if m.Item(i18n.T("在 Finder 中显示")).Chosen() {
		host.InFinder(full)
	}
	if m.Item(i18n.T("复制路径")).Chosen() {
		proc.CopyText(full)
	}
}

// clipItemsActs 是 clipItems 要文件树模块做的事（app.TreeMod 满足它）。
type clipItemsActs interface {
	CopyRows(rows []app.TreeRow)
	DuplicateRows(rows []app.TreeRow)
	PasteInto(r *app.Repo, dir string)
}

// clipItems 是复制 / 粘贴 / 创建副本：复制、创建副本对 rows，粘贴到 at 那行（PasteDir），⌘C 记下的没有时灰着。
func clipItems(tree *app.TreeState, act clipItemsActs, m menu, at app.TreeRow, rows []app.TreeRow) {
	copyLabel, dupLabel := i18n.T("复制"), i18n.T("创建副本")
	if len(rows) > 1 {
		copyLabel, dupLabel = i18n.Tn("复制 %d 项", len(rows)), i18n.Tn("创建 %d 个副本", len(rows))
	}
	if shortcut(m.Item(copyLabel), "tree.copy").Chosen() {
		act.CopyRows(rows)
	}
	if shortcut(m.Item(i18n.T("粘贴")), "tree.paste").Disabled(len(tree.Clip) == 0).Chosen() {
		act.PasteInto(at.Repo, app.PasteDir(at))
	}
	if shortcut(m.Item(dupLabel), "tree.duplicate").Chosen() {
		act.DuplicateRows(rows)
	}
}

// noDiffWhy 是文件行"查看 diff"灰着的原因：文件没有改动时。
func noDiffWhy(clean bool) string {
	if clean {
		return i18n.T("没有改动")
	}
	return ""
}

// compareItemsActs 是 compareItems 要文件树模块做的事（app.TreeMod 满足它）。
type compareItemsActs interface {
	CanCompareWithSel(r *app.Repo, rel string) bool
	CompareClipboard(r *app.Repo, rel string) *docs.Doc
	CompareSelName() string
	CompareWithSel(r *app.Repo, rel string) *docs.Doc
	SelectForCompare(r *app.Repo, rel string)
}

// compareItems 是文件行右键里比较的三项：选择以进行比较、与已选的比较（选过别的文件才有）、与剪贴板比较
// （建菜单时不读剪贴板：读系统剪贴板要回主线程，空着的点了再说）。
func compareItems(act compareItemsActs, m menu, r *app.Repo, rel string) {
	if m.Item(i18n.T("选择以进行比较")).Chosen() {
		act.SelectForCompare(r, rel)
	}
	if act.CanCompareWithSel(r, rel) && m.Item(i18n.Tf("与 %s 比较", act.CompareSelName())).Chosen() {
		act.CompareWithSel(r, rel)
	}
	if m.Item(i18n.T("与剪贴板比较")).Chosen() {
		act.CompareClipboard(r, rel)
	}
}

// chosenMenu 是文件树里选了多行、右键其中一行（at）时的菜单：作用于选中的全部（可以跨仓库），粘贴到 at 那行。
// 看历史、重命名只对一项，灰着；选中里有仓库行时不能移到废纸篓。选中里有链接目录里面的行时只能打开、
// 在访达中显示、复制路径（同 linkedMenu）。
func chosenMenu(win *app.Window, wsp *app.Workspace, actTree app.TreeMod, m menu, at app.TreeRow, rows []app.TreeRow) {
	n, nf, nc := len(rows), app.Files(rows), app.Changed(rows)
	if m.Item(i18n.Tn("打开 %d 个文件", nf)).Disabled(nf == 0).Chosen() {
		actTree.OpenRows(rows)
	}
	if shortcut(m.Item(i18n.Tn("在侧边打开 %d 个文件", nf)), "tree.openSide").Disabled(nf == 0).Chosen() {
		actTree.OpenRowsSide(rows)
	}
	if app.CanCompareRows(rows) && m.Item(i18n.T("比较这两个文件")).Chosen() {
		actTree.CompareRows(rows)
	}
	if app.HasLinked(rows) {
		m.Separator()
		if m.Item(i18n.T("在 Finder 中显示")).Chosen() {
			actTree.RevealRows(rows)
		}
		if m.Item(i18n.Tn("复制 %d 个路径", n)).Chosen() {
			win.Proc.CopyText(app.RowPaths(rows, false))
		}
		return
	}
	if m.Item(i18n.Tn("查看 %d 个文件的 diff", nc)).Disabled(nc == 0).Chosen() {
		actTree.DiffRows(rows)
	}
	whyItem(m, i18n.T("查看文件历史"), i18n.T("只能查看一个文件的历史"))
	m.Separator()
	if m.Item(i18n.T("添加到 .gitignore")).Disabled(!app.CanIgnore(rows)).Chosen() {
		actTree.IgnoreRows(rows)
	}
	m.Separator()
	if m.Item(i18n.T("在 Finder 中显示")).Chosen() {
		actTree.RevealRows(rows)
	}
	if m.Item(i18n.Tn("复制 %d 个路径", n)).Chosen() {
		win.Proc.CopyText(app.RowPaths(rows, false))
	}
	if m.Item(i18n.Tn("复制 %d 个仓库内路径", n)).Chosen() {
		win.Proc.CopyText(app.RowPaths(rows, true))
	}
	m.Separator()
	clipItems(wsp.TreeState(), actTree, m, at, rows)
	m.Separator()
	shortcut(whyItem(m, i18n.T("重命名…"), i18n.T("一次只能重命名一项")), "tree.rename")
	if shortcut(m.Item(i18n.Tn("把 %d 项移到废纸篓…", n)).Danger(), "tree.trash").Disabled(app.HasRoot(rows)).Chosen() {
		actTree.TrashRows(rows)
	}
}

// chosenChangeMenuActs 是 chosenChangeMenu 要Git 面板模块做的事（app.GitMod 满足它）。
type chosenChangeMenuActs interface {
	DiscardChanges(rows []app.ChangeRow)
	OpenDiffs(rows []app.ChangeRow)
	RevealChanges(rows []app.ChangeRow)
	StageChanges(rows []app.ChangeRow)
	UnstageChanges(rows []app.ChangeRow)
}

// chosenChangeMenu 是 Git 栏里选了好几项变更、右键其中一项时的菜单：作用于选中的全部（可以跨仓库）；冲突不暂存、不丢弃。
func chosenChangeMenu(proc *app.Process, act chosenChangeMenuActs, m menu, rows []app.ChangeRow) {
	n := len(rows)
	ns, nu := app.CountChanges(rows, app.CanStage), app.CountChanges(rows, app.CanUnstage)
	if m.Item(i18n.Tn("查看 %d 个文件的 diff", n)).Shortcut(0, wui.KeyEnter).Chosen() {
		act.OpenDiffs(rows)
	}
	m.Separator()
	if m.Item(i18n.Tn("暂存 %d 项", ns)).Disabled(ns == 0).Chosen() {
		act.StageChanges(rows)
	}
	if m.Item(i18n.Tn("取消暂存 %d 项", nu)).Disabled(nu == 0).Chosen() {
		act.UnstageChanges(rows)
	}
	if m.Item(i18n.Tn("丢弃 %d 项改动…", ns)).Disabled(ns == 0).Danger().Chosen() {
		act.DiscardChanges(rows)
	}
	m.Separator()
	if m.Item(i18n.T("在 Finder 中显示")).Disabled(n > 10).Chosen() { // 每个目录一个访达窗口，多了只是一串窗口
		act.RevealChanges(rows)
	}
	if m.Item(i18n.Tn("复制 %d 个路径", n)).Chosen() {
		proc.CopyText(app.ChangePaths(rows, false))
	}
	if m.Item(i18n.Tn("复制 %d 个仓库内路径", n)).Chosen() {
		proc.CopyText(app.ChangePaths(rows, true))
	}
}

// stageItemsActs 是 stageItems 要Git 操作模块做的事（app.OpsMod 满足它）。
type stageItemsActs interface {
	Discard(r *app.Repo, ch git.Change)
	MarkResolvedPath(r *app.Repo, rel string)
	Stage(r *app.Repo, paths ...string)
	Unstage(r *app.Repo, paths ...string)
}

// stageItems 是一项变更的暂存那几项：Git 栏的变更行和文件树的文件行共用（一样的命令、一样的确认）。
// tree 是文件树里的：没跟踪的文件只有暂存，删掉它用"移到废纸篓"。
func stageItems(act stageItemsActs, m menu, r *app.Repo, ch git.Change, tree bool) {
	switch ch.Kind {
	case git.Staged:
		if m.Item(i18n.T("取消暂存")).Chosen() {
			act.Unstage(r, ch.Path)
		}
	case git.Unstaged:
		if m.Item(i18n.T("暂存")).Chosen() {
			act.Stage(r, ch.Path)
		}
		if m.Item(i18n.T("丢弃改动…")).Danger().Chosen() {
			act.Discard(r, ch)
		}
	case git.Untracked:
		if m.Item(i18n.T("暂存（git add）")).Chosen() {
			act.Stage(r, ch.Path)
		}
		if !tree && m.Item(i18n.T("删除文件…")).Danger().Chosen() {
			act.Discard(r, ch)
		}
	case git.Conflict:
		if m.Item(i18n.T("标记为已解决")).Chosen() {
			act.MarkResolvedPath(r, ch.Path)
		}
	}
}

// changeMenuAppActs 是 changeMenu（连同它传下去的函数）用到的 App 方法。
type changeMenuAppActs interface {
	Fail(title string, err error)
}

// changeMenu 是 Git 栏变更行、右栏提交文件行的右键菜单。
func changeMenu(win *app.Window, actApp changeMenuAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, m menu, r *app.Repo, ch git.Change) {
	full := filepath.Join(r.Root, filepath.FromSlash(ch.Path))
	if ch.Kind == git.InCommit {
		if m.Item(i18n.T("查看此版本")).Disabled(ch.Code == 'D').Chosen() {
			actEd.OpenVersion(r, ch)
		}
		if m.Item(i18n.T("打开当前文件")).Chosen() {
			actEd.OpenFile(r, ch.Path, true)
		}
	} else if ch.Kind == git.Conflict {
		if m.Item(i18n.T("在编辑器中解决冲突")).Chosen() {
			actOps.OpenConflict(r, ch, true)
		}
		if m.Item(i18n.T("查看 diff（HEAD ↔ 工作区）")).Chosen() {
			actEd.OpenDiff(r, ch, true)
		}
		if m.Item(i18n.T("两边的 diff")).Chosen() {
			actOps.OpenStagesDiff(r, ch.Path)
		}
	} else if m.Item(i18n.T("打开")).Disabled(ch.Code == 'D' || ch.Sub != "").Chosen() { // 子模块是个目录，开不成文件
		actEd.OpenFile(r, ch.Path, true)
	}
	if m.Item(i18n.T("查看文件历史")).Disabled(ch.Kind == git.Untracked).Chosen() {
		actHist.ShowFileHistory(r, ch.Path, false)
	}
	m.Separator()
	stageItems(actOps, m, r, ch, false)
	if ch.Kind != git.InCommit {
		m.Separator()
	}
	if m.Item(i18n.T("在 Finder 中显示")).Chosen() {
		win.Host.InFinder(full)
	}
	if m.Item(i18n.T("复制路径")).Chosen() {
		win.Proc.CopyText(full)
	}
	if m.Item(i18n.T("复制仓库内路径")).Chosen() {
		win.Proc.CopyText(ch.Path)
	}
	m.Separator()
	if m.Item(i18n.T("用默认应用打开")).Disabled(ch.Code == 'D').Chosen() {
		openWithDefault(win.Hooks(), actApp.Fail, full)
	}
	if w := actGit.WebOf(r); w.OK() {
		u, ok := w.File(r.WebRef(), ch.Path, false), ch.Kind != git.Untracked && ch.Code != 'A'
		if ch.Kind == git.InCommit { // 这次提交里的那个版本（删掉的看父提交里的）
			ref := ch.Commit
			if ch.Code == 'D' {
				ref = ch.Parent
			}
			u, ok = w.File(ref, ch.Path, false), ref != "" && actHist.Pushed(r, ch.Commit) && !app.PanelOf(r).InStash(ch)
		}
		if m.Item(i18n.Tf("在 %s 打开", w.Site())).Disabled(!ok).Chosen() {
			actGit.OpenWeb(u)
		}
	}
}

// commitMenuAppActs 是 commitMenu（连同它传下去的函数）用到的 App 方法。
type commitMenuAppActs interface {
	OpenNewBranch(r *app.Repo, from string)
	UseRepo(r *app.Repo)
}

// commitMenu 是右栏提交行的右键菜单。
func commitMenu(win *app.Window, actApp commitMenuAppActs, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, m menu, r *app.Repo, cm git.Commit) {
	// 菜单里的操作都落在这个提交的仓库上，并把当前仓库切到它（"所有仓库"视图里它不一定是当前的）
	chosen := func(it menuItem) bool {
		if !it.Chosen() {
			return false
		}
		actApp.UseRepo(r)
		return true
	}
	if chosen(m.Item(i18n.T("复制提交哈希"))) {
		win.Proc.CopyText(cm.Hash)
	}
	if chosen(m.Item(i18n.Tf("复制短哈希 %s", cm.Short))) {
		win.Proc.CopyText(cm.Short)
	}
	if w := actGit.WebOf(r); w.OK() && chosen(m.Item(i18n.Tf("在 %s 打开", w.Site())).Disabled(!actHist.Pushed(r, cm.Hash))) {
		actGit.OpenWeb(w.Commit(cm.Hash))
	}
	if chosen(m.Item(i18n.T("复制提交信息"))) {
		msg := cm.Subject
		if cm.Body != "" {
			msg += "\n\n" + cm.Body
		}
		win.Proc.CopyText(msg)
	}
	m.Separator()
	if chosen(m.Item(i18n.T("从这里新建分支…"))) {
		actApp.OpenNewBranch(r, cm.Short)
	}
	if chosen(m.Item(i18n.T("在这里打标签…"))) {
		actOps.OpenNewTag(r, cm.Short)
	}
	if chosen(m.Item(i18n.T("检出这个提交（分离 HEAD）…"))) {
		actOps.Checkout(r, cm) // 它先问
	}
	if why := app.PickWhy(r, cm); chosen(m.Item(withWhy(i18n.T("拣选这个提交"), why)).Disabled(why != "")) {
		actOps.CherryPick(r, cm)
	}
	if why := app.RevertWhy(r, cm); chosen(m.Item(withWhy(i18n.T("还原这个提交…"), why)).Disabled(why != "")) {
		actOps.Revert(r, cm) // 它先问
	}
	why := app.ResetWhy(r, cm)
	m.Submenu(withWhy(i18n.T("重置到这个提交"), why), func(m menu) {
		for _, mode := range []app.ResetMode{app.ResetSoft, app.ResetMixed, app.ResetHard} {
			it := m.Item(mode.Label())
			if mode == app.ResetHard {
				it.Danger()
			}
			if chosen(it) {
				actOps.ResetTo(r, cm, mode) // 三档都先问
			}
		}
	}).Disabled(why != "")
	if actHist.RebaseView(r) { // 只在当前分支的历史里（不筛、不是所有分支 / 所有仓库）
		m.Separator()
		why := actOps.RebaseWhy(r, cm)
		label := i18n.T("从这里开始交互式变基…")
		if why != "" {
			label = i18n.Tf("从这里开始交互式变基（%s）", why) // 原生菜单项没有悬停说明，原因括在后面
		}
		if chosen(m.Item(label).Disabled(why != "")) {
			actOps.OpenRebase(r, cm)
		}
	}
	m.Separator()
	from := app.HistOf(r).CompareFrom
	if chosen(m.Item(i18n.T("标记为比较起点")).Checked(from != nil && from.Hash == cm.Hash)) {
		actHist.MarkCompareFrom(r, cm)
	}
	if from != nil && from.Hash != cm.Hash && chosen(m.Item(i18n.Tf("与 %s 比较", from.Short))) {
		actHist.CompareCommits(r, *from, cm)
	}
}

// stashMenuActs 是 stashMenu 要Git 面板模块做的事（app.GitMod 满足它）。
type stashMenuActs interface {
	StashApply(r *app.Repo, s git.Stash)
	StashDrop(r *app.Repo, s git.Stash)
	StashPopRef(r *app.Repo, s git.Stash)
	ToggleStash(r *app.Repo, s git.Stash)
}

// stashMenu 是 Git 栏里一条贮藏的右键菜单。
func stashMenu(proc *app.Process, act stashMenuActs, m menu, r *app.Repo, s git.Stash) {
	look := i18n.T("查看改动")
	if app.PanelOf(r).StashOpen[s.Hash] {
		look = i18n.T("收起")
	}
	if m.Item(look).Chosen() {
		act.ToggleStash(r, s)
	}
	m.Separator()
	if m.Item(i18n.T("应用贮藏")).Chosen() {
		act.StashApply(r, s)
	}
	if m.Item(i18n.T("弹出贮藏")).Chosen() {
		act.StashPopRef(r, s)
	}
	m.Separator()
	if m.Item(i18n.T("丢弃贮藏…")).Danger().Chosen() {
		act.StashDrop(r, s)
	}
	m.Separator()
	if m.Item(i18n.Tf("复制名字 %s", s.Ref)).Chosen() {
		proc.CopyText(s.Ref)
	}
}

// tabMenuAppActs 是 tabMenu（连同它传下去的函数）用到的 App 方法。
type tabMenuAppActs interface {
	AfterFrame(fn func())
	RevealDoc(d *docs.Doc)
}

// tabMenu 是标签的右键菜单。
func tabMenu(win *app.Window, actApp tabMenuAppActs, actEd app.EdMod, actGit app.GitMod, actHist app.HistMod, actTerm app.TermMod, m menu, d *docs.Doc) {
	g := actEd.GroupOf(d)
	if g == nil {
		return // 菜单开着时标签关了（⌘W）：什么也不加，PopMenu.Refresh 见空菜单就关
	}
	ds, _ := actEd.GroupDocs(g)
	if m.Item(i18n.T("关闭")).Chosen() {
		actEd.CloseDoc(d)
	}
	// 关其他 / 已保存的 / 全部都只在这个标签那一组里：先把键盘换过去
	if m.Item(i18n.T("关闭其他")).Disabled(len(ds) < 2).Chosen() {
		actEd.FocusGroup(g)
		actEd.CloseOthers(d)
	}
	saved := m.Item(i18n.T("关闭已保存的"))
	if g == actEd.FocusedGroup() { // ⌥⌘W 关的是键盘所在那组：标签在别的组时不标（同 splitItems）
		shortcut(saved, "file.closeSaved")
	}
	if saved.Chosen() {
		actEd.FocusGroup(g)
		actEd.CloseSaved()
	}
	if m.Item(i18n.T("关闭全部")).Chosen() {
		actEd.FocusGroup(g)
		actEd.CloseOthers(nil)
	}
	if r, tt := actTerm.TermTabOf(d); tt != nil { // 编辑器区的终端：同底栏终端标签的那几项，加挪回底栏
		m.Separator()
		if m.Item(i18n.T("重命名…")).Chosen() {
			actTerm.StartRenameTerm(r, tt)
		}
		if m.Item(i18n.T("挪回底栏")).Chosen() {
			actTerm.MoveTermToBottom(d)
		}
		p := tt.Current()
		if m.Item(i18n.T("把终端内容开成标签")).Disabled(p.Term == nil).Chosen() {
			actTerm.OpenPaneText(r, tt, p)
		}
		if m.Item(i18n.T("复制全部输出")).Disabled(p.Term == nil).Chosen() {
			actTerm.CopyPaneOutput(p)
		}
	}
	if app.IsSidePreview(d) { // 并排的 Markdown 预览：锁定了就不跟着换到别的 Markdown 标签
		m.Separator()
		if shortcut(m.Item(i18n.T("锁定预览")).Checked(app.PreviewLocked(d)), "view.markdownLockPreview").Chosen() {
			actEd.LockPreview(d)
		}
	}
	m.Separator()
	splitItems(actEd, m, d)
	if m.Item(i18n.T("固定标签")).Disabled(d.Pinned).Chosen() {
		actEd.PinTab(d)
	}
	if d.IsFile() && actEd.RepoOf(d) != nil {
		if m.Item(i18n.T("在文件树里显示")).Chosen() {
			actApp.AfterFrame(func() { actApp.RevealDoc(d) })
		}
	}
	if d.IsFile() && d.Snapshot == 0 {
		localHistItem(actHist.LocalHist, actHist.ShowLocalHistory, m, d.Abs)
	}
	pathItems(win.Proc, win.Hooks(), actGit, actEd, m, d)
}

// localHistItem 是标签、编辑器、文件树文件行右键里的"查看本地历史"：仓库外、未跟踪的也能用。
func localHistItem(localHist func() *lhist.Store, showLocalHistory func(abs string), m menu, abs string) {
	if abs != "" && m.Item(i18n.T("查看本地历史")).Disabled(localHist() == nil).Chosen() {
		showLocalHistory(abs)
	}
}

// lspWriteItemsLSPActs 是 lspWriteItems 要语言服务器模块做的事（app.LSPMod 满足它）。
type lspWriteItemsLSPActs interface {
	CodeAction(d *docs.Doc)
	CodeActionWhy(d *docs.Doc) string
	HasLSP(d *docs.Doc) bool
	RenameSymbol(d *docs.Doc)
	RenameSymbolWhy(d *docs.Doc) string
}

// lspWriteItemsEdActs 是 lspWriteItems 要编辑器模块做的事（app.EdMod 满足它）。
type lspWriteItemsEdActs interface {
	CurrentDoc() *docs.Doc
}

// lspWriteItems 是编辑器右键菜单里语言服务器的写操作，跟在查找引用后面：重命名符号（F2）、代码操作（⌘.）。
// 这种文件开着语言服务器时才列（都关着时菜单和以前一样）；还没就绪、服务器不支持、文件只读时灰着写原因。
func lspWriteItems(actLSP lspWriteItemsLSPActs, actEd lspWriteItemsEdActs, m menu, d *docs.Doc) {
	if !actLSP.HasLSP(d) {
		return
	}
	cur := actEd.CurrentDoc() == d
	rename := whyItem(m, i18n.T("重命名符号…"), actLSP.RenameSymbolWhy(d))
	if cur {
		shortcut(rename, "editor.rename")
	}
	if rename.Chosen() {
		actLSP.RenameSymbol(d)
	}
	action := whyItem(m, i18n.T("代码操作…"), actLSP.CodeActionWhy(d))
	if cur {
		shortcut(action, "editor.codeAction")
	}
	if action.Chosen() {
		actLSP.CodeAction(d)
	}
}

// formatItem 是“格式化文档”（能改的文件才有；这种语言没有命令时照样能点，提示里说为什么）。
func formatItem(currentDoc func() *docs.Doc, format func(d *docs.Doc), m menu, d *docs.Doc) {
	if !d.IsFile() || !d.Editable() {
		return
	}
	it := m.Item(i18n.T("格式化文档")).Disabled(!app.CanFormat(d) || app.FormatOf(d).Running)
	if currentDoc() == d {
		shortcut(it, "editor.format")
	}
	if it.Chosen() {
		format(d)
	}
}

// splitItemsActs 是 splitItems 要编辑器模块做的事（app.EdMod 满足它）。
type splitItemsActs interface {
	CanMirror(d *docs.Doc) bool
	CanSplit(d *docs.Doc, s app.Side) bool
	CurrentDoc() *docs.Doc
	OpenMirror(d *docs.Doc) *docs.Doc
	SplitDoc(d *docs.Doc, s app.Side)
}

// splitItems 是标签和编辑器右键菜单里的"拆分"子菜单：把 d 搬进它那组某一边新分出的一组，键盘跟过去。
// 放不下的方向灰；那组只有它一个（哪边都分不了）整项灰。⌘\ / ⌥⌘\（改过的键照改后的）只在 d 是键盘所在组的当前标签时标出来，
// 不然按了分的是别的标签。文件标签后面跟一项“在另一组里再开一份”（镜像，⇧⌘\）。
func splitItems(act splitItemsActs, m menu, d *docs.Doc) {
	cur := act.CurrentDoc() == d
	m.Submenu(i18n.T("拆分"), func(m menu) {
		item := func(label string, s app.Side, id string) {
			it := m.Item(label).Disabled(!act.CanSplit(d, s))
			if cur && id != "" {
				shortcut(it, id)
			}
			if it.Chosen() {
				act.SplitDoc(d, s)
			}
		}
		item(i18n.T("向右拆分"), app.SideRight, "view.splitRight")
		item(i18n.T("向下拆分"), app.SideBottom, "view.splitDown")
		item(i18n.T("向左拆分"), app.SideLeft, "")
		item(i18n.T("向上拆分"), app.SideTop, "")
	}).Disabled(!act.CanSplit(d, app.SideRight) && !act.CanSplit(d, app.SideBottom))
	if d.IsFile() { // 镜像：同一个文件在另一组里再开一份
		it := m.Item(i18n.T("在另一组里再开一份")).Disabled(!act.CanMirror(d))
		if cur {
			shortcut(it, "view.openInOtherGroup")
		}
		if it.Chosen() {
			act.OpenMirror(d)
		}
	}
}

// pathItemsGitActs 是 pathItems 要Git 面板模块做的事（app.GitMod 满足它）。
type pathItemsGitActs interface {
	OpenWeb(u string)
	WebLines(d *docs.Doc) (u string, ok bool)
	WebOf(r *app.Repo) git.Web
}

// pathItemsEdActs 是 pathItems 要编辑器模块做的事（app.EdMod 满足它）。
type pathItemsEdActs interface {
	RepoOf(d *docs.Doc) *app.Repo
}

func pathItems(proc *app.Process, host *app.Host, actGit pathItemsGitActs, actEd pathItemsEdActs, m menu, d *docs.Doc) {
	if d.Abs == "" {
		return
	}
	m.Separator()
	if m.Item(i18n.T("在 Finder 中显示")).Chosen() {
		host.InFinder(d.Abs)
	}
	if u, ok := actGit.WebLines(d); u != "" && m.Item(i18n.Tf("在 %s 打开这几行", actGit.WebOf(actEd.RepoOf(d)).Site())).Disabled(!ok).Chosen() {
		actGit.OpenWeb(u)
	}
	if m.Item(i18n.T("复制路径")).Chosen() {
		proc.CopyText(d.Abs)
	}
}

// openWithDefault 用默认应用打开 path：经 a.ShowPath（测试里换掉），打不开的弹应用自己的提示。
func openWithDefault(host *app.Host, fail func(title string, err error), path string) {
	if err := host.ShowPath(path); err != nil {
		fail(i18n.T("打不开文件"), err)
	}
}
