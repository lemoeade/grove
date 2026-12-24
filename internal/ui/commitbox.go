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

// 提交框的尺寸：框里的字到边的留白，“✓ 提交”按钮的高（照 VS Code 的源代码管理）。
const (
	commitPadY = 6
	commitPadX = 10
	commitBtnH = ctlHeight

	commitBtnPad = 12 // 提交按钮左右的留白，和勾到字的空
	commitBtnGap = 6
)

// commitRow 是仓库段里的提交框（工作树组头下面、改动分组上面），照 VS Code 的源代码管理视图：上面一个白底细边的输入框
// （input.background / input.border，和标题栏的快速打开一样的框；平时一行，写了信息长到四行），下面一个满宽的“✓ 提交”主按钮
// （button.background 是强调色），右边分出 ▾：提交并推送、修改上一次提交、撤销上次提交（commitBoxMenu）。
// 按钮一直在：不能提交时画灰，没写信息时点它把键盘给输入框（VS Code 是弹框要信息）。按钮上的字写着点了会怎样（commitLabel），
// 和平常不一样的地方（修改提交、合并，只有一个仓库时还有在跑的命令）写在按钮下面一行（commitHint）。
// ⌘↩ 和按钮一样；信息空着按 Esc 收起来，空着按 ↑ 翻以前写过的。
func (p *gitPanel) commitRow(r *app.Repo) {
	t := theme()
	wui.Column().Style(s.Padding(2, sidePadR, 6, 0), s.Dynamic(func() s.Attr { // 只有一个仓库时两边一样宽，几个时对着段头上的仓库名
		if p.one.Get() {
			return s.PaddingLeft(sidePadR)
		}
		return s.PaddingLeft(sideRowX)
	}), s.Gap(6)).Children(func() {
		box := wui.Column()
		box.Style(s.Radius(ctlRadius), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(func() s.Color {
			if box.FocusWithin() {
				return accentInk(t)
			}
			return fieldLine(t)
		})).Children(func() {
			shown := read(func() bool { return app.CommitShown(r) })
			var text, idle wui.Element
			h := hook()
			// 提交完、按 Esc 收起来时键盘在输入框里：给收着的那一行（回车再展开），不然焦点跟着输入框没了
			wui.Watch(shown.Get, func(on, _ bool) {
				if !on && text.Focused() {
					h.c.Post(func() { idle.Focus() })
				}
			})
			wui.Show(shown, func() { text = p.commitInput(r) }, func() { idle = p.commitIdle(r) })
		})
		p.commitSplitButton(r)
		hint := read(func() string {
			if r.Ops.Busy != "" && p.one.Get() { // 几个仓库时写在段头上（queueButton）
				return r.Ops.Busy + "…"
			}
			return commitHint(r)
		})
		wui.Show(func() bool { return hint.Get() != "" }, func() {
			wui.Text(hint).Style(s.FontSize(noteFont), s.TextColor(t.TextMuted), oneLine())
		})
	})
}

// commitSplitButton 是提交框的分裂按钮：左半提交、右半 ▾（commitBoxMenu）；不能提交时画灰，▾ 一直能开。
func (p *gitPanel) commitSplitButton(r *app.Repo) {
	why := read(func() string { return app.CommitWhy(r) })
	off := func() bool { return why.Get() != "" }
	half := s.Dynamic(func() s.Attr { return splitStyle(off()) })
	wui.Row().Style(s.Height(commitBtnH), s.Gap(hairline), s.Radius(ctlRadius), s.Dynamic(func() s.Attr {
		if off() { // 灰的时候底和那一圈线画在外面，两半是一整块（同 buttonOff）
			return s.Of(s.Background(gray(theme(), grayRow)), innerRing(lineColor(theme()), 1))
		}
		return s.Attr{}
	})).Children(func() {
		p.commitButton(r, why).Style(half, s.Height(commitBtnH), s.Padding(0, commitBtnPad), s.Radius(ctlRadius, 0, 0, ctlRadius))
		more := i18n.T("更多提交操作")
		m := wui.ButtonBase().Style(half, s.Width(commitBtnH), s.Height(commitBtnH), s.NoShrink(true), s.Radius(0, ctlRadius, ctlRadius, 0), s.Dynamic(func() s.Attr {
			if off() { // ▾ 一直能开：字色不淡，悬停有底
				return s.Of(s.TextColor(theme().TextMuted), s.Cursor(s.CursorPointer), s.Hover(s.Background(gray(theme(), grayHover))))
			}
			return s.Attr{}
		})).Label(more).Children(func() {
			wui.Icon(iconChevron).Style(s.FontSize(iconInline))
		})
		tooltip(m, more)
		menuButton(m, func(mn menu) { p.commitBoxMenu(mn, r) })
	})
}

