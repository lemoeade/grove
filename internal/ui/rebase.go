package ui

import (
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是交互式变基向导标签（app/rebase.go 跑它）：每个提交一行，最老的在上面；行上是动作按钮、哈希、标题、
// 推送过的胶囊、上移 / 下移，reword / squash 下面一个信息框。底下一栏是摘要和"重置"、"开始变基"，点不了时原因写在旁边；
// 停下时上面一栏说停在第几步、为什么，按钮和 Git 栏的横幅一样（ongoing.go），行上看得出做到了哪。

// rebaseKeys 是向导列表有键盘时设动作的字母键（和 git 的 todo 里一样的首字母）。
var rebaseKeys = []struct {
	key wui.Key
	x   docs.RebaseAction
}{
	{wui.KeyP, docs.RebasePick}, {wui.KeyR, docs.RebaseReword}, {wui.KeyS, docs.RebaseSquash},
	{wui.KeyF, docs.RebaseFixup}, {wui.KeyD, docs.RebaseDrop}, {wui.KeyE, docs.RebaseEdit},
}

// rebaseKeyNames 是菜单里每个动作后面括的键。
var rebaseKeyNames = [...]string{"P", "R", "S", "F", "D", "E"}

// rebaseContent 是交互式变基向导标签的内容；focused 是它在有键盘的那组。
func rebaseContent(set *workspace.Settings, actEd app.EdMod, actOps app.OpsMod, actGit app.GitMod, actWin app.WinMod, d *docs.Doc, focused func() bool) {
	remake(func() *docs.RebasePlan { return d.Rebase }, func(p *docs.RebasePlan) { // 从历史里重新开一次会换成新的计划
		if p == nil {
			return
		}
		p.Defaults()
		rebaseBar(actEd, actOps, actGit, d, p)
		list := rebaseList(set, actEd, actOps, d, p)
		takeFocus(list, func() bool { return focused() && actWin.TakeFocus(app.FocusEditor) })
		rebaseFooter(actEd, actOps, actWin, d, p)
	})
}

// rebaseRoomy 是一行放得下作者和时间的宽：再窄就不写它们，留给标题。
const rebaseRoomy = 640

// rebaseRows 是列表里各行共用的：计划、现在能不能改、停在哪、放不放得下作者和时间。
type rebaseRows struct {
	ops    app.OpsMod
	p      *docs.RebasePlan
	locked *wui.Memo[bool] // 跑着或停着：改不了
	at     *wui.Memo[int]  // 停在第几步（app.RebaseAt），没停着是 -1
	roomy  *wui.Memo[bool]
}

// rebaseList 是计划的列表：一行一个提交，按哈希认，挪行时信息框和里面的焦点跟着它的提交。停着的时候没有选中的行
// （选中块会盖过"停在这里"），停在的那一行滚进来。
func rebaseList(set *workspace.Settings, actEd app.EdMod, actOps app.OpsMod, d *docs.Doc, p *docs.RebasePlan) wui.Element {
	hash := func(i int) string {
		if i < 0 || i >= len(p.Steps) {
			return ""
		}
		return p.Steps[i].Commit.Hash
	}
	chosen := func() string {
		if p.Stopped {
			return ""
		}
		return hash(p.Sel)
	}
	keys := readList(func() []string {
		out := make([]string, len(p.Steps))
		for i := range out {
			out[i] = hash(i)
		}
		return out
	})
	room := wui.NewSignal(wui.Size{})
	rows := rebaseRows{ops: actOps, p: p,
		locked: read(func() bool { return p.Running || p.Stopped }),
		at: read(func() int {
			if r := actEd.RepoOf(d); r != nil {
				return app.RebaseAt(r, p)
			}
			return -1
		}),
		roomy: wui.NewMemo(func() bool { return room.Get().Width >= rebaseRoomy })}
	_, list := sideList(set, wui.NewScrollState(), keys, func(h string) string { return h }, func(lk *listLook, h string, row wui.ListRow) {
		lk.row(row, func() { rows.row(h, lk.on(row)) })
	})
	wui.Watch(list.Element.Size().Get, func(sz, _ wui.Size) { room.Set(sz) })
	wui.Watch(rows.at.Get, func(at, _ int) {
		if at >= 0 {
			list.ScrollTo(at, 0)
		}
	})
	sel := wui.NewSignal(chosen())
	list.Select(sel).RowLabel(func(h string) string {
		if i := rebaseIndex(p, h); i >= 0 {
			return p.Steps[i].Commit.Subject
		}
		return ""
	})
	list.Label(i18n.T("交互式变基的提交")).Style(s.Padding(4, 6)).OnChange(act(func() {
		if !p.Stopped {
			*p.SelRef() = rebaseIndex(p, sel.Peek())
		}
	}))
	onBeat(func() {
		if h := chosen(); h != sel.Peek() {
			sel.Set(h)
		}
	})
	// 只在列表自己有键盘时：信息框里打字时 P、S 是字
	free := func() bool { return !rows.locked.Peek() }
	listKey(list.Element, wui.Alt, wui.KeyUp, free, func() { actOps.MoveRebaseStep(p, p.Sel, -1) })
	listKey(list.Element, wui.Alt, wui.KeyDown, free, func() { actOps.MoveRebaseStep(p, p.Sel, 1) })
	for _, k := range rebaseKeys {
		listKey(list.Element, 0, k.key, free, func() { actOps.SetRebaseAction(p, p.Sel, k.x) })
	}
	return list.Element
}

// rebaseIndex 是提交 hash 现在排在第几步，不在了是 -1。
func rebaseIndex(p *docs.RebasePlan, hash string) int {
	return slices.IndexFunc(p.Steps, func(st docs.RebaseStep) bool { return st.Commit.Hash == hash })
}

// rebaseStep 是一步里会变的：排在第几（从 0 起）、是不是最后一步、做什么。
type rebaseStep struct {
	i    int
	last bool
	x    docs.RebaseAction
}

// rebaseNumW 是一行前面序号的宽，下面的信息框让开它。
const rebaseNumW = 20

// row 是计划里的一步：提交 hash 那一行。停着的时候做完的几行打勾、变淡，停在的那行写"停在这里"。
func (l rebaseRows) row(hash string, on func() bool) {
	p := l.p
	at := rebaseIndex(p, hash)
	if at < 0 {
		return
	}
	cm, pushed := p.Steps[at].Commit, p.Steps[at].Pushed
	st := read(func() rebaseStep {
		i := rebaseIndex(p, hash)
		if i < 0 {
			return rebaseStep{} // 计划刚换，这一行马上就没了
		}
		return rebaseStep{i, i == len(p.Steps)-1, p.Steps[i].Action}
	})
	done := func() bool { return st.Get().i < l.at.Get() }
	here := func() bool { return st.Get().i == l.at.Get() }
	small := s.Of(s.FontSize(capFont), mutedText(on), s.SingleLine(true))
	wui.Column().Style(s.Padding(4, 6, 4, 8), s.Gap(4)).Children(func() {
		wui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			wui.Row().Style(s.Width(rebaseNumW), s.NoShrink(true)).Children(func() {
				wui.Show(done, func() {
					wui.Icon(iconTick).Label(i18n.T("做完了")).Style(s.FontSize(iconInline), mutedText(on))
				}, func() {
					wui.Text(func() string { return strconv.Itoa(st.Get().i + 1) }).Style(s.Font(mono()), s.FontSize(capFont), mutedText(on))
				})
			})
			l.action(hash, st)
			wui.Text(cm.Short).Style(s.Font(mono()), s.FontSize(capFont), onAccentText(on, theme().TextMuted), s.SingleLine(true), s.NoShrink(true))
			wui.Text(cm.Subject).Style(s.FontSize(bodyFont), s.FontWeight(500), oneLine(), s.Grow(1), s.Dynamic(func() s.Attr {
				switch {
				case st.Get().x == docs.RebaseDrop:
					return s.Of(s.Strikethrough(true), mutedText(on))
				case done():
					return mutedText(on)
				}
				return s.Attr{}
			}))
			wui.Show(here, func() { alertBlock(i18n.T("停在这里")) })
			if pushed {
				pill(i18n.T("已推送"), theme().TextMuted, on).Tooltip(i18n.T("已经推送到远程：改写以后要强制推送"))
			}
			wui.Show(l.roomy.Get, func() {
				wui.Text(cm.Author).Style(small, s.Ellipsis("…"), s.MaxWidth(120))
				wui.Text(read(func() string { return agoNow(cm.Date) })).Style(small, s.NoShrink(true)).Tooltip(cm.Date.Local().Format("2006-01-02 15:04"))
			})
			when(func() bool { return !p.Stopped }, func() { // 停着的时候挪不了
				move := func(ic *wui.SVG, label, tip string, by int, off func() bool) {
					squareButton(ic, func() string { return i18n.Tf(label, st.Get().i+1) }, tip, rowToolSize, iconRow,
						func() bool { return l.locked.Get() || off() }, func() { l.ops.MoveRebaseStep(p, rebaseIndex(p, hash), by) })
				}
				move(iconChevronUp, "把第 %d 行上移", i18n.T("上移一行（⌥↑）"), -1, func() bool { return st.Get().i == 0 })
				move(iconChevron, "把第 %d 行下移", i18n.T("下移一行（⌥↓）"), 1, func() bool { return st.Get().last })
			})
		})
		type under struct {
			x      docs.RebaseAction
			passed bool // 停下来过了，或正停在这里
		}
		wui.DynamicOn(func() under { return under{st.Get().x, done() || here()} }, func(u under) {
			switch {
			case u.x.HasMsg():
				l.message(hash, u.x, st)
			case u.x == docs.RebaseEdit && !u.passed:
				wui.Text(i18n.T("会停在这里等你改，改完再继续")).Style(s.FontSize(capFont), mutedText(on), s.Margin(0, 0, 0, rebaseNumW+8))
			}
		})
	})
}

