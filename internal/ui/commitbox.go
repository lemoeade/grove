package ui

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是 Git 栏里每个仓库的提交框。它是列表里的一行，别的行怎么变它都不重做：字、焦点、输入法写到一半的都留着。

// 提交框的尺寸：框的圆角、框里的字到边的留白，框里分裂按钮的高、圆角和到框边的距离。
// 按钮的圆角比框小，差不多是框的圆角减去到框边的距离，内外两道弧才贴得顺。
const (
	commitRadius = 10
	commitPadY   = 6
	commitPadX   = 10
	commitBtnH   = 22
	commitBtnR   = 6
	commitInset  = 5
	vsCommitBtnH = 26 // VS Code 源代码管理里“✓ 提交”按钮的高
)

// commitRow 是仓库段里的提交框（工作树组头下面、改动分组上面）：一个框管到底。平时只有一行，看着就是输入框；
// 写了信息框长高（到四行），右下角长出分裂按钮，按钮上写着点了会怎样（commitLabel），▾ 里是提交并推送、修改上一次提交、
// 撤销上次提交（commitBoxMenu）。没写信息时指针移上来，框右边出一个小 ▾，同一个菜单。
// ⌘↩ 和按钮一样；信息空着按 Esc 收起来，空着按 ↑ 翻以前写过的。
func commitRow(update func(func()), actApp useRepoActs, actGit app.GitMod, actOps app.OpsMod, actWin app.WinMod, r *app.Repo) {
	input := func() {
		when(func() bool { return app.CommitShown(r) }, func() { commitInput(update, actGit, actWin, actApp, r) }, func() { commitIdle(actGit, actOps, actApp, r) })
	}
	if vscode() {
		vsCommitRow(actApp, actGit, actOps, r, input)
		return
	}
	t := theme()
	// 改上一次提交时没有信息也留着按钮：▾ 里才能退出来
	foot := read(func() bool { return app.PanelOf(r).CommitMsg != "" || app.PanelOf(r).Amend })
	inRow, inBox, moreOpen := wui.NewSignal(false), wui.NewSignal(false), wui.NewSignal(false)
	wui.Column().Style(s.Padding(2, 8, 6, 22)).OnHover(inRow.Set).Children(func() { // 左边对着下面分组标题的箭头
		box := wui.Column()
		// 平时贴着背景，半透明的底、淡边。指针在这一行时列表铺了悬停底色，半透明会透出来发灰，换实底；有键盘时也是实底
		box.Style(s.Radius(commitRadius), s.BorderWidth(1), s.Background(func() s.Color {
			if inRow.Get() || box.FocusWithin() {
				return t.Surface
			}
			return t.Surface.Alpha(0.6)
		}), s.BorderColor(func() s.Color {
			if box.FocusWithin() {
				return t.Accent.Alpha(0.6)
			}
			return t.Border.Alpha(0.45)
		})).OnHover(inBox.Set).Children(func() {
			wui.Row().Style(s.Align(s.Center)).Children(func() {
				input()
				// 菜单开着时鼠标离开输入框也不收起按钮
				wui.Show(func() bool { return !foot.Get() && (inBox.Get() || moreOpen.Get()) }, func() { commitMore(actGit, actOps, actApp, r, moreOpen) })
			})
			wui.Show(foot, func() { commitFoot(actGit, actOps, actApp, r) })
		})
	})
}

// commitMore 是没写信息时指针移上来出的小 ▾；open 是菜单开着没有。
func commitMore(actGit app.GitMod, actOps app.OpsMod, actApp useRepoActs, r *app.Repo, open *wui.Signal[bool]) {
	label := i18n.T("更多提交操作")
	b := wui.ButtonBase().Style(toolStyle(false), s.Width(rowToolSize), s.Height(rowToolSize), s.Margin(0, commitInset, 0, 0)).Label(label).Children(func() {
		wui.Icon(iconChevron).Style(s.FontSize(iconInline))
	})
	tooltip(b, label)
	h := hook()
	b.PopoverMenuButton(func(m *wui.Menu) { commitBoxMenu(actGit, actOps, actApp, &wuiMenu{m: m, h: h}, r) }, wui.PopoverMenuButtonOptions{Open: open})
}

