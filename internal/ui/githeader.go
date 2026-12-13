package ui

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是 Git 栏里一个仓库的段头，和它下面合并 / 变基停在一半时的横幅。

// headState 是段头上跟着仓库变的东西。
type headState struct {
	plain       bool // 普通文件夹：只有段头，灰的、不能展开
	ready       bool // 是 Git 仓库，状态读到了、没出错
	current     bool
	open        bool
	linked      bool
	ongoing     git.Ongoing
	stashes, wt int // 收着时才写的贮藏、工作树条数（设置里开着才有）
}

func headOf(set *workspace.Settings, wsp *app.Workspace, actGit app.GitMod, r *app.Repo) headState {
	h := headState{plain: r.Plain, ready: r.Loaded && r.Err == nil && !r.Plain, current: r == wsp.Current(), open: actGit.GitOpen(r), linked: r.Wt.Linked, ongoing: r.Extra.Ongoing}
	if !h.open {
		if set.ShowStashes {
			h.stashes = len(r.Extra.Stashes)
		}
		if set.ShowWorktrees {
			h.wt = len(r.Wt.List)
		}
	}
	return h
}

// repoHeader 是一个仓库段的段头（el 是列表的那一行）：箭头、仓库名、分支和领先 / 落后、（收起时）贮藏条数，右边是收起时的改动数
// （展开时下面的分组标题上就有，不写两遍；干净的是一个勾）、拉取和推送，在读状态或跑 git 操作时转圈。
// 暂存的按钮在分组标题上。点它展开 / 收起并切成当前仓库，右键是仓库菜单。它会贴在列表顶上，要有底色。
func repoHeader(win *app.Window, wsp *app.Workspace, actApp gitRowSharedAppActs, actGit app.GitMod, actHist app.HistMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod, actTree app.TreeMod, actWt app.WtMod, el wui.Element, r *app.Repo) {
	t := theme()
	vibrancy := wui.Current().Vibrancy()
	h := read(func() headState { return headOf(win.Settings(), wsp, actGit, r) })
	el.OnClick(func() {
		actGit.ToggleGitRepo(r)
		actApp.UseRepo(r)
	})
	ctxMenu(el, func(m menu) {
		repoMenu(win, wsp, actApp, actGit, actHist, actOps, actRepos, actSearch, actTerm, actTree, actWt, m, r, false)
	})
	row := wui.Row().Style(s.Height(34), s.Padding(0, 4, 0, 2), s.Gap(6), s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border.Alpha(0.6)), s.Background(func() s.Color {
			if vibrancy.Get() { // 贴在顶上，要不透明的底挡住滚上来的行：不通透时和窗口同色（柔和底再画上同一片色斑），开着材质时是一条浅色带
				return t.Surface
			}
			return windowBg(t)
		}))
	underBackdrop(win.Settings(), row)
	row.Children(func() {
		wui.Show(func() bool { return h.Get().plain }, func() {
			wui.Box().Style(s.Width(16), s.NoShrink(true))
		}, func() {
			chevron(iconRow, func() bool { return actGit.GitOpen(r) }, r.Name, s.TextColor(t.TextMuted), func() { actGit.ToggleGitRepo(r) })
			repoDot(wsp.Repos, r, nil)
		})
		wui.Text(r.Name).Style(s.FontSize(repoFont()), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1), s.TextColor(func() s.Color {
			switch h := h.Get(); {
			case h.plain:
				return t.TextMuted
			case !h.current:
				return t.Text.Alpha(0.85)
			}
			return t.Text
		}))
		wui.Show(func() bool { return h.Get().ready }, func() { headBranch(actHist, actOps, r) })
		wui.Show(func() bool { return h.Get().linked }, func() { linkedTag(r, nil) })
		wui.DynamicOn(func() git.Ongoing { return h.Get().ongoing }, func(op git.Ongoing) {
			if op != git.NoOp {
				pill(op.Badge(), t.Warning, nil).Tooltip(i18n.Tf("正在%s：看下面的横幅", op.String()))
			}
		})
		headCount(iconArchive, "%s 条贮藏", func() int { return h.Get().stashes })
		headCount(iconWorktree, "%s 个工作树", func() int { return h.Get().wt })
		wui.Spacer().Style(s.Grow(1))
		when(func() bool { return repoBusy(r) }, func() { queueButton(wsp.NetView(), actOps, r) }, func() { headStatus(r, func() bool { return h.Get().open }) })
		wui.Show(func() bool { return h.Get().ready }, func() { headSync(win.Settings(), actApp.UseRepo, actOps, r) })
	})
}