// action 是一行上的动作选择：点开是弹出菜单（当前的打勾，不能合并的灰着）。
func (l rebaseRows) action(hash string, st *wui.Memo[rebaseStep]) {
	t, p, locked := theme(), l.p, l.locked
	b := wui.ButtonBase().Style(s.Width(84), s.Height(barCtlHeight), s.NoShrink(true), s.Padding(0, 4, 0, 8), s.Gap(4), s.Align(s.Center),
		s.Radius(ctlRadius), s.BorderWidth(1), s.BorderColor(t.Border), s.Dynamic(func() s.Attr {
			if locked.Get() {
				return s.Attr{}
			}
			return s.Hover(s.Background(gray(t, grayHover)))
		})).
		Label(func() string { return i18n.Tf("第 %d 行做什么：%s", st.Get().i+1, st.Get().x) }).Tooltip(func() string { return st.Get().x.Text() }).Disabled(locked).Children(func() {
		wui.Text(func() string { return st.Get().x.String() }).Style(s.Font(mono()), s.FontSize(noteFont), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		wui.Icon(iconChevron).Style(s.FontSize(iconInline), s.TextColor(t.TextMuted))
	})
	menuButton(b, func(m menu) {
		i := rebaseIndex(p, hash)
		if i < 0 {
			return
		}
		for k, x := range docs.RebaseActions {
			m.Item(i18n.Tf("%s — %s（按 %s）", x, x.Text(), rebaseKeyNames[k])).Checked(p.Steps[i].Action == x).
				Disabled(x.Melds() && !app.CanMeld(p, i)).Do(func() { l.ops.SetRebaseAction(p, rebaseIndex(p, hash), x) })
		}
	})
}

// message 是 reword / squash 下面的信息框。
func (l rebaseRows) message(hash string, x docs.RebaseAction, st *wui.Memo[rebaseStep]) {
	p := l.p
	label := "第 %d 行的新提交信息"
	if x == docs.RebaseSquash {
		label = "第 %d 行合在一起的提交信息"
	}
	gone := ""
	text := bound(func() *string {
		if i := rebaseIndex(p, hash); i >= 0 {
			return p.Step(i).MsgRef()
		}
		return &gone
	}, p.Defaults) // 改了这一条，后面 squash 的默认信息要跟着变
	ta := textArea(text).Lines(2, 8).Placeholder(i18n.T("提交信息")).ReadOnly(l.locked)
	ta.Label(func() string { return i18n.Tf(label, st.Get().i+1) }).Style(s.Font(mono()), s.FontSize(noteFont), s.Margin(0, 0, 0, rebaseNumW+8))
}

// rebaseBar 是向导上面的一栏：变基停下了才有（第几步、为什么，和横幅一样的按钮）。
func rebaseBar(actEd app.EdMod, actOps app.OpsMod, actGit app.GitMod, d *docs.Doc, p *docs.RebasePlan) {
	remake(func() *app.Repo {
		if !p.Stopped {
			return nil
		}
		return actEd.RepoOf(d)
	}, func(r *app.Repo) {
		if r != nil {
			rebaseStopped(r, stopButtons{ops: actOps, git: actGit, r: r, tab: d})
		}
	})
}

// rebaseStopped 是变基停着时的那一条：第几步、为什么停下（app.OngoingNote），右边是和横幅一样的按钮。
func rebaseStopped(r *app.Repo, b stopButtons) {
	t := theme()
	where := read(func() string {
		if at := r.Extra.Progress; r.Extra.Ongoing == git.Rebasing && at.Total > 0 {
			return i18n.Tf("停在第 %d / %d 步", at.Step, at.Total)
		}
		return i18n.T("变基停下了") // 刚停下，状态还没重读
	})
	why := read(func() string {
		if r.Extra.Ongoing != git.Rebasing {
			return ""
		}
		return app.OngoingNote(r)
	})
	bar := wui.Row().Style(barLook(barAlert, false))
	size := bar.Size()
	bar.Children(func() {
		wui.Icon(iconAlert).Style(s.FontSize(iconRow), s.TextColor(barAlert.ink(t)), s.NoShrink(true))
		wui.Text(where).Style(s.FontSize(noteFont), s.FontWeight(600), s.SingleLine(true), s.NoShrink(true))
		wui.Text(why).Style(s.FontSize(noteFont), s.TextColor(t.TextMuted), oneLine(), s.Grow(1)).Tooltip(why)
		b.build(func() float32 { // 按钮先让着字：原因写全了还剩多少
			w := size.Get().Width
			if w <= 0 {
				return 0
			}
			words := textWidth(where.Get(), s.FontSize(noteFont), s.FontWeight(600)) + min(textWidth(why.Get(), s.FontSize(noteFont)), stopWhyMax)
			return max(1, w-2*barPadX-iconRow-3*barGap-words)
		})
	})
}

// stopWhyMax 是停下的原因最多占多宽，再长的截断，不让按钮都收起来。
const stopWhyMax = 220

// rebaseFooter 是向导底下一栏：几个提交变几个，后面一句要紧的（rebaseNote）；右边是"重置"和"开始变基"，跑着的时候换成
// 转圈和"显示输出"，停下时没有（按钮在上面那一栏）。
func rebaseFooter(actEd app.EdMod, actOps app.OpsMod, actWin app.WinMod, d *docs.Doc, p *docs.RebasePlan) {
	t := theme()
	wui.Row().Style(s.Height(barHeight), s.Padding(0, barPadX), s.Gap(barGap), s.Align(s.Center), s.NoShrink(true), s.BorderWidth(1, 0, 0, 0), s.BorderColor(t.Border)).Children(func() {
		wui.Text(read(func() string { return i18n.Tn("%d 个提交 → %d 个", len(p.Steps), app.RebaseResult(p)) })).
			Style(s.FontSize(noteFont), s.FontWeight(600), s.SingleLine(true), s.NoShrink(true))
		note := read(func() string { return rebaseNote(actEd, actOps, d, p) })
		wui.Text(note).Style(s.FontSize(noteFont), s.TextColor(t.TextMuted), oneLine(), s.Grow(1)).Tooltip(note)
		remake(func() [2]bool { return [2]bool{p.Running, p.Stopped} }, func(now [2]bool) {
			switch running, stopped := now[0], now[1]; {
			case running:
				spinner(iconRow)
				bannerButton(i18n.T("显示输出"), i18n.T("git 说的在底栏的输出里"), nil, false, actWin.ShowOutput)
			case !stopped:
				bannerButton(i18n.T("重置"), i18n.T("换回全是 pick、原来的顺序"), func() string {
					if p.Changed() {
						return ""
					}
					return i18n.T("还没改过")
				}, false, func() { actOps.ResetRebase(p) })
				bannerButton(i18n.T("开始变基"), i18n.T("先问一次，再跑 git rebase -i --autostash"), func() string { return actOps.StartWhy(d) }, true,
					func() { actOps.StartRebase(d) })
			}
		})
	})
}

// rebaseNote 是底栏上几个提交后面的那一句：跑着就说跑着；不能开始时是原因（按钮灰着，不用悬停就知道为什么）；
// 能开始时是做完要强制推送、没提交的改动怎么办。
func rebaseNote(actEd app.EdMod, actOps app.OpsMod, d *docs.Doc, p *docs.RebasePlan) string {
	var pushed string
	if n := app.RebasePushed(p); n > 0 {
		pushed = app.PushedNote(n)
	}
	switch {
	case p.Running:
		return i18n.T("正在变基…")
	case p.Stopped:
		return pushed
	}
	if why := actOps.StartWhy(d); why != "" {
		return why
	}
	var stash string
	if r := actEd.RepoOf(d); r != nil {
		stash = app.StashNote(r)
	}
	if pushed == "" || stash == "" { // 只有一句，不写句号
		return pushed + stash
	}
	return i18n.Sentences(pushed, stash)
}

// rebaseShown 是有一组正显示着变基标签：它底下那一栏贴着窗口底边，提示要让到它上面。
func rebaseShown(actEd app.EdMod) bool {
	return slices.ContainsFunc(actEd.Groups(), func(g *app.Group) bool {
		ds, sel := actEd.GroupDocs(g)
		return sel >= 0 && sel < len(ds) && ds[sel].Rebase != nil
	})
}