// commitButton 是分裂按钮的左半：名字写清楚点了会提交什么，提示里是 git 命令和快捷键，不能提交时（why）写原因。
func (p *gitPanel) commitButton(r *app.Repo, why *wui.Memo[string]) wui.Element {
	label := read(func() string { return commitLabel(r) })
	b := wui.ButtonBase()
	shown := read(func() string { // 放不下时写短的；按钮的宽和字没有关系（Grow）
		long, room := label.Get(), b.Size().Get().Width-2*commitBtnPad-iconRow-commitBtnGap
		if room <= 0 || wui.ShapeText(long, s.FontSize(bodyFont), 0).Width <= room {
			return long
		}
		return commitShort(r)
	})
	b.Label(label).Style(s.Grow(1), s.MinWidth(0), s.Gap(commitBtnGap)).OnClick(func() {
		switch {
		case app.CommitWhy(r) == "":
			p.app.UseRepo(r)
			p.git.Commit(r)
		case strings.TrimSpace(app.PanelOf(r).CommitMsg) == "" && !app.Committing(r):
			p.git.OpenCommit(r)
		}
	}).Children(func() {
		wui.Icon(iconTick).Style(s.FontSize(iconRow))
		wui.Text(shown).Style(s.FontSize(bodyFont), oneLine(), s.Margin(0, 0, textNudge, 0))
	})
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

// splitStyle 是分裂按钮一半的底色和字色（主按钮的 primaryFace）；off 时是淡字，底由外面那一整块画。
func splitStyle(off bool) s.Attr {
	t := theme()
	box := s.Of(s.Align(s.Center), s.Justify(s.Center))
	if off {
		return s.Of(box, s.Cursor(s.CursorDefault), s.TextColor(faintInk(t)))
	}
	base, hover, press, fg := primaryFace(t)
	return s.Of(box, s.Cursor(s.CursorPointer), s.Background(base), s.TextColor(fg), s.Hover(s.Background(hover)), s.Pressed(s.Background(press)))
}

// commitIdle 是收着的提交框：只是看着像输入框（和 commitInput 一样的字号、留白），点了才换成真的。
func (p *gitPanel) commitIdle(r *app.Repo) wui.Element {
	b := wui.Row().Style(s.Grow(1), s.MinWidth(0), s.Padding(commitPadY, commitPadX), s.Cursor(s.CursorText)).
		Label(i18n.Tf("提交 %s 的改动…", r.Name)).Tooltip(i18n.T("写提交信息；没有已暂存的文件时提交全部改动")).
		OnClick(func() { p.git.OpenCommit(r) }).Children(func() {
		wui.Text(commitPlaceholder()).Style(s.FontSize(bodyFont), s.TextColor(faintInk(theme())), oneLine())
	})
	ctxMenu(b, func(m menu) { p.commitBoxMenu(m, r) })
	return b
}

// commitPlaceholder 是提交框没写字时的灰字。
func commitPlaceholder() string {
	if k := app.Find("commit").Keys(); k != "" {
		return i18n.Tf("提交信息（%s）", k)
	}
	return i18n.T("提交信息")
}

// commitInput 是展开的提交框里的输入：没有自己的边，边是外面的框。点它就把当前仓库切过来，照按下算、不照拿到键盘算：
// 命令面板、对话框关了，换了主题整个窗口重建，键盘都会自己回到这里，那时用户可能已经 ⌘1–9 跳到别的仓库了。
func (p *gitPanel) commitInput(r *app.Repo) wui.Element {
	text := bound(func() *string { return p.git.CommitMsgInput(r) }, nil)
	// TextArea 默认至少 80 高，Base 没有这一条，从一行起、随内容长到四行。
	ta := wui.TextAreaBase(text).Lines(1, 4).Placeholder(commitPlaceholder()).OnTextKey(func(k wui.TextKey) bool { return p.commitKey(r, k) })
	ta.Label(i18n.T("提交信息")).Style(s.Grow(1), s.MinWidth(0), s.Padding(commitPadY, commitPadX), s.FontSize(bodyFont), s.TextColor(theme().Text), s.PlaceholderColor(faintInk(theme()))).
		OnPressInside(act(func() { p.app.UseRepo(r) }))
	return takeFocus(ta.Element, func() bool { return p.focus.TakeFocusOn(app.FocusReq{To: app.FocusCommit, Repo: r}) })
}

// commitKey 是提交信息框里自己管的键：↑ ↓ 翻以前写过的，⌘↩ 提交，空着按 Esc 收起。
func (p *gitPanel) commitKey(r *app.Repo, k wui.TextKey) bool {
	switch {
	case (k.Key == wui.KeyUp || k.Key == wui.KeyDown) && k.Mods == 0:
		dir := 1
		if k.Key == wui.KeyDown {
			dir = -1
		}
		msg, ok := p.git.StepCommitMsg(r, k.Text(), dir)
		if ok {
			k.SetText(msg)
		}
		return ok
	case keyIs(k.Key, 0, k.Mods, app.Find("commit")):
		msg := k.Text()
		p.win.Update(func() {
			p.git.SetCommitMsg(r, msg)
			p.git.Commit(r)
		})
		return true
	case k.Key == wui.KeyEscape && k.Mods == 0 && k.Text() == "":
		p.win.Update(func() { p.git.CloseCommitBox(r) })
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

// commitShort 是窄侧栏里的 commitLabel：有个数的只留个数，整句在提示里。
func commitShort(r *app.Repo) string {
	st := r.Status
	switch {
	case app.PanelOf(r).Amend:
		return i18n.T("修改提交")
	case st.Staged > 0:
		return i18n.Tf("提交 %d 个", st.Staged)
	case app.MergeReady(r) || !app.CommitsAll(r):
		return i18n.T("提交")
	}
	return i18n.Tf("提交 %d 个", st.Count)
}

// commitHint 是按钮下面的一句话：这次提交和平常不一样的地方；平常是空的（现在为什么点不了写在按钮的提示里）。
func commitHint(r *app.Repo) string {
	switch {
	case app.PanelOf(r).Amend && r.Status.Staged == 0:
		return i18n.T("只改上一次提交的信息")
	case app.PanelOf(r).Amend:
		return i18n.Tf("已暂存的 %s 个文件并进上一次提交", strconv.Itoa(r.Status.Staged))
	case app.MergeReady(r) && r.Status.Staged == 0:
		return i18n.T("冲突都解决了：提交这次合并")
	}
	return ""
}

// commitBoxMenu 是提交框 ▾ 的菜单，框的右键也是它。
func (p *gitPanel) commitBoxMenu(m menu, r *app.Repo) {
	cmdItem(m, "git.commitPush", app.CommitPushWhy(r)).Do(func() {
		p.app.UseRepo(r)
		p.git.CommitPush(r)
	})
	if r.Extra.Head != "" {
		m.Separator()
		p.menus.lastCommitItems(m, r)
	}
}