// repoBusy 是 r 有 git 写命令在跑或在排队。
func repoBusy(r *app.Repo) bool { return r.Running() != nil || len(r.Ops.Queue) > 0 }

// headBranch 是段头上的分支名，点开这个仓库的分支菜单（别的仓库就地切，不用先切当前仓库）；点它不折叠段落。
// 段头挤的时候分支先缩到只剩图标（只剩图标也能点），再轮到仓库名。
func headBranch(actHist app.HistMod, actOps app.OpsMod, r *app.Repo) {
	t := theme()
	tip := i18n.Tf("切换 %s 的分支", r.Name)
	b := wui.ButtonBase().Label(tip).Tooltip(tip).Style(s.Gap(3), s.Align(s.Center), s.MinWidth(iconInline), s.Shrink(1000), s.Padding(1, 3), s.Margin(0, -3),
		s.Radius(4), s.Cursor(s.CursorPointer), s.Hover(s.Background(toolFill(t, 0.08)))).Children(func() {
		wui.Icon(iconBranch).Style(s.FontSize(iconInline), s.TextColor(t.TextMuted), s.NoShrink(true))
		wui.Text(read(func() string { return r.Status.Branch })).Style(s.FontSize(sideSub), s.TextColor(t.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
	})
	menuButton(b, func(m menu) { branchMenu(actHist, actOps, m, r) })
}

// headCount 是收着的段头上一个小图标加个数（贮藏、工作树），是 0 时没有；tip 是说明，%s 处是个数。
func headCount(ic *wui.SVG, tip string, n func() int) {
	muted := s.Palette.TextMuted
	wui.DynamicOn(n, func(n int) {
		if n == 0 {
			return
		}
		tip := i18n.Tf(tip, strconv.Itoa(n))
		wui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Tooltip(tip).Label(tip).Children(func() {
			wui.Icon(ic).Style(s.FontSize(iconInline), s.TextColor(muted))
			wui.Text(strconv.Itoa(n)).Style(s.FontSize(sideSub), s.TextColor(muted), s.SingleLine(true))
		})
	})
}

// headStatus 是段头右边的一小块：在读的转圈、出错的"!"、干净的勾、收着时的改动数（一个数，各组几条写在悬停提示里，
// 有冲突时是红的）。
func headStatus(r *app.Repo, open func() bool) {
	type status struct {
		reading, plain, clean, conflict bool
		err                             string
		n                               int
		sum                             string
	}
	t := theme()
	remake(func() status {
		switch st := r.Status; {
		case showReading(r):
			return status{reading: true}
		case r.Err != nil:
			return status{err: r.Err.Error()}
		case !r.Loaded:
			return status{}
		case r.Plain:
			return status{plain: true}
		case st.Count == 0:
			return status{clean: true}
		case !open():
			return status{n: st.Count, conflict: st.Conflicts > 0, sum: changeSummary(st)}
		}
		return status{}
	}, func(st status) {
		switch {
		case st.reading:
			wui.Spinner()
		case st.err != "":
			pill("!", t.Danger, nil).Tooltip(st.err)
		case st.plain:
			wui.Text(i18n.T("不是 Git 仓库")).Style(s.FontSize(sideSub), s.TextColor(t.TextMuted), s.SingleLine(true))
		case st.clean: // 一个绿色圈中勾，不写字
			wui.Icon(iconCheck).Style(s.FontSize(iconTool), s.TextColor(t.Success), s.NoShrink(true)).
				Label(i18n.T("工作区干净")).Tooltip(i18n.T("工作区干净"))
		case st.n > 0:
			color := kindColor(t, git.Unstaged)
			if st.conflict {
				color = kindColor(t, git.Conflict)
			}
			pill(strconv.Itoa(st.n), color, nil).Tooltip(st.sum).Label(st.sum)
		}
	})
}

// headSync 是段头最右边的领先 / 落后和拉取、推送两个按钮。
func headSync(set *workspace.Settings, useRepo func(r *app.Repo), actOps app.OpsMod, r *app.Repo) {
	sync := read(func() syncState { return syncOf(set, r) })
	upDown := func() string {
		st, parts := sync.Get(), []string(nil)
		if st.behind > 0 {
			parts = append(parts, "↓"+strconv.Itoa(st.behind))
		}
		if st.ahead > 0 {
			parts = append(parts, "↑"+strconv.Itoa(st.ahead))
		}
		return strings.Join(parts, " ")
	}
	wui.Show(func() bool { return upDown() != "" }, func() {
		wui.Text(upDown).Style(s.FontSize(sideSub), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.NoShrink(true), s.FontFeatures("tnum")).
			Tooltip(i18n.T("和上游比：↓ 落后、↑ 领先"))
	})
	syncButton(iconPull, i18n.Tf("拉取 %s", r.Name), func() string { return sync.Get().pullTip }, func() bool { return sync.Get().pullOff }, func() bool { return sync.Get().pulling }, func() {
		useRepo(r)
		actOps.Pull(r)
	})
	push := syncButton(iconPush, i18n.Tf("推送 %s", r.Name), func() string { return sync.Get().pushTip }, func() bool { return sync.Get().pushOff }, func() bool { return sync.Get().pushing }, func() {
		useRepo(r)
		actOps.Push(r)
	})
	ctxMenu(push, func(m menu) { pushMenu(actOps.PushForce, actOps.Sync, m, r) })
}

// syncButton 是段头右边的拉取 / 推送按钮（midToolSize 见方）：busy（这个仓库的这条在跑或在排队）时图标换成转圈。
// label 带仓库名（每个仓库一组，读屏和测试按它找），tip 和标题栏的同一个按钮一样（syncOf）。
// off 时画灰、点了没反应，但照样接住这一下：不然落到段头上，把这一段收起来了。
func syncButton(ic *wui.SVG, label string, tip func() string, off, busy func() bool, fn func()) wui.Element {
	b := wui.Row().Label(label).Style(s.Width(midToolSize), s.Height(midToolSize), s.Dynamic(func() s.Attr {
		if off() {
			return toolOff()
		}
		return toolStyle(false)
	}))
	tooltip(b, tip)
	return b.OnClick(func() {
		if !off() {
			fn()
		}
	}).Children(func() {
		wui.Show(busy, func() { wui.Spinner().Style(s.Width(iconInline), s.Height(iconInline)) }, func() { wui.Icon(ic).Style(s.FontSize(iconRow)) })
	})
}

// ongoingRow 是段头下面的进行中横幅：停在哪一步、还有没有冲突，继续 / 跳过 / 放弃（都在 app/ongoing.go）。
// 这一行不能选中；按钮的点击归按钮。
func ongoingRow(actOps app.OpsMod, r *app.Repo) {
	t := theme()
	const indent = iconRow + 6
	sub := s.Of(s.FontSize(sideSub), s.TextColor(t.TextMuted))
	wui.Column().Style(s.Padding(6, 10), s.Gap(4), s.Background(t.Warning.Alpha(0.12)), s.BorderWidth(1, 0, 1, 0), s.BorderColor(t.Border)).Children(func() {
		wui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			wui.Icon(iconAlert).Style(s.FontSize(iconRow), s.TextColor(t.Warning))
			wui.Text(read(func() string { return app.OngoingTitle(r) })).Style(s.FontSize(sideFont()), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
		})
		wui.Row().Style(s.Gap(6), s.Wrap(true), s.Padding(0, 0, 0, indent)).Children(func() {
			onto := read(func() string {
				if p := r.Extra.Progress; r.Extra.Ongoing == git.Rebasing && p.Branch != "" && p.Onto != "" {
					return p.Branch + " → " + p.Onto
				}
				return ""
			})
			wui.Show(func() bool { return onto.Get() != "" }, func() {
				wui.Text(onto).Style(sub, s.SingleLine(true), s.NoShrink(true))
			})
			wui.Text(read(func() string { return app.OngoingNote(r) })).Style(sub, s.MinWidth(0))
		})
		remake(func() git.Ongoing { return r.Extra.Ongoing }, func(op git.Ongoing) {
			if op == git.NoOp { // 刚结束，这一行马上就没了
				return
			}
			wui.Row().Style(s.Gap(6), s.Padding(2, 0, 0, indent), s.Align(s.Center)).Children(func() { ongoingButtons(actOps, r, op) })
		})
	})
}

// ongoingButtons 是横幅上的继续 / 跳过 / 放弃。继续是强调色底的小按钮，有冲突时灰、提示里写还剩几个文件。
func ongoingButtons(actOps app.OpsMod, r *app.Repo, op git.Ongoing) {
	bannerButton(op.ContinueLabel(), i18n.Tf("git %s，用原来的提交信息", strings.Join(op.ContinueArgs(), " ")), func() string {
		if n := r.Status.Conflicts; n > 0 {
			return i18n.Tn("还有 %d 个文件有冲突：先解决、标记为已解决，才能继续", n)
		}
		return ""
	}, true, func() { actOps.ContinueOngoing(r) })
	if args := op.SkipArgs(); args != nil {
		bannerButton(i18n.T("跳过"), i18n.Tf("跳过停在的这个提交（git %s，会先问）", strings.Join(args, " ")), nil, false, func() { actOps.SkipOngoing(r) })
	}
	bannerButton(i18n.T("放弃"), i18n.Tf("%s（git %s，会先问）", op.AbortLabel(), strings.Join(op.AbortArgs(), " ")), nil, false, func() { actOps.AbortOngoing(r) })
}

// bannerButton 是合并 / 变基横幅里的小文字按钮（高 22）：primary 是强调色底（继续），其余是一层淡底；
// why（nil 是总能点）不空时灰着、点了没用，提示里写原因、不写 tip。
func bannerButton(label, tip string, why func() string, primary bool, fn func()) wui.Element {
	t := theme()
	if why == nil {
		why = func() string { return "" }
	}
	no := read(why)
	b := wui.ButtonBase().Label(label).Style(s.Height(22), s.Padding(0, 10), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Dynamic(func() s.Attr {
		switch {
		case no.Get() != "":
			return s.Of(s.TextColor(t.TextMuted.Alpha(0.7)), s.Background(toolFill(t, 0.05)))
		case primary:
			return s.Of(s.Cursor(s.CursorPointer), s.TextColor(t.AccentText), s.Background(t.Accent), s.Hover(s.Background(t.Accent.Alpha(0.88))))
		}
		return s.Of(s.Cursor(s.CursorPointer), s.TextColor(t.Text), s.Background(toolFill(t, 0.07)), s.Hover(s.Background(toolFill(t, 0.12))))
	}))
	tooltip(b, func() string {
		switch w := no.Get(); {
		case w != "":
			return withWhy(label, w)
		case tip != "":
			return label + "\n" + tip
		}
		return label
	})
	return b.OnClick(func() {
		if why() == "" {
			fn()
		}
	}).Children(func() {
		wui.Text(label).Style(s.FontSize(11.5), s.FontWeight(500), s.SingleLine(true))
	})
}
