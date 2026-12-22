package ui

import (
	"path"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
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
	stashes, wt int  // 收着时才写的贮藏、工作树条数（设置里开着才有）
	sync        bool // 有拉取或推送按钮
}

func (p *gitPanel) headOf(r *app.Repo) headState {
	h := headState{plain: r.Plain, ready: r.Loaded && r.Err == nil && !r.Plain, current: r == p.wsp.Current(), open: p.git.GitOpen(r), linked: r.Wt.Linked, ongoing: r.Extra.Ongoing}
	if h.ready {
		st := syncOf(p.win.Settings(), r)
		h.sync = st.canPull() || st.canPush()
	}
	if !h.open {
		if p.win.Settings().ShowStashes {
			h.stashes = len(r.Extra.Stashes)
		}
		if p.win.Settings().ShowWorktrees {
			h.wt = len(r.Wt.List)
		}
	}
	return h
}

// repoHeader 是一个仓库段的段头（el 是列表的那一行）：箭头、仓库名、分支、（收起时）贮藏条数，右边是收起时的改动数
// （展开时下面的分组标题上就有，不写两遍；干净的什么都不画）、拉取和推送（有东西才有），在读状态或跑 git 操作时转圈。
// 暂存的按钮在分组标题上。点它展开 / 收起并切成当前仓库，右键是仓库菜单。它会贴在列表顶上，要有底色。
func (p *gitPanel) repoHeader(el wui.Element, r *app.Repo) {
	t := theme()
	h := read(func() headState { return p.headOf(r) })
	el.OnClick(func() {
		p.git.ToggleGitRepo(r)
		p.app.UseRepo(r)
	})
	ctxMenu(el, func(m menu) {
		p.menus.repoMenu(m, r, false)
	})
	row := wui.Row().Style(s.Height(stripHeight), s.Padding(0, sidePadR, 0, sideArrowX), s.Gap(treeGap), s.Align(s.Center), s.Cursor(s.CursorPointer), // 箭头和文件树的仓库行对齐
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(lineColor(t)), s.Background(sideBg(t)), // 贴在顶上时底要不透明，挡住滚上来的行
		s.Dynamic(func() s.Attr {
			if h.Get().sync {
				return s.PaddingRight(sidePadR - syncPad) // 按钮里的数字到 sidePadR 为止
			}
			return s.PaddingRight(sidePadR)
		}))
	row.Children(func() {
		wui.Show(func() bool { return h.Get().plain }, func() {
			wui.Box().Style(s.Width(16), s.NoShrink(true))
		}, func() {
			chevron(iconRow, func() bool { return p.git.GitOpen(r) }, r.Name, s.TextColor(t.TextMuted), func() { p.git.ToggleGitRepo(r) })
		})
		wui.Text(r.Name).Style(s.FontSize(bodyFont), s.FontWeight(600), oneLine(), s.Shrink(1), s.TextColor(func() s.Color {
			switch h := h.Get(); {
			case h.plain:
				return t.TextMuted
			case !h.current:
				return t.TextMuted
			}
			return t.Text
		}))
		wui.Show(func() bool { return h.Get().ready }, func() { p.headBranch(r) })
		wui.Show(func() bool { return h.Get().linked }, func() { linkedTag(r, nil) })
		wui.DynamicOn(func() git.Ongoing { return h.Get().ongoing }, func(op git.Ongoing) {
			if op != git.NoOp {
				alertBlock(op.Badge()).Tooltip(i18n.Tf("正在%s：看下面的横幅", op.String()))
			}
		})
		headCount(iconArchive, "%s 条贮藏", func() int { return h.Get().stashes })
		headCount(iconWorktree, "%s 个工作树", func() int { return h.Get().wt })
		wui.Spacer()
		when(func() bool { return repoBusy(r) }, func() { queueButton(p.wsp.NetView(), p.ops, r) }, func() { headStatus(r, func() bool { return h.Get().open }) })
		wui.Show(func() bool { return h.Get().ready }, func() {
			syncPair(p.win.Settings(), p.ops, r, midToolSize, true, func() { p.app.UseRepo(r) })
		})
	})
}

// repoBusy 是 r 有 git 写命令在跑或在排队。
func repoBusy(r *app.Repo) bool { return r.Running() != nil || len(r.Ops.Queue) > 0 }

// headBranch 是段头上的分支名，点开这个仓库的分支菜单（别的仓库就地切，不用先切当前仓库）；点它不折叠段落。
// 段头挤的时候分支先缩到只剩图标（只剩图标也能点），再轮到仓库名。
func (p *gitPanel) headBranch(r *app.Repo) {
	t := theme()
	tip := i18n.Tf("切换 %s 的分支", r.Name)
	b := wui.ButtonBase().Label(tip).Tooltip(tip).Style(s.Gap(4), s.Align(s.Center), s.MinWidth(iconInline), s.Shrink(1000), s.Padding(2, 4), s.Margin(0, -4),
		s.Radius(ctlRadius), s.Cursor(s.CursorPointer), s.Hover(s.Background(gray(t, grayOn)))).Children(func() {
		wui.Icon(iconBranch).Style(s.FontSize(iconInline), s.TextColor(t.TextMuted), s.NoShrink(true))
		wui.Text(read(func() string { return r.Status.Branch })).Style(s.FontSize(noteFont), s.TextColor(t.TextMuted), oneLine())
	})
	menuButton(b, func(m menu) { p.menus.branchMenu(m, r) })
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
			wui.Text(strconv.Itoa(n)).Style(s.FontSize(noteFont), s.TextColor(muted), s.SingleLine(true))
		})
	})
}

