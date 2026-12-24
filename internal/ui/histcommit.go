package ui

import (
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是历史里的一个提交：收起的那一行，和点开后的标题、卡片。"当前仓库"和"所有仓库"两页共用。

const (
	histChipMax   = 110                    // 分支 / 标签胶囊里名字的最大宽
	histChipTight = 64                     // 窄栏时的
	histChipName  = 40                     // 胶囊里的名字至少露出这么宽（短的露全）：再窄就只剩一个图标，看不出是哪个分支
	lineGap       = 6                      // 收起的那一行里各样之间的缝
	filesWait     = 300 * time.Millisecond // 展开的提交的文件读了这么久还没读完，才写"读取文件…"

	// 展开的提交竖着怎么隔，都从看得见的字量起
	cardTop  = 6  // 标题和作者那一行
	cardGap  = 8  // 详情的各段之间，和文件之间，最后一个文件下面
	cardRowH = 18 // 哈希和按钮那一行：按钮（midToolSize）比它高，多出来的压在上下的缝里
)

// commitRow 是一个提交：标题那一行（收起时 histRowH 高，展开着标题读全），展开时下面是它的卡片，文件是后面的行。
// 展开的提交像 VS Code 的源代码管理图那样平铺：没有卡片框，选中的底只在标题那行，详情和文件缩进到标题的位置。
// mygo 的列表把悬停（实心时还有选中）的底铺满整行，卡片铺一层面板的底色（和日期段头一样）盖住它：
// 指针停在展开的提交上时只有标题那行变灰，不会连详情一起成一大块。
func (p *histPage) commitRow(k app.HistKey, r wui.ListRow) {
	on := p.lk.on(r)
	cm := wui.Untrack(func() git.Commit { h := app.HistOf(k.Repo); return h.Commits[h.IndexOf(k.Hash)] }) // 哈希认的，除了分支和标签都不会变
	open := read(func() bool { return app.HistOf(k.Repo).Exp.Open[k.Hash] })
	wui.Column().Style(style.NoShrink(true)).Children(func() {
		p.lk.row(r, func() {
			title := wui.Row().Style(style.Align(style.Stretch), style.Dynamic(func() style.Attr {
				if open.Get() { // 标题可能折行，高度跟着字
					return style.MinHeight(histRowH)
				}
				return style.Height(histRowH)
			}))
			p.titleClick(r, title, func() { p.hist.ToggleRow(k) })
			ctxMenu(title, func(m menu) { p.menus.commitMenu(m, k.Repo, cm) })
			hover := wui.NewSignal(false)
			title.OnHover(func(in bool) { hover.Set(in) })
			commitTip(title, p.day, func() bool { return hover.Get() && !open.Get() }, p.left, func() commitAbout { return p.about(k) })
			title.Children(func() {
				p.graph(k, graphSelf, on)
				p.commitLine(k, cm, open, hover, on)
			})
		})
		wui.Show(open, func() {
			wui.Row().Style(style.Align(style.Stretch), style.NoShrink(true), style.Background(theme().Background), style.TextColor(theme().Text)).Children(func() {
				p.graph(k, graphBelow, nil)
				p.commitCard(k, cm)
			})
		})
	})
}

// linePad 是一行字（bodyFont）在 histRowH 里居中时上下各留多少。
func linePad() float32 {
	return max(0, (histRowH-wui.ShapeText("Ag", style.FontSize(bodyFont), 0).Height)/2)
}

// commitTitle 是展开的提交的标题：读全（会折行），字重、位置都和收起时的标题一样，点开时字不变样。
// 上下留的是收起时一行字居中留的那么多：点开时第一行字不上下挪，只多出下面几行。
func commitTitle(subject string) wui.Element {
	return wui.Column().Style(style.PaddingY(linePad()), style.Grow(1)).Children(func() {
		wui.Text(subject).Style(style.FontSize(bodyFont), style.MinWidth(0))
	})
}

// tight 是右栏窄（histRoomy 以下）：分支胶囊收紧。
func (p *histPage) tight() bool { return p.width.Get()-grabW < histRoomy }

// commitLine 是提交的标题那一行：标题（合并提交次要色），右边依次是分支 / 标签、没推送的箭头、（所有仓库时仓库名）。
// 点开时只有标题换成读全的（commitTitle），右边的还是原来的元素，停在第一行，不动。
// 时间只在指针移上来时写，挨着标题：日期段头已经说了是哪天，平时这点宽留给标题；写出来时只有标题让，右边的不动。
// agent、短哈希写在展开的卡片里。
// 标题至少占右栏宽的 histSubjectMin：放不下时先截分支胶囊的名字，不让一个长分支名把标题挤成"docs: 同步…"；
// 名字截到 histChipName 还放不下就少画一个胶囊（refMarks.fit），最后才轮到标题让。
func (p *histPage) commitLine(k app.HistKey, cm git.Commit, open *wui.Memo[bool], hover *wui.Signal[bool], on func() bool) {
	free := func() float32 { return p.width.Get() - p.titleX() - p.lineTail(k) } // 标题和胶囊分的
	marks := p.commitMarks(k, p.tight, func() float32 {
		title := wui.ShapeText(cm.Subject, style.FontSize(bodyFont), 0).Width // 短标题用不着留那么宽
		return free() - min(title, p.width.Get()*histSubjectMin)
	})
	subjectMin := style.MinWidth(func() float32 { return max(0, min(p.width.Get()*histSubjectMin, free()-marks.Get().minW)) })
	merge := len(cm.Parents) > 1
	wui.Row().Style(style.PaddingRight(sidePadR), style.PaddingLeft(p.left), style.Align(style.Start), style.Grow(1), style.MinWidth(0)).Children(func() {
		wui.Show(open.Get, func() {
			title := commitTitle(cm.Subject).Style(subjectMin)
			if merge {
				title.Style(mutedText(on))
			}
		}, func() {
			wui.Row().Style(style.Height(histRowH), style.Gap(lineGap), style.Align(style.Center), style.Grow(1), subjectMin).Children(func() {
				s := wui.Text(cm.Subject).Style(style.FontSize(bodyFont), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
				if merge {
					s.Style(mutedText(on))
				}
				wui.Show(hover.Get, func() {
					wui.Text(func() string { return rowWhen(cm.Date, p.day.Get()) }).Style(mutedText(on), style.FontSize(noteFont), style.SingleLine(true), style.NoShrink(true))
				})
			})
		})
		end := func() float32 { return p.lineEnd(k, marks.Get()) }
		when(func() bool { return end() > 0 }, func() {
			wui.Row().Style(style.Height(histRowH), style.PaddingLeft(lineGap), style.Gap(lineGap), style.Align(style.Center), style.MinWidth(end)).Children(func() {
				commitRefs(marks, on, open.Get)
				p.unpushedMark(k, on)
				if p.all {
					p.repoLabel(k.Repo, on)
				}
			})
		})
	})
}

// about 是提交 k 的悬停卡片写什么。
func (p *histPage) about(k app.HistKey) commitAbout {
	h := app.HistOf(k.Repo)
	ci := h.IndexOf(k.Hash)
	if ci < 0 {
		return commitAbout{}
	}
	cm := h.Commits[ci]
	v := commitAbout{title: cm.Subject, author: cm.Author, at: cm.Date, agent: cm.Agent, refs: tipRefs(k.Repo, cm.Refs), short: cm.Short}
	if p.all {
		v.repo = k.Repo.Name
	}
	return v
}

// titleX 是提交的标题离面板左边多远：前面是图格，"所有仓库"里没有。
func (p *histPage) titleX() float32 {
	g := p.geo.Get()
	return g.w + g.left
}

// lineTail 是提交的标题那一行里标题和胶囊以外的占多宽：行右边的留白、胶囊前面的缝，没推送的箭头，仓库名。
func (p *histPage) lineTail(k app.HistKey) float32 {
	return sidePadR + lineGap + p.lineEnd(k, refMarks{})
}

// lineEnd 是标题右边那几样最窄多宽，各自连前面的缝；一样都没有是 0。
func (p *histPage) lineEnd(k app.HistKey, marks refMarks) (w float32) {
	if marks.minW > 0 {
		w += lineGap + marks.minW
	}
	if p.hist.Unpushed(k.Repo, k.Hash) {
		w += lineGap + iconInline
	}
	if p.all {
		w += lineGap + min(p.repoMax(), wui.ShapeText(k.Repo.Name, style.FontSize(noteFont), 0).Width)
	}
	return w
}

// chipText 是胶囊里的字 s 有多宽。
func chipText(s string) float32 {
	return wui.ShapeText(s, style.Of(style.FontSize(capFont), style.FontWeight(500)), 0).Width
}

// unpushedMark 是没推送的提交的箭头。
func (p *histPage) unpushedMark(k app.HistKey, on func() bool) {
	when(func() bool { return p.hist.Unpushed(k.Repo, k.Hash) }, func() {
		wui.Icon(iconArrowUp).Style(style.FontSize(iconInline), mutedText(on), style.NoShrink(true)).Label(i18n.T("未推送")).Tooltip(i18n.T("还没推送到任何远程分支"))
	})
}

// remoteBranch 是远程分支 ref（origin/main 这种，按已有的远程认）的分支名；不是远程分支为 false。
func remoteBranch(r *app.Repo, ref string) (string, bool) {
	for _, x := range r.Extra.Remotes {
		if name, ok := strings.CutPrefix(ref, x.Name+"/"); ok {
			return name, true
		}
	}
	return "", false
}

// commitRef 是提交上的一个分支 / 标签标记；twin 是折进这个本地分支的同名远程分支（几个时一行一个）。
type commitRef struct{ name, twin string }

// tip 是这个标记的悬停提示。
func (x commitRef) tip() string {
	if x.twin == "" {
		return x.name
	}
	return x.name + "\n" + x.twin
}

// foldRefs 把和本地分支同名的远程分支折进本地分支：main 和 origin/main 在同一个提交上只占一个胶囊。
func foldRefs(r *app.Repo, refs []string) []commitRef {
	if len(refs) == 0 {
		return nil
	}
	out := make([]commitRef, 0, len(refs))
	var twins map[string][]string
	for _, ref := range refs {
		if name, ok := remoteBranch(r, ref); ok && slices.Contains(refs, name) {
			if twins == nil {
				twins = map[string][]string{}
			}
			twins[name] = append(twins[name], ref)
			continue
		}
		out = append(out, commitRef{name: ref})
	}
	if twins != nil {
		for i := range out {
			out[i].twin = strings.Join(twins[out[i].name], "\n")
		}
	}
	return out
}

// refMark 是一个标记画成什么样。
type refMark struct {
	icon      *wui.SVG // nil 是没有这一个
	name, tip string   // 远程分支只一个云朵图标，没有 name
	twin      bool     // 同名的远程分支也在这个提交上
	head      bool     // 当前分支
}

// minW 是这个标记最窄画多宽：名字短的露全，长的至少露出 histChipName。
func (m refMark) minW() float32 {
	if m.name == "" {
		return iconInline
	}
	w := 2*chipPad + iconInline + chipGap + min(histChipName, chipText(m.name))
	if m.twin {
		w += chipGap + iconInline
	}
	return float32(math.Ceil(float64(w)))
}

// refMarks 是提交的分支 / 标签标记：最多两个，多的写 +N、名字在悬停提示里。
type refMarks struct {
	shown [2]refMark
	more  int
	rest  string
	lane  int // 提交图里的泳道，没有提交图是 -1
	tight bool
	minW  float32 // 最窄画多宽，没有标记为 0（fit 算的）
}

// fit 只留 room 里放得下的：第二个放不下就算进 +N（名字在悬停提示里）。两个硬挤的话平分地方，谁的名字都露不出来。
func (v refMarks) fit(room float32) refMarks {
	const gap = 6
	if v.shown[0].icon == nil {
		return v
	}
	more := func() float32 {
		if v.more == 0 {
			return 0
		}
		return gap + chipText("+"+strconv.Itoa(v.more))
	}
	v.minW = v.shown[0].minW()
	if two := v.shown[1]; two.icon != nil {
		if w := v.minW + gap + two.minW(); w+more() <= room {
			v.minW = w
		} else {
			v.shown[1], v.more = refMark{}, v.more+1
			v.rest = strings.TrimSuffix(two.tip+"\n"+v.rest, "\n")
		}
	}
	v.minW += more()
	return v
}

// marksOf 是仓库 r 的提交上的 refs 怎么标。tight（右栏窄）时分支只写最后一段（codex/achievement → achievement），全名在悬停提示里。
// all 是"所有仓库"：不标当前分支，那里几个仓库的 main 排在一起，和仓库名抢标题的地方（悬停的卡片里还写着）。
func marksOf(r *app.Repo, refs []string, tight, all bool) refMarks {
	v := refMarks{lane: -1, tight: tight}
	var rest []string
	i := -1
	for _, ref := range foldRefs(r, refs) {
		if all && ref.name == r.Status.Branch {
			continue
		}
		if i++; i >= len(v.shown) {
			rest = append(rest, ref.tip())
			continue
		}
		m := refMark{icon: iconBranch, name: ref.name, tip: ref.tip(), twin: ref.twin != ""}
		if _, ok := remoteBranch(r, ref.name); ok {
			m.icon, m.name = iconCloud, ""
		} else if tag, ok := strings.CutPrefix(ref.name, "tag: "); ok {
			m.icon, m.name = iconTag, tag
		} else {
			m.head = app.HistOf(r).At.Kind == app.RefNone && ref.name == r.Status.Branch
			if tight {
				m.name = path.Base(ref.name)
			}
		}
		v.shown[i] = m
	}
	v.more, v.rest = len(rest), strings.Join(rest, "\n")
	return v
}

// commitMarks 是提交 k 的分支 / 标签标记，room 是留给它们的宽。
func (p *histPage) commitMarks(k app.HistKey, tight func() bool, room func() float32) *wui.Memo[refMarks] {
	return readCommit(k, func(h *app.History, ci int) refMarks {
		v := marksOf(k.Repo, h.Commits[ci].Refs, tight(), p.all)
		if !p.all && p.geo.Get().graph {
			v.lane = h.Graph[ci].Lane
		}
		if v.shown[0].icon == nil { // 多数提交什么都没有：不用量
			return v
		}
		return v.fit(room())
	})
}

// commitRefs 画提交的分支 / 标签标记。tips 是它们现在各自有没有悬停提示：收起的一行没有，停在哪都弹提交的卡片，那里写全了。
func commitRefs(marks *wui.Memo[refMarks], on, tips func() bool) {
	tip := func(el wui.Element, s string) {
		el.Tooltip(func() string {
			if tips() {
				return s
			}
			return ""
		})
	}
	wui.DynamicOn(marks.Get, func(v refMarks) {
		for _, m := range v.shown {
			switch {
			case m.icon == nil:
			case m.name == "":
				tip(wui.Icon(m.icon).Style(style.FontSize(iconInline), onAccentText(on, style.Palette.TextMuted), style.NoShrink(true)), m.tip)
			default:
				tip(refChip(m, v.lane, v.tight, on), m.tip)
			}
		}
		if v.more > 0 {
			tip(wui.Text("+"+strconv.Itoa(v.more)).Style(style.FontSize(capFont), mutedText(on), style.NoShrink(true)), v.rest)
		}
	})
}

// refChip 是一个分支 / 标签胶囊：本地分支是灰底（分支图标加名字），当前分支强调色字配强调色 12% 的底，
// 同名的远程分支在同一个提交上时名字后面一朵云；标签是标签图标加名字。
// lane > 0（提交图里不在主线上）时胶囊的底和图标用泳道的颜色，一眼对得上是哪条线。
func refChip(m refMark, lane int, tight bool, on func() bool) wui.Element {
	t := theme()
	bg, fg, icon := gray(t, grayOn), t.TextMuted, t.TextMuted
	if m.head {
		ink := accentInk(t)
		bg, fg, icon = accentWash(t), ink, ink
	}
	if lane > 0 {
		icon = laneColors(t).of(t, lane, false)
		bg = markTint(t, icon)
	}
	maxW := float32(histChipMax)
	if tight {
		maxW = histChipTight
	}
	return wui.Row().Style(chipLook(), style.Shrink(1), style.MinWidth(m.minW()), style.Overflow(style.ClipX), chipBack(on, bg), onAccentText(on, fg)).Children(func() {
		wui.Icon(m.icon).Style(style.FontSize(iconInline), style.NoShrink(true), onAccentText(on, icon))
		wui.Text(m.name).Style(style.FontSize(capFont), style.FontWeight(500), oneLine(), style.MaxWidth(maxW))
		if m.twin {
			wui.Icon(iconCloud).Style(style.FontSize(iconInline), style.NoShrink(true))
		}
	})
}

// commitCard 是展开的提交标题下面的详情：一行时间 / 作者 / agent、正文、一行短哈希（点了复制完整哈希）/ 文件数 /
// 增删行和按钮；没有框和底色，和标题左对齐，下面接着是文件行（fileRow）。
func (p *histPage) commitCard(k app.HistKey, cm git.Commit) {
	type files struct {
		n, add, del int
		note        string // 还在读、没有文件时写在文件数那里的一句话
	}
	fs := read(func() files {
		h := app.HistOf(k.Repo)
		list, done := h.FilesOf(k.Hash)
		since, loading := h.LoadingOf(k.Hash)
		switch wait := filesWait - time.Since(since); {
		case loading && wait > 0: // 一般几十毫秒就读完：到点再看
			hook().wakeIn(wait)
		case loading:
			return files{note: i18n.T("读取文件…")}
		case done && len(list) == 0:
			return files{note: i18n.T("没有改动文件")}
		}
		v := files{n: len(list)}
		v.add, v.del = lineTotals(list)
		return v
	})
	small := style.Of(style.FontSize(capFont), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
	wui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(cardGap), style.PaddingTop(cardTop-linePad()), style.PaddingRight(sidePadR), style.PaddingLeft(p.left), style.PaddingBottom(func() float32 {
		if fs.Get().n > 0 { // 下面接着文件行，它的字上面自己有空
			return cardGap - linePad()
		}
		return cardGap
	})).Children(func() {
		p.commitMeta(cm)
		p.commitBody(k, bodyItems(cm.Body))
		wui.Row().Style(style.Height(cardRowH), style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
			wui.Row().Style(style.Align(style.Center), style.Padding(2, 0), style.NoShrink(true), style.Cursor(style.CursorPointer)).Label(i18n.T("复制提交哈希")).Tooltip(i18n.T("复制提交哈希") + "\n" + cm.Hash).OnClick(func() {
				p.win.Proc.CopyText(cm.Hash)
				p.app.Say(i18n.T("已复制提交哈希"))
			}).Children(func() {
				wui.Text(cm.Short).Style(small, style.Font(mono()), style.SingleLine(true))
			})
			wui.DynamicOn(fs.Get, func(v files) {
				if v.note != "" {
					wui.Text(v.note).Style(small)
				}
				if v.n > 0 {
					wui.Text(i18n.Tn("%d 个文件", v.n)).Style(small)
				}
				if v.add > 0 {
					wui.Text("+"+strconv.Itoa(v.add)).Style(small, style.TextColor(style.Palette.Success))
				}
				if v.del > 0 {
					wui.Text("−"+strconv.Itoa(v.del)).Style(small, style.TextColor(style.Palette.Danger))
				}
			})
			wui.Spacer()
			p.commitTools(k, cm)
		})
	})
}

// commitTools 是卡片上的按钮：和 HEAD 比较、在网页打开、更多；最后一个的图标和文件行的数字右边齐。
// 右栏窄于 histNarrow 时只留"更多"，前两样它的菜单里都有。
func (p *histPage) commitTools(k app.HistKey, cm git.Commit) {
	r := k.Repo
	endTools(p.lk, midToolSize, func() {
		wui.Show(func() bool { return p.width.Get()-grabW >= histNarrow }, func() {
			squareButton(iconDiff, i18n.T("和 HEAD 比较"), i18n.T("和 HEAD 比较：在历史上面一段列出这个提交到 HEAD 改了的文件"), midToolSize, iconRow, func() bool {
				head, ok := histHeadCommit(r)
				return !ok || head.Hash == cm.Hash
			}, func() {
				if head, ok := histHeadCommit(r); ok {
					p.hist.CompareCommits(r, cm, head)
				}
			})
			web := read(func() string {
				if w := p.git.WebOf(r); w.OK() {
					return i18n.Tf("在 %s 打开", w.Site())
				}
				return i18n.T("在网页打开")
			})
			squareButton(iconExternal, web, web, midToolSize, iconRow, func() bool { return !p.git.WebOf(r).OK() || !p.hist.Pushed(r, cm.Hash) }, func() { p.git.OpenWeb(p.git.WebOf(r).Commit(cm.Hash)) })
		})
		more := squareButton(iconMore, i18n.T("更多"), i18n.T("更多：完整哈希、邮箱、时间、父提交和提交的操作"), midToolSize, iconRow, nil, func() {})
		menuButton(more, func(m menu) { p.menus.commitMoreMenu(m, r, cm) })
	})
}

// commitMeta 是卡片的信息行："昨天 10:00 · Alex Chen · Claude"，放不下时先截后面的；悬停是完整时间、邮箱和 agent 是怎么认的。
func (p *histPage) commitMeta(cm git.Commit) {
	d := cm.Date.Local()
	who, tip := " · "+cm.Author, []string{d.Format("2006-01-02 15:04")}
	if cm.Email != "" {
		tip = append(tip, cm.Email)
	}
	if cm.Agent != "" {
		who += " · " + cm.Agent
		tip = append(tip, cm.Agent+" · Co-Authored-By")
	}
	wui.Row().Style(style.MinWidth(0)).Children(func() { // 悬停只在字上
		wui.Text(func() string { return dayLabel(d, p.day.Get()) + " " + d.Format("15:04") + who }).
			Style(style.FontSize(noteFont), style.TextColor(style.Palette.TextMuted), oneLine(), style.Shrink(1)).Tooltip(strings.Join(tip, "\n"))
	})
}

// bodyItems 把提交正文拆成一条条：一个"- "/"* "开头的列表项或一段是一条，折行的接回去；末尾的
// Co-Authored-By、Signed-off-by 不要（信息行写了 agent）。
func bodyItems(body string) []string {
	ls := strings.Split(strings.TrimSpace(body), "\n")
	for len(ls) > 0 {
		l := strings.ToLower(strings.TrimSpace(ls[len(ls)-1]))
		if l != "" && !strings.HasPrefix(l, "co-authored-by:") && !strings.HasPrefix(l, "signed-off-by:") {
			break
		}
		ls = ls[:len(ls)-1]
	}
	var items []string
	gap := true
	for _, l := range ls {
		l = strings.TrimSpace(l)
		switch {
		case l == "":
			gap = true
			continue
		case gap, strings.HasPrefix(l, "- "), strings.HasPrefix(l, "* "):
			items = append(items, l)
		default:
			items[len(items)-1] += " " + l
		}
		gap = false
	}
	return items
}

// bodyFits 是 items 收起时放不放得下：最多三条，一条时三行，别的一条一行。按字宽估（每条都量一遍太贵）：
// 一个汉字算 1，ASCII 算 0.55，右栏宽减去图格和卡片的边是能放的字数。
func bodyFits(items []string, rightW float32) bool {
	if len(items) > 3 {
		return false
	}
	room := (rightW - 70) / 12.5
	if len(items) == 1 {
		room *= 3
	}
	for _, it := range items {
		var w float32
		for _, ch := range it {
			if ch < 0x80 {
				w += 0.55
			} else {
				w++
			}
		}
		if w > room {
			return false
		}
	}
	return true
}

// commitBody 是卡片里的正文（bodyItems 拆好的）：列表项是悬挂缩进的小圆点。收起时最多三条，放不下有"展开全文"。
func (p *histPage) commitBody(k app.HistKey, items []string) {
	if len(items) == 0 {
		return
	}
	open := read(func() bool { return app.HistOf(k.Repo).Exp.BodyOpen == k.Hash })
	wui.DynamicOn(open.Get, func(open bool) {
		shown, cut := items, style.Attr{}
		if !open {
			shown, cut = items[:min(len(items), 3)], style.Of(style.MaxLines(1), style.Ellipsis("…"))
			if len(items) == 1 {
				cut = style.Of(style.MaxLines(3), style.Ellipsis("…"))
			}
		}
		muted := theme().TextMuted
		wui.Column().Style(style.Gap(4), style.MinWidth(0)).Children(func() {
			for _, it := range shown {
				wui.Row().Style(style.Gap(6), style.Align(style.Start), style.MinWidth(0)).Children(func() {
					if strings.HasPrefix(it, "- ") || strings.HasPrefix(it, "* ") {
						it = it[2:]
						wui.Box().Style(style.Width(4), style.Height(4), style.Margin(6, 0, 0, 0), style.Radius(pillRadius), style.Background(faintIcon(theme())), style.NoShrink(true))
					}
					wui.Text(it).Style(style.FontSize(bodyFont), style.TextColor(muted), style.Grow(1), style.MinWidth(0), cut)
				})
			}
		})
		wui.Show(func() bool { return !bodyFits(items, p.width.Get()) }, func() {
			label := i18n.T("展开全文")
			if open {
				label = i18n.T("收起")
			}
			textButton(label, "", func() {
				p.hist.ToggleCommitBody(k.Repo, k.Hash)
			}).Style(style.AlignSelf(style.Start), startText())
		})
	})
}

// histHeadCommit 是读到的历史里 HEAD 那个提交（看工作树 / 标签时是它们的），没读到为 false。
func histHeadCommit(r *app.Repo) (git.Commit, bool) {
	head, _ := histHead(r)
	if i := app.HistOf(r).HeadIndex(head); i >= 0 {
		return app.HistOf(r).Commits[i], true
	}
	return git.Commit{}, false
}

// commitMoreMenu 是卡片上"更多"的菜单：复制作者、时间、父提交，和 HEAD 比较，隔开以后是提交的右键菜单（哈希在那里复制）。
func (c *ctxMenus) commitMoreMenu(m menu, r *app.Repo, cm git.Commit) {
	copyItem := func(label, text string) {
		m.Item(label).Do(func() {
			c.win.Proc.CopyText(text)
			c.app.Say(i18n.T("已复制"))
		})
	}
	who := cm.Author
	if cm.Email != "" {
		who += " <" + cm.Email + ">"
	}
	copyItem(i18n.Tf("复制作者：%s", who), who)
	date := cm.Date.Local().Format("2006-01-02 15:04:05 -0700")
	copyItem(i18n.Tf("复制时间：%s", date), date)
	if len(cm.Parents) > 0 {
		ps := make([]string, len(cm.Parents))
		for i, p := range cm.Parents {
			ps[i] = git.Short(p)
		}
		copyItem(i18n.Tf("复制父提交：%s", strings.Join(ps, " ")), strings.Join(cm.Parents, " "))
	}
	m.Separator()
	headCm, ok := histHeadCommit(r)
	why := emptyWhy(!ok, "HEAD 不在读到的历史里")
	if ok && headCm.Hash == cm.Hash {
		why = i18n.T("就是 HEAD")
	}
	whyItem(m, i18n.T("和 HEAD 比较"), why).Do(func() {
		c.hist.CompareCommits(r, cm, headCm)
	})
	m.Separator()
	c.commitMenu(m, r, cm)
}
