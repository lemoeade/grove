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
	histTimeMin   = 48                     // 行尾时间那一栏
	histListPad   = 6                      // 列表左右各留多宽，行在里面
	histMetaRefs  = 150                    // 卡片上作者那一行右边，分支和标签最多占这么宽
	filesWait     = 300 * time.Millisecond // 展开的提交的文件读了这么久还没读完，才写"读取文件…"
)

// commitRow 是一个提交：标题那一行（收起时 histRowH 高，展开着标题读全），展开时下面是它的卡片，文件是后面的行。
// 展开的提交像 VS Code 的源代码管理图那样平铺：没有卡片框，选中的底只在标题那行，详情和文件缩进到标题的位置。
// mygo 的列表把悬停（实心时还有选中）的底铺满整行，卡片铺一层面板的底色（和日期段头一样）盖住它：
// 指针停在展开的提交上时只有标题那行变灰，不会连详情一起成一大块。
func (p *histPage) commitRow(k histKey, r wui.ListRow) {
	on := p.lk.on(r)
	cm := wui.Untrack(func() git.Commit { return app.HistOf(k.repo).Commits[p.commit(k)] }) // 哈希认的，除了分支和标签都不会变
	open := read(func() bool { return app.HistOf(k.repo).Exp.Open[k.hash] })
	wui.Column().Style(style.NoShrink(true)).Children(func() {
		p.lk.row(r, func() {
			title := wui.Row().Style(style.Align(style.Stretch), style.Dynamic(func() style.Attr {
				if open.Get() { // 标题可能折行，高度跟着字
					return style.MinHeight(histRowH())
				}
				return style.Height(histRowH())
			}))
			p.titleClick(r, title, func() { p.toggle(k) })
			ctxMenu(title, func(m menu) { p.menus.commitMenu(m, k.repo, cm) })
			hover := wui.NewSignal(false)
			title.OnHover(func(in bool) { hover.Set(in) })
			title.Children(func() {
				p.graph(k, graphSelf, on)
				left := p.left
				if p.all { // 圆点在第一行的高度里居中，开着收着都一样
					wui.Row().Style(style.Height(histRowH()), style.PaddingLeft(allDotLeft), style.Align(style.Center), style.NoShrink(true)).Children(func() { repoDot(p.wsp, k.repo, on) })
					left = func() float32 { return allDotGap }
				}
				wui.Show(open, func() { commitTitle(cm.Subject, left) }, func() { p.commitLine(k, cm, left, hover, on) })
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

// commitTitle 是展开的提交的标题：读全（会折行），字重、位置都和收起时的标题一样，点开时字不变样。
// 上下留的是收起时一行字在 histRowH 里居中留的那么多：点开时第一行字不上下挪，只多出下面几行。
func commitTitle(subject string, left func() float32) {
	size := style.FontSize(bodyFont)
	pad := max(0, (histRowH()-wui.ShapeText("Ag", size, 0).Height)/2)
	wui.Column().Style(style.PaddingY(pad), style.PaddingRight(8), style.PaddingLeft(left), style.Grow(1), style.MinWidth(0)).Children(func() {
		wui.Text(subject).Style(size, style.MinWidth(0))
	})
}

// tight 是右栏窄（histRoomy 以下）：行尾时间只写星期几，分支胶囊收紧。
func (p *histPage) tight() bool { return p.width.Get() < histRoomy }

// commitLine 是收起的提交那一行：标题（合并提交次要色），右边依次是分支 / 标签、没推送的箭头、
// （所有仓库时仓库名，和上一行不是一个仓库才写）、时间（悬停时换成短哈希）。agent 写在展开的卡片里。
// 标题至少占右栏宽的 histSubjectMin：放不下时先截分支胶囊的名字，不让一个长分支名把标题挤成"docs: 同步…"；
// 名字截到 histChipName 还放不下就少画一个胶囊（refMarks.fit），最后才轮到标题让。
func (p *histPage) commitLine(k histKey, cm git.Commit, left func() float32, hover *wui.Signal[bool], on func() bool) {
	free := func() float32 { return p.width.Get() - p.titleX() - p.lineTail(k, cm) } // 标题和胶囊分的
	marks := p.commitMarks(k, p.tight, func() float32 {
		title := wui.ShapeText(cm.Subject, style.FontSize(bodyFont), 0).Width // 短标题用不着留那么宽
		return free() - min(title, p.width.Get()*histSubjectMin)
	})
	wui.Row().Style(style.PaddingRight(8), style.PaddingLeft(left), style.Gap(6), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
		s := wui.Text(cm.Subject).Style(style.FontSize(bodyFont), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(func() float32 {
			return max(0, min(p.width.Get()*histSubjectMin, free()-marks.Get().minW))
		}))
		if len(cm.Parents) > 1 {
			s.Style(mutedText(on))
		}
		commitRefs(marks, on)
		p.unpushedMark(k, on)
		if p.all {
			turn := read(func() bool { at, _ := p.at(k); return at.turn })
			wui.Show(turn, func() { repoChip(p.wsp, k.repo, on) })
		}
		wui.Row().Style(style.MinWidth(histTimeMin), style.Justify(style.End), style.NoShrink(true)).Children(func() {
			wui.Text(func() string {
				if hover.Get() {
					return cm.Short
				}
				return rowWhen(cm.Date, p.tight(), p.day.Get())
			}).Style(mutedText(on), style.SingleLine(true), style.Dynamic(func() style.Attr {
				if hover.Get() {
					return style.Of(style.Font(mono()), style.FontSize(capFont))
				}
				return style.FontSize(noteFont)
			})).Tooltip(cm.Date.Local().Format("2006-01-02 15:04"))
		})
	})
}

// titleX 是提交的标题离面板左边多远：前面是图格，"所有仓库"里是仓库的圆点。
func (p *histPage) titleX() float32 {
	if p.all {
		return allTitleLeft
	}
	g := p.geo.Get()
	return g.w + g.left
}

// lineTail 是收起的提交那一行里标题和胶囊以外的占多宽：列表两边和行右边的留白、时间、它们前面的缝，没推送的箭头，仓库名。
func (p *histPage) lineTail(k histKey, cm git.Commit) float32 {
	const gap = 6
	when := wui.ShapeText(rowWhen(cm.Date, p.tight(), p.day.Get()), style.FontSize(noteFont), 0).Width
	w := 2*histListPad + 8 + 2*gap + max(histTimeMin, when)
	if p.hist.Unpushed(k.repo, k.hash) {
		w += iconInline + gap
	}
	if p.all {
		if at, _ := p.at(k); at.turn {
			w += min(repoChipMax, chipText(k.repo.Name)+2*chipPad) + gap
		}
	}
	return w
}

// chipText 是胶囊里的字 s 有多宽。
func chipText(s string) float32 {
	return wui.ShapeText(s, style.Of(style.FontSize(capFont), style.FontWeight(500)), 0).Width
}

// unpushedMark 是没推送的提交的箭头。
func (p *histPage) unpushedMark(k histKey, on func() bool) {
	when(func() bool { return p.hist.Unpushed(k.repo, k.hash) }, func() {
		t := theme()
		wui.Icon(iconArrowUp).Style(style.FontSize(iconInline), onColor(on, t.Warning, t.AccentText.Alpha(0.75)), style.NoShrink(true)).Label(i18n.T("未推送")).Tooltip(i18n.T("还没推送到任何远程分支"))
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
func marksOf(r *app.Repo, refs []string, tight bool) refMarks {
	v := refMarks{lane: -1, tight: tight}
	var rest []string
	for i, ref := range foldRefs(r, refs) {
		if i >= len(v.shown) {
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
func (p *histPage) commitMarks(k histKey, tight func() bool, room func() float32) *wui.Memo[refMarks] {
	return readCommit(p, k, func(h *app.History, ci int) refMarks {
		v := marksOf(k.repo, h.Commits[ci].Refs, tight())
		if !p.all && p.geo.Get().graph {
			v.lane = h.Graph[ci].Lane
		}
		if v.shown[0].icon == nil { // 多数提交什么都没有：不用量
			return v
		}
		return v.fit(room())
	})
}

// commitRefs 画提交的分支 / 标签标记。
func commitRefs(marks *wui.Memo[refMarks], on func() bool) {
	wui.DynamicOn(marks.Get, func(v refMarks) {
		for _, m := range v.shown {
			switch {
			case m.icon == nil:
			case m.name == "":
				wui.Icon(m.icon).Style(style.FontSize(iconInline), onAccentText(on, style.Palette.TextMuted), style.NoShrink(true)).Tooltip(m.tip)
			default:
				refChip(m, v.lane, v.tight, on)
			}
		}
		if v.more > 0 {
			wui.Text("+"+strconv.Itoa(v.more)).Style(style.FontSize(capFont), mutedText(on), style.NoShrink(true)).Tooltip(v.rest)
		}
	})
}

// refChip 是一个分支 / 标签胶囊：本地分支是灰底（分支图标加名字），当前分支强调色字配强调色 12% 的底，
// 同名的远程分支在同一个提交上时名字后面一朵云；标签是标签图标加名字。
// lane > 0（提交图里不在主线上）时胶囊的底和图标用泳道的颜色，一眼对得上是哪条线。
func refChip(m refMark, lane int, tight bool, on func() bool) {
	t := theme()
	bg, fg, icon := quietFill(t), t.TextMuted, t.TextMuted
	if m.head {
		bg, fg, icon = t.Accent.Alpha(0.12), t.Accent, t.Accent
	}
	if lane > 0 {
		icon = laneColors(t).of(t, lane, false)
		bg = icon.Alpha(0.16)
	}
	maxW := float32(histChipMax)
	if tight {
		maxW = histChipTight
	}
	wui.Row().Style(style.Gap(chipGap), style.Align(style.Center), style.Padding(1, chipPad), style.Radius(pillRadius), style.Shrink(1), style.MinWidth(m.minW()), style.Overflow(style.ClipX), chipBack(on, bg), onAccentText(on, fg)).Tooltip(m.tip).Children(func() {
		wui.Icon(m.icon).Style(style.FontSize(iconInline), style.NoShrink(true), onAccentText(on, icon))
		wui.Text(m.name).Style(style.FontSize(capFont), style.FontWeight(500), oneLine(), style.MaxWidth(maxW))
		if m.twin {
			wui.Icon(iconCloud).Style(style.FontSize(iconInline), style.NoShrink(true))
		}
	})
}

// commitCard 是展开的提交标题下面的详情：一行作者 / agent / 时间和分支、正文、一行短哈希（点了复制完整哈希）/ 文件数 /
// 增删行和按钮；没有框和底色，和标题左对齐，下面接着是文件行（fileRow）。
func (p *histPage) commitCard(k histKey, cm git.Commit) {
	type files struct {
		n, add, del int
		note        string // 还在读、没有文件时的一句话
	}
	fs := read(func() files {
		h := app.HistOf(k.repo)
		list, done := h.FilesOf(k.hash)
		since, loading := h.LoadingOf(k.hash)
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
	wui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(6), style.PaddingRight(8), style.PaddingLeft(p.left), style.PaddingBottom(func() float32 {
		if fs.Get().n > 0 { // 下面接着文件行
			return 2
		}
		return 8
	})).Children(func() {
		p.commitMeta(k, cm)
		p.commitBody(k, bodyItems(cm.Body))
		wui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
			wui.Row().Style(style.Align(style.Center), style.Padding(2, 0), style.NoShrink(true), style.Cursor(style.CursorPointer)).Label(i18n.T("复制提交哈希")).Tooltip(i18n.T("复制提交哈希") + "\n" + cm.Hash).OnClick(func() {
				p.win.Proc.CopyText(cm.Hash)
				p.app.Say(i18n.T("已复制提交哈希"))
			}).Children(func() {
				wui.Text(cm.Short).Style(small, style.Font(mono()), style.SingleLine(true))
			})
			wui.DynamicOn(fs.Get, func(v files) {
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
		wui.Show(func() bool { return fs.Get().note != "" }, func() { wui.Text(func() string { return fs.Get().note }).Style(small) })
	})
}

// commitTools 是卡片上的按钮：和 HEAD 比较、在网页打开、更多。右栏窄于 histNarrow 时只留"更多"，前两样它的菜单里都有。
func (p *histPage) commitTools(k histKey, cm git.Commit) {
	r := k.repo
	wui.Row().Style(style.Align(style.Center), style.NoShrink(true)).Children(func() {
		wui.Show(func() bool { return p.width.Get() >= histNarrow }, func() {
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

// commitMeta 是卡片的信息行："作者 · agent · 今天 08:32"（所有仓库时开头写仓库名；悬停是邮箱、agent 和完整时间），
// 右边是分支 / 标签和没推送的箭头。
func (p *histPage) commitMeta(k histKey, cm git.Commit) {
	var meta, tip []string
	meta = append(meta, cm.Author)
	if cm.Email != "" {
		tip = append(tip, cm.Email)
	}
	if cm.Agent != "" {
		meta = append(meta, cm.Agent)
		tip = append(tip, cm.Agent+" · Co-Authored-By")
	}
	d := cm.Date.Local()
	tip = append(tip, d.Format("2006-01-02 15:04"))
	text := read(func() string {
		s := strings.Join(meta, " · ") + " · " + dayLabel(d, p.day.Get()) + " " + d.Format("15:04")
		if p.all {
			return k.repo.Name + " · " + s
		}
		return s
	})
	wui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
		wui.Text(text).Style(style.FontSize(noteFont), style.TextColor(style.Palette.TextMuted), oneLine(), style.Shrink(1)).
			Tooltip(strings.Join(tip, "\n"))
		wui.Spacer()
		wui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true), style.MaxWidth(histMetaRefs)).Children(func() {
			commitRefs(p.commitMarks(k, func() bool { return false }, func() float32 { return histMetaRefs }), nil)
			p.unpushedMark(k, nil)
		})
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
func (p *histPage) commitBody(k histKey, items []string) {
	if len(items) == 0 {
		return
	}
	open := read(func() bool { return app.HistOf(k.repo).Exp.BodyOpen == k.hash })
	wui.DynamicOn(open.Get, func(open bool) {
		shown, cut := items, style.Attr{}
		if !open {
			shown, cut = items[:min(len(items), 3)], style.Of(style.MaxLines(1), style.Ellipsis("…"))
			if len(items) == 1 {
				cut = style.Of(style.MaxLines(3), style.Ellipsis("…"))
			}
		}
		muted := theme().TextMuted
		wui.Column().Style(style.Gap(3), style.MinWidth(0)).Children(func() {
			for _, it := range shown {
				wui.Row().Style(style.Gap(6), style.Align(style.Start), style.MinWidth(0)).Children(func() {
					if strings.HasPrefix(it, "- ") || strings.HasPrefix(it, "* ") {
						it = it[2:]
						wui.Box().Style(style.Width(3), style.Height(3), style.Margin(7, 0, 0, 1), style.Radius(pillRadius), style.Background(muted.Alpha(0.7)), style.NoShrink(true))
					}
					wui.Text(it).Style(style.FontSize(bodyFont), style.TextColor(muted), style.Grow(1), style.MinWidth(0), cut)
				})
			}
		})
		label := i18n.T("展开全文")
		if open {
			label = i18n.T("收起")
		}
		wui.Show(func() bool { return !bodyFits(items, p.width.Get()) }, func() {
			wui.ButtonBase().Label(label).Style(style.AlignSelf(style.Start), style.NoShrink(true)).OnClick(func() {
				if ci := p.commit(k); ci >= 0 {
					p.hist.ToggleCommitBody(k.repo, app.HistOf(k.repo).Commits[ci])
				}
			}).Children(func() {
				wui.Text(label).Style(style.FontSize(noteFont), style.FontWeight(500), style.TextColor(style.Palette.Accent), style.SingleLine(true))
			})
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

// commitMoreMenu 是卡片上"更多"的菜单：完整哈希、作者和邮箱、精确时间、父提交（点了复制），然后是提交的右键菜单。
func (c *ctxMenus) commitMoreMenu(m menu, r *app.Repo, cm git.Commit) {
	copyItem := func(label, text string) {
		m.Item(label).Do(func() {
			c.win.Proc.CopyText(text)
			c.app.Say(i18n.T("已复制"))
		})
	}
	copyItem(cm.Hash, cm.Hash)
	who := cm.Author
	if cm.Email != "" {
		who += " <" + cm.Email + ">"
	}
	copyItem(who, who)
	date := cm.Date.Local().Format("2006-01-02 15:04:05 -0700")
	copyItem(date, date)
	if len(cm.Parents) > 0 {
		ps := make([]string, len(cm.Parents))
		for i, p := range cm.Parents {
			ps[i] = git.Short(p)
		}
		copyItem(i18n.Tf("父提交 %s", strings.Join(ps, " ")), strings.Join(cm.Parents, " "))
	}
	m.Separator()
	headCm, ok := histHeadCommit(r)
	m.Item(i18n.T("和 HEAD 比较")).Disabled(!ok || headCm.Hash == cm.Hash).Do(func() {
		c.hist.CompareCommits(r, cm, headCm)
	})
	c.commitMenu(m, r, cm)
}