// headStatus 是段头右边的一小块：在读的转圈、出错的"!"、收着时有几个冲突（琥珀的实心块）和改动数（一个灰的数，各组几条写在
// 悬停提示里）。干净的什么都不画。
func headStatus(r *app.Repo, open func() bool) {
	type status struct {
		reading, plain bool
		err            string
		n, conflicts   int
		sum            string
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
		case !open():
			return status{n: st.Count, conflicts: st.Conflicts, sum: changeSummary(st)}
		}
		return status{}
	}, func(st status) {
		switch {
		case st.reading:
			spinner(iconRow)
		case st.err != "":
			pill("!", t.Danger, nil).Tooltip(st.err)
		case st.plain:
			wui.Text(i18n.T("不是 Git 仓库")).Style(s.FontSize(noteFont), s.TextColor(t.TextMuted), s.SingleLine(true))
		case st.n > 0:
			if st.conflicts > 0 {
				alertBlock(i18n.Tn("%d 个冲突", st.conflicts)).Tooltip(st.sum)
			}
			pill(strconv.Itoa(st.n), t.TextMuted, nil).Tooltip(st.sum).Label(st.sum)
		}
	})
}

// ongoingRow 是段头下面的进行中横幅：停在哪一步、还有没有冲突，继续 / 跳过 / 放弃（都在 app/ongoing.go）。
// 这一行不能选中；按钮的点击归按钮。
func (p *gitPanel) ongoingRow(r *app.Repo) {
	t := theme()
	const indent = iconRow + 6
	sub := s.Of(s.FontSize(noteFont), s.TextColor(t.TextMuted))
	wui.Column().Style(barLook(barAlert, false), s.PaddingY(6), s.Gap(4), s.Align(s.Stretch), s.BorderWidth(1, 0, 1, 0)).Children(func() {
		wui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			wui.Icon(iconAlert).Style(s.FontSize(iconRow), s.TextColor(barAlert.ink(t)))
			wui.Text(read(func() string { return app.OngoingTitle(r) })).Style(s.FontSize(bodyFont), s.FontWeight(600), oneLine(), s.Grow(1))
		})
		wui.Row().Style(s.Gap(6), s.Wrap(true), s.Padding(0, 0, 0, indent)).Children(func() {
			onto := read(func() string {
				if at := r.Extra.Progress; r.Extra.Ongoing == git.Rebasing && at.Branch != "" && at.Onto != "" {
					return at.Branch + " → " + at.Onto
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
			wui.Row().Style(s.Gap(6), s.Wrap(true), s.Padding(2, 0, 0, indent), s.Align(s.Center)).Children(func() { p.ongoingButtons(r, op) })
		})
	})
}

// ongoingButtons 是横幅上的下一步（stepButton）/ 写提交信息 / 跳过 / 放弃。
func (p *gitPanel) ongoingButtons(r *app.Repo, op git.Ongoing) {
	p.stepButton(r, op)
	// 提交框这期间收着（app.CommitShown），要自己写信息、要把一个提交拆成几个时从这里打开
	when(func() bool {
		return r.Status.Conflicts == 0 && !app.CommitShown(r) && (op == git.Merging || r.Status.Count > 0)
	}, func() {
		bannerButton(i18n.T("写提交信息…"), i18n.T("打开提交框，自己写这次提交的信息"), nil, false, func() { p.git.OpenCommit(r) })
	})
	if args := op.SkipArgs(); args != nil {
		bannerButton(i18n.T("跳过"), i18n.Tf("跳过停在的这个提交（git %s，会先问）", strings.Join(args, " ")), nil, false, func() { p.ops.SkipOngoing(r) })
	}
	bannerButton(i18n.T("放弃"), i18n.Tf("%s（git %s，会先问）", op.AbortLabel(), strings.Join(op.AbortArgs(), " ")), nil, false, func() { p.ops.AbortOngoing(r) })
}

// stepButton 是横幅上的主按钮，写着现在该做的一步（app.OngoingStep）：打开冲突的文件、去下一处冲突、标记为已解决、继续。
// 提交框打开着时框里的提交才是主按钮，它不是强调色。
func (p *gitPanel) stepButton(r *app.Repo, op git.Ongoing) {
	step := read(func() app.OngoingStep { return p.ops.OngoingStep(r) })
	again := false
	liveBannerButton(func() bannerLook {
		l := bannerLook{primary: !app.CommitShown(r)}
		switch st := step.Get(); st.Kind {
		case app.StepOpen:
			l.label, l.tip = i18n.Tf("打开 %s", path.Base(st.Path)), i18n.Tf("在编辑器里打开 %s，光标放到第一处冲突", st.Path)
		case app.StepNext:
			l.label, l.tip = i18n.T("下一处冲突"), app.KeyText("merge.next")
		case app.StepResolve:
			l.label, l.tip = i18n.T("标记为已解决"), i18n.Tf("保存 %s 并 git add", st.Path)
		default:
			l.label, l.tip = op.ContinueLabel(), i18n.Tf("git %s，用原来的提交信息", strings.Join(op.ContinueArgs(), " "))
		}
		return l
	}, func() {
		// 双击的第二下落在刚换上的下一步上：会写仓库的不能这样做掉。只算这一下：之后按键盘的不是双击
		second := again
		again = false
		if st := p.ops.OngoingStep(r); !second || st.Kind == app.StepOpen || st.Kind == app.StepNext {
			p.ops.DoOngoingStep(r, st)
		}
	}).OnPointer(func(ev wui.PointerEvent) {
		if ev.Kind == wui.PointerPress {
			again = ev.Clicks > 1
		}
	})
}