// vsCommitRow 是 VS Code 风格的提交框，照源代码管理视图：上面一个白底细边的输入框（input.background / input.border，
// 和标题栏的快速打开一样的框），下面一个满宽的“✓ 提交”主按钮（button.background 是强调色），右边分出 ▾。
// 按钮一直在：不能提交时画灰，没写信息时点它把键盘给输入框（VS Code 是弹框要信息）。按钮上的字同 commitLabel，
// 和平常不一样的地方（修改提交、合并、在跑）写在按钮下面一行。
func vsCommitRow(actApp useRepoActs, actGit app.GitMod, actOps app.OpsMod, r *app.Repo, input func()) {
	t := theme()
	wui.Column().Style(s.Padding(2, 8, 6, 22), s.Gap(6)).Children(func() {
		box := wui.Column()
		box.Style(s.Radius(ctlRadius), s.Background(pick(t, s.Hex("#ffffff"), s.Hex("#191a1b"))), s.BorderWidth(1), s.BorderColor(func() s.Color {
			if box.FocusWithin() {
				return t.Accent
			}
			return pick(t, s.Hex("#d8d8d8").Alpha(0xaa/255.0), s.Hex("#333536"))
		})).Children(input)
		commitSplitButton(actGit, actOps, actApp, r, true)
		hint := read(func() string {
			if hint := commitHint(r); hint != app.CommitWhy(r) {
				return hint
			}
			return ""
		})
		wui.Show(func() bool { return hint.Get() != "" }, func() {
			wui.Text(hint).Style(s.FontSize(sideSub), s.TextColor(t.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
		})
	})
}

// commitSplitButton 是提交框的分裂按钮：左半提交、右半 ▾（commitBoxMenu）。fullWidth 为真时是 VS Code 风格满宽带字按钮，
// 为假时是 Grove 风格框底紧凑的纸飞机按钮；不能提交时画灰，▾ 一直能开。
func commitSplitButton(actGit app.GitMod, actOps app.OpsMod, actApp useRepoActs, r *app.Repo, fullWidth bool) {
	why := read(func() string { return app.CommitWhy(r) })
	half := s.Dynamic(func() s.Attr { return splitStyle(why.Get() != "") })
	h, rad, moreW := float32(commitBtnH), float32(commitBtnR), float32(commitBtnH-2)
	if fullWidth {
		h, rad, moreW = vsCommitBtnH, ctlRadius, vsCommitBtnH
	}
	wui.Row().Style(s.Height(h), s.Gap(1), s.NoShrink(!fullWidth)).Children(func() {
		commitButton(actGit, actApp, r, why, fullWidth).Style(half, s.Height(h), s.Padding(0, 10), s.Radius(rad, 0, 0, rad))
		more := i18n.T("更多提交操作")
		m := wui.ButtonBase().Style(half, s.Width(moreW), s.Height(h), s.NoShrink(true), s.Radius(0, rad, rad, 0)).Label(more).Children(func() {
			wui.Icon(iconChevron).Style(s.FontSize(iconInline))
		})
		tooltip(m, more)
		menuButton(m, func(mn menu) { commitBoxMenu(actGit, actOps, actApp, mn, r) })
	})
}

// commitButton 是分裂按钮的左半：名字写清楚点了会提交什么，提示里是 git 命令和快捷键，不能提交时（why）写原因。
func commitButton(actGit app.GitMod, actApp useRepoActs, r *app.Repo, why *wui.Memo[string], fullWidth bool) wui.Element {
	label := read(func() string { return commitLabel(r) })
	b := wui.ButtonBase().Label(label).OnClick(func() {
		switch {
		case app.CommitWhy(r) == "":
			actApp.UseRepo(r)
			actGit.Commit(r)
		case fullWidth && strings.TrimSpace(app.PanelOf(r).CommitMsg) == "" && !app.Committing(r):
			actGit.OpenCommit(r)
		}
	}).Children(func() {
		if !fullWidth {
			wui.Icon(iconSend).Style(s.FontSize(iconRow))
			return
		}
		wui.Icon(iconTick).Style(s.FontSize(iconRow))
		wui.Text(label).Style(s.FontSize(bodyFont), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Margin(0, 0, textNudge, 0))
	})
	if fullWidth {
		b.Style(s.Grow(1), s.MinWidth(0), s.Gap(6))
	}
	return tooltip(b, read(func() string {
		tip := "git commit"
		switch {
		case app.PanelOf(r).Amend:
			tip = "git commit --amend"
		case app.CommitsAll(r):
			tip = "git add -A && git commit"
		}
		return withWhy(label.Get(), why.Get()) + "\n" + app.Tip(tip, "commit")
	}))
}

// splitStyle 是分裂按钮一半的底色和字色（同 dlgButton 的主按钮）；off 时是灰的。
func splitStyle(off bool) s.Attr {
	t := theme()
	base := s.Of(s.Cursor(s.CursorPointer), s.Align(s.Center), s.Justify(s.Center))
	if off {
		return s.Of(base, s.Background(toolFill(t, 0.08)), s.TextColor(t.TextMuted))
	}
	return s.Of(base, s.Background(t.Accent), s.TextColor(t.AccentText), s.Hover(s.Background(t.AccentHover)), s.Pressed(s.Background(t.AccentPressed)))
}

// commitIdle 是收着的提交框：只是看着像输入框（和 commitInput 一样的字号、留白），点了才换成真的。
func commitIdle(actGit app.GitMod, actOps app.OpsMod, actApp useRepoActs, r *app.Repo) {
	b := wui.Row().Style(s.Grow(1), s.MinWidth(0), s.Padding(commitPadY, commitPadX), s.Cursor(s.CursorText)).
		Label(i18n.Tf("提交 %s 的改动…", r.Name)).Tooltip(i18n.T("写提交信息；没有已暂存的文件时提交全部改动")).
		OnClick(func() { actGit.OpenCommit(r) }).Children(func() {
		wui.Text(commitPlaceholder()).Style(s.FontSize(sideFont()), s.TextColor(theme().TextMuted.Alpha(0.7)), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
	})
	ctxMenu(b, func(m menu) { commitBoxMenu(actGit, actOps, actApp, m, r) })
}

// commitPlaceholder 是提交框没写字时的灰字。
func commitPlaceholder() string {
	if k := app.Find("commit").Keys(); k != "" {
		return i18n.Tf("提交信息（%s）", k)
	}
	return i18n.T("提交信息")
}

// commitInput 是展开的提交框里的输入：没有自己的边，边是外面的框。
func commitInput(update func(func()), actGit app.GitMod, actWin app.WinMod, actApp useRepoActs, r *app.Repo) {
	text := bound(func() *string { return actGit.CommitMsgInput(r) }, nil)
	// TextArea 默认至少 80 高，Base 没有这一条，从一行起、随内容长到四行。
	ta := wui.TextAreaBase(text).Lines(1, 4).Placeholder(commitPlaceholder()).OnTextKey(func(k wui.TextKey) bool { return commitKey(update, actGit, r, k) })
	ta.Label(i18n.T("提交信息")).Style(s.Grow(1), s.MinWidth(0), s.Padding(commitPadY, commitPadX), s.FontSize(sideFont()), s.TextColor(theme().Text)).
		OnFocus(act1(func(in bool) {
			if in {
				actApp.UseRepo(r)
			}
		}))
	takeFocus(ta.Element, func() bool { return actWin.TakeFocusOn(app.FocusReq{To: app.FocusCommit, Repo: r}) })
}

// commitKey 是提交信息框里自己管的键：↑ ↓ 翻以前写过的，⌘↩ 提交，空着按 Esc 收起。
func commitKey(update func(func()), actGit app.GitMod, r *app.Repo, k wui.TextKey) bool {
	switch {
	case (k.Key == wui.KeyUp || k.Key == wui.KeyDown) && k.Mods == 0:
		dir := 1
		if k.Key == wui.KeyDown {
			dir = -1
		}
		msg, ok := actGit.StepCommitMsg(r, k.Text(), dir)
		if ok {
			k.SetText(msg)
		}
		return ok
	case keyIs(k.Key, 0, k.Mods, app.Find("commit")):
		msg := k.Text()
		update(func() {
			actGit.SetCommitMsg(r, msg)
			actGit.Commit(r)
		})
		return true
	case k.Key == wui.KeyEscape && k.Mods == 0 && k.Text() == "":
		update(func() { actGit.CloseCommitBox(r) })
		return true
	}
	return false
}

// commitLabel 是提交按钮上的字：写清楚点了会提交什么。
func commitLabel(r *app.Repo) string {
	st := r.Status
	switch {
	case app.PanelOf(r).Amend:
		return i18n.T("修改提交")
	case st.Staged > 0:
		return i18n.Tn("提交 %d 个文件", st.Staged)
	case app.MergeReady(r) || !app.CommitsAll(r):
		return i18n.T("提交")
	case st.Count == 1:
		return i18n.Tn("提交 %d 个文件", 1)
	}
	return i18n.Tf("提交全部 %s 个文件", strconv.Itoa(st.Count))
}

// commitHint 是按钮左边的一句话：这次提交和平常不一样的地方，或者为什么现在点不了。
func commitHint(r *app.Repo) string {
	switch {
	case r.Ops.Busy != "":
		return r.Ops.Busy + "…"
	case app.PanelOf(r).Amend && r.Status.Staged == 0:
		return i18n.T("只改上一次提交的信息")
	case app.PanelOf(r).Amend:
		return i18n.Tf("已暂存的 %s 个文件并进上一次提交", strconv.Itoa(r.Status.Staged))
	case app.MergeReady(r) && r.Status.Staged == 0:
		return i18n.T("冲突都解决了：提交这次合并")
	}
	return app.CommitWhy(r)
}

// commitFoot 是框底下那一条：左边 commitHint，右边是提交分裂按钮（commitSplitButton）。
func commitFoot(actGit app.GitMod, actOps app.OpsMod, actApp useRepoActs, r *app.Repo) {
	wui.Row().Style(s.Padding(0, commitInset, commitInset, commitPadX), s.Gap(6), s.Align(s.Center)).Children(func() {
		wui.Text(read(func() string { return commitHint(r) })).Style(s.FontSize(sideSub), s.TextColor(theme().TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
		wui.Spacer().Style(s.Grow(1))
		commitSplitButton(actGit, actOps, actApp, r, false)
	})
}

// commitBoxMenu 是提交框 ▾ 的菜单，框的右键也是它。
func commitBoxMenu(actGit app.GitMod, actOps app.OpsMod, actApp useRepoActs, m menu, r *app.Repo) {
	whyItem(m, i18n.T("提交并推送"), app.CommitPushWhy(r)).Do(func() {
		actApp.UseRepo(r)
		actGit.CommitPush(r)
	})
	if r.Extra.Head != "" {
		m.Separator()
		lastCommitItems(actGit.SetAmend, actGit.ShowCommit, actOps.UndoCommit, m, r)
	}
}
