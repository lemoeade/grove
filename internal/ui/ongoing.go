package ui

import (
	"path"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 合并 / 变基停在一半时的界面：Git 栏里仓库段头下面的横幅（ongoingRow），和它的那几个按钮（stopButtons）；
// 交互式变基的标签上面那一条（rebase.go 的 rebaseBar）用的是同一套按钮。停在哪、现在该做哪一步在 app/ongoing.go。

// ongoingRow 是段头下面的进行中横幅：停在哪一步、还有没有冲突，继续 / 跳过 / 中止。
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
		acts := wui.Row().Style(s.Gap(stopGap), s.Padding(2, 0, 0, indent), s.Align(s.Center))
		size := acts.Size()
		acts.Children(func() {
			stopButtons{ops: p.ops, git: p.git, r: r}.build(func() float32 { return size.Get().Width - indent })
		})
	})
}

// stopGap 是这一排按钮的间隔。
const stopGap = 6

// stopButtons 是停下来的操作的几个按钮：现在该做的一步、写提交信息、跳过、中止。横幅和变基标签上的条各有一份，
// 做的事一样；现在该做的那一步只有一处是黑的（app.PrimaryStep）。
type stopButtons struct {
	ops app.OpsMod
	git app.GitMod
	r   *app.Repo
	tab *docs.Doc // 在哪个标签上，nil 是横幅
}

// build 建这一排，avail 是留给它的宽度：始终一行，放不下的收进"更多"，现在该做的一步总在外面。
func (b stopButtons) build(avail func() float32) {
	r := b.r
	remake(func() git.Ongoing { return r.Extra.Ongoing }, func(op git.Ongoing) {
		if op == git.NoOp { // 刚结束，这一行马上就没了
			return
		}
		b.step(op)
		wordsOf := func(label string) func() float32 { return func() float32 { return bannerButtonW(label) } }
		write, skip, abort := i18n.T("写提交信息…"), i18n.T("跳过"), i18n.T("中止")
		items := []barItem{{
			// 提交框这期间收着（app.CommitShown），要自己写信息、要把一个提交拆成几个时从这里打开
			show: func() bool {
				return r.Status.Conflicts == 0 && !app.CommitShown(r) && (op == git.Merging || r.Status.Count > 0)
			},
			width: wordsOf(write), fold: 3,
			draw: func() {
				bannerButton(write, i18n.T("打开提交框，自己写这次提交的信息"), nil, false, func() { b.git.OpenCommit(r) })
			},
			item: func(m menu) { m.Item(write).Do(func() { b.git.OpenCommit(r) }) },
		}}
		if args := op.SkipArgs(); args != nil {
			items = append(items, barItem{
				show:  func() bool { return !app.OngoingEmpty(r) }, // 没剩下改动时跳过就是该做的一步
				width: wordsOf(skip), fold: 2,
				draw: func() {
					bannerButton(skip, i18n.Tf("跳过停在的这个提交（git %s，会先问）", strings.Join(args, " ")), nil, false, func() { b.ops.SkipOngoing(r) })
				},
				item: func(m menu) { skipItem(m, b.ops, r) },
			})
		}
		items = append(items, barItem{
			width: wordsOf(abort), fold: 1,
			draw: func() {
				bannerButton(abort, i18n.Tf("%s（git %s，会先问）", op.AbortLabel(), strings.Join(op.AbortArgs(), " ")), nil, false, func() { b.ops.AbortOngoing(r) })
			},
			item: func(m menu) { abortItem(m, b.ops, r) },
		})
		barItems(func() float32 {
			if w := avail(); w > 0 {
				return max(1, w-bannerButtonW(b.look(op).label)-stopGap)
			}
			return 0
		}, stopGap, items)
	})
}

// skipItem、abortItem 是菜单里的“跳过这个提交…”“中止变基…”：丢掉没提交的结果，都会先问，都是红的。
func skipItem(m menu, ops app.OpsMod, r *app.Repo) {
	m.Item(r.Extra.Ongoing.SkipLabel() + "…").Danger().Do(func() { ops.SkipOngoing(r) })
}

func abortItem(m menu, ops app.OpsMod, r *app.Repo) {
	m.Item(r.Extra.Ongoing.AbortLabel() + "…").Danger().Do(func() { ops.AbortOngoing(r) })
}

// look 是现在该做的一步写什么（app.OngoingStep）。
func (b stopButtons) look(op git.Ongoing) bannerLook {
	l := bannerLook{primary: b.ops.PrimaryStep(b.r, b.tab)}
	switch st := b.ops.OngoingStep(b.r, b.tab); st.Kind {
	case app.StepOpen:
		l.label, l.tip = i18n.Tf("打开 %s", path.Base(st.Path)), i18n.Tf("在编辑器里打开 %s，光标放到第一处冲突", st.Path)
	case app.StepNext:
		l.label, l.tip = i18n.T("下一处冲突"), app.KeyText("merge.next")
	case app.StepResolve:
		l.label, l.tip = i18n.T("标记为已解决"), i18n.Tf("保存 %s 并 git add", st.Path)
	case app.StepKeep:
		l.label, l.tip = i18n.T("保留"), i18n.Tf("留下 %s，算解决了；要删掉它，用标签上面那一条", st.Path)
	case app.StepSkip:
		l.label, l.tip = i18n.T("跳过"), i18n.Tf("git %s：没剩下改动，没什么可丢", strings.Join(op.SkipArgs(), " "))
	default:
		l.label, l.tip = op.ContinueLabel(), i18n.Tf("git %s，用原来的提交信息", strings.Join(op.ContinueArgs(), " "))
	}
	return l
}

// step 是写着现在该做的一步的按钮：打开冲突的文件、去下一处冲突、标记为已解决、继续、跳过。
func (b stopButtons) step(op git.Ongoing) {
	r := b.r
	again := false
	liveBannerButton(func() bannerLook { return b.look(op) }, func() {
		// 双击的第二下落在刚换上的下一步上：会写仓库的不能这样做掉。只算这一下：之后按键盘的不是双击
		second := again
		again = false
		if st := b.ops.OngoingStep(r, b.tab); !second || st.Kind == app.StepOpen || st.Kind == app.StepNext {
			b.ops.DoOngoingStep(r, st)
		}
	}).OnPointer(func(ev wui.PointerEvent) {
		if ev.Kind == wui.PointerPress {
			again = ev.Clicks > 1
		}
	})
}
