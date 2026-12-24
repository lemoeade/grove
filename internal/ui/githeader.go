package ui

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是 Git 栏里一个仓库的段头。它下面合并 / 变基停在一半时的横幅在 ongoing.go。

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
		h.sync = st.canPull() || st.canPush() || st.canForce()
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
				return s.PaddingRight(max(sidePadR-syncPad, p.lk.room())) // 按钮里的数字到 sidePadR 为止；能滚时按钮让开滚动条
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
		// 琥珀的记号只有一个：停在一半的写停在什么上，没有停着的操作、又收着看不到冲突组的写有冲突；几个写在右边的数里
		type mark struct{ text, tip string }
		remake(func() mark {
			switch h := h.Get(); {
			case h.ongoing != git.NoOp && h.open:
				return mark{h.ongoing.Badge(), i18n.Tf("正在%s：看下面的横幅", h.ongoing.String())}
			case h.ongoing != git.NoOp: // 收着时横幅也收着
				return mark{h.ongoing.Badge(), app.OngoingTitle(r) + "\n" + app.OngoingNote(r)}
			case h.ready && !h.open && r.Status.Conflicts > 0:
				return mark{i18n.T("有冲突"), i18n.Tn("%d 个文件有冲突", r.Status.Conflicts)}
			}
			return mark{}
		}, func(m mark) {
			if m.text != "" {
				alertBlock(m.text).Tooltip(m.tip)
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
		wui.Text(read(r.HeadName)).Style(s.FontSize(noteFont), s.TextColor(t.TextMuted), oneLine())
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

// headStatus 是段头右边的一小块：在读的转圈、出错的"!"、收着时的改动数（一个灰的数，各组几条写在悬停提示里）。
// 干净的什么都不画。
func headStatus(r *app.Repo, open func() bool) {
	type status struct {
		reading, plain bool
		err            string
		n              int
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
			return status{n: st.Count, sum: changeSummary(st)}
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
			pill(strconv.Itoa(st.n), t.TextMuted, nil).Tooltip(st.sum).Label(st.sum)
		}
	})
}
