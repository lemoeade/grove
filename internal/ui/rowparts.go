package ui

import (
	"cmp"
	"path"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是列表行上几处共用的小零件：展开的箭头、git 状态字母，和一项变更的名字、目录、行数
// （Git 栏、文件树、右栏历史都用）。on（listLook.on）是"这一行现在画在实心的强调色底上"，nil 是从不。

// mutedText 是行上次要的字（目录、时间、个数）的颜色：次级色，在强调色底上是淡一点的 AccentText。
func mutedText(on func() bool) s.Attr {
	return onColor(on, theme().TextMuted, onAccentFaint(theme()))
}

// rowTools 是列表 lk 的行尾的一排小按钮（rowButton）。行的右边留 sidePadR，按钮自己的留白算在外面：最后一个图标和别的行的字右边齐。
// 列表能滚时整排挪到滚动条左边（listLook.room），不然点不着。lk 是 nil：不在能滚的东西里。
func rowTools(lk *listLook, fn func()) { endTools(lk, rowToolSize, fn) }

// endTools 是 rowTools，按钮 size 见方（图标还是 iconRow）。
func endTools(lk *listLook, size int, fn func()) {
	out := -float32((size - iconRow + 1) / 2)
	wui.Row().Style(s.MarginRight(func() float32 {
		if lk == nil {
			return out
		}
		return max(out, lk.room()-sidePadR)
	}), s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Children(fn)
}

// chevron 是目录 / 仓库行前面可以点的箭头，16 见方，图标 size（侧栏都是 iconRow），字色 color；
// name 是目录或仓库的名字，读屏念"展开 name" / "收起 name"。点在它上面不算点了这一行。
func chevron(size float32, open func() bool, name string, color s.Attr, toggle func()) wui.Element {
	on := read(open)
	return arrowBox(size, on.Get, color).Label(foldName(name, on.Get)).OnClick(toggle) // 光标保持箭头（VS Code、访达都是）
}

// arrowBox 是三角那一格（16 见方），自己不接点击：整行一起收起、展开的用它。
func arrowBox(size float32, open func() bool, color s.Attr) wui.Element {
	return wui.Box().Style(s.Width(16), s.Height(16), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() { foldArrow(size, open).Style(color) })
}

// foldName 是展开 / 收起 name 的按钮的读屏名：点了会怎样。
func foldName(name string, open func() bool) func() string {
	return func() string {
		if open() {
			return i18n.Tf("收起 %s", name)
		}
		return i18n.Tf("展开 %s", name)
	}
}

// foldArrow 是收着朝右、展开朝下的小箭头；颜色跟着外面的字。
func foldArrow(size float32, open func() bool) wui.Element {
	return wui.Icon(iconChevronRight).Style(s.FontSize(size), s.NoShrink(true), s.Rotate(func() float32 {
		if open() {
			return 90
		}
		return 0
	}))
}

// codeLetter 是文件树和 Git 栏行末的 git 状态字母（M / A / ? …），在强调色底上（on）是白的；有冲突（U）要解决，是琥珀的实心块。
func codeLetter(code byte, on func() bool) {
	if code == 'U' {
		alertBlock(string(code)).Style(s.Font(mono()))
		return
	}
	wui.Text(string(code)).Style(s.Font(mono()), s.FontSize(noteFont), s.FontWeight(600), onAccentText(on, codeColor(theme(), code)), s.NoShrink(true))
}

// changeLabel 是一项变更的文件图标（和文件树同一个，一样大）、文件名和目录（或重命名前的路径）。它撑满这一行：
// 接着画的东西靠右。状态字母 codeLetter 在行尾，由调用的人画，变更行悬停时让给按钮。name 是文件名另外的样子（没提交的改动是 changeName）。
// 整个未跟踪的目录是一个文件夹图标，和它的字母（?）同色；子模块的图标和文件树里的一样。
func changeLabel(set *workspace.Settings, ch git.Change, on func() bool, size float32, name ...s.Attr) {
	switch {
	case ch.Dir:
		wui.Icon(iconFolder).Style(s.FontSize(iconTool), s.NoShrink(true), onAccentText(on, codeColor(theme(), ch.Code)))
	case ch.Sub != "":
		wui.Icon(iconSubmodule).Style(s.FontSize(iconTool), s.NoShrink(true), onAccentText(on, theme().TextMuted))
	default:
		fileGlyphSize(set, ch.Path, on, false, iconTool).Style(s.NoShrink(true))
	}
	pathLabel(ch, on, size, name...)
}

// pathLabel 是 changeLabel 去掉图标：文件名、子模块改了什么、目录（或重命名前的路径）。整个未跟踪的目录
// （git status 给的是 "scripts/"）名字写成 "scripts/"，后面是它的上级目录。
func pathLabel(ch git.Change, on func() bool, size float32, name ...s.Attr) {
	dir, base := path.Split(strings.TrimSuffix(ch.Path, "/"))
	if strings.HasSuffix(ch.Path, "/") {
		base += "/"
	}
	wui.Text(base).Style(s.FontSize(size), oneLine(), s.Shrink(1), s.Of(name...))
	if ch.Sub != "" {
		tip := i18n.T("子模块：父仓库里记的是它的一次提交")
		if sub := git.SubText(ch.Sub); sub != "" {
			tip = i18n.Tf("子模块：%s", sub)
		}
		pill(cmp.Or(ch.SubWord(), i18n.T("子模块")), theme().TextMuted, on).Tooltip(tip)
	}
	dirLabel(func(w float32) string {
		if ch.Orig != "" {
			return "← " + ch.Orig
		}
		return midDir(strings.TrimSuffix(dir, "/"), w)
	}, on)
}

// dirLabel 是一行里文件名后面灰的目录，占满文件名剩下的地方（接着画的靠右）。文件名优先：它的基准宽是 0，放不下先缩它，
// 文件名比整行还长时才自己截断。text 按剩下的宽给字（midDir）。
func dirLabel(text func(w float32) string, on func() bool) {
	// 裁在一个盒子里：一点地方都不剩时 Text 还会画出一个"…"，跟在截断的文件名后面成了两个
	box := wui.Box().Style(s.Basis(0), s.Grow(1), s.MinWidth(0), s.Overflow(s.Clip))
	room := box.Size() // Basis(0) Grow(1)：宽度是文件名剩下的地方，和写了什么无关
	box.Children(func() {
		wui.Text(func() string { return text(room.Get().Width) }).Style(s.FontSize(noteFont), mutedText(on), oneLine(), s.Shrink(1))
	})
}

// namePlace 是搜索结果里文件行的两段字：文件名和它在哪。和 dirLabel 不同，放不下时两段一起缩：where 留到最短的写法，
// 名字从尾巴截，至少留 minName 宽。
func namePlace(name string, weight s.Weight, where place, on func() bool) {
	const minName = 56
	nameStyle, whereStyle := s.Of(s.FontSize(bodyFont), s.FontWeight(weight)), s.FontSize(noteFont)
	width := func(t string, st s.Attr) float32 { return wui.ShapeText(t, st, 0).Width }
	box := wui.Row().Style(s.Basis(0), s.Grow(1), s.MinWidth(0), s.Overflow(s.Clip), s.Gap(treeGap), s.Align(s.Center))
	room := box.Size() // Basis(0) Grow(1)：和写了什么无关
	nameW := width(name, nameStyle)
	most := func() float32 { return max(0, room.Get().Width-treeGap-min(nameW, minName)) } // where 最多占多少
	text := func() string {
		if room.Get().Width <= 0 { // 还没排过
			return ""
		}
		return where.fit(room.Get().Width-treeGap-nameW, most(), func(t string) float32 { return width(t, whereStyle) })
	}
	box.Children(func() {
		wui.Text(name).Style(nameStyle, onAccentText(on, theme().Text), oneLine(), s.Shrink(1))
		wui.Text(text).Style(whereStyle, mutedText(on), oneLine(), s.NoShrink(true), s.MaxWidth(most))
	})
}

// place 是一个文件在哪："仓库 · 目录 · more"，没有的几段不写（只有一个仓库时不写仓库）。
type place struct{ repo, dir, more string }

// placeOf 是仓库 name 里的 rel 在哪。
func placeOf(repos []*repo.Repo, name, rel, more string) place {
	p := place{repo: repo.Dir(repos, name, "x"), dir: path.Dir(rel), more: more} // 仓库根上的文件：只有仓库名，或者什么都没有
	if p.dir == "." {
		p.dir = ""
	}
	return p
}

// fit 是 free 宽里放得下的最长的写法：放不下省目录的中间，仓库名和最后一级目录总在；这样也放不进 most（名字缩到最短以后剩下的）
// 就只写仓库名，不留一个截断的目录。
func (p place) fit(free, most float32, width func(string) float32) string {
	write := func(dir string) string {
		return strings.Join(slices.DeleteFunc([]string{p.repo, dir, p.more}, func(t string) bool { return t == "" }), " · ")
	}
	fits := func(dir string) bool { return width(write(dir)) <= free }
	if fits(p.dir) {
		return write(p.dir)
	}
	least := p.dir
	if segs := strings.Split(p.dir, "/"); len(segs) > 1 {
		least = midCut(segs, fits)
	}
	if t := write(least); p.repo == "" || width(t) <= most {
		return t
	}
	return p.repo
}

// changeName 是没提交的改动的文件名，和文件树里的同一个颜色（statusName），也跟着设置“按 Git 状态给文件名着色”走。
// 历史里提交的文件不上色：那里每一行都是改动，颜色留给行数和字母。
func changeName(set func() *workspace.Settings, code byte, on func() bool) s.Attr {
	plain := read(func() bool { return set().TreeNoStatusColors })
	colored := statusName(code, on)
	return s.Dynamic(func() s.Attr {
		if plain.Get() {
			return s.Attr{}
		}
		return colored
	})
}

// midDir 是 w 宽里放不下的目录省掉中间、留下最后一级（离文件最近、最能分出同名文件的那段）：
// ".agents/skills/app-foo" → ".agents/…/app-foo"，再窄 "…/app-foo"（还放不下就照常从尾巴截）。
// 前面能多留几级就多留几级。w 为 0 是还没排过、或者文件名占满了：不写，不然切提交时新的文件行先露一帧全路径再缩。
func midDir(dir string, w float32) string {
	segs := strings.Split(dir, "/")
	if len(segs) < 2 {
		return dir
	}
	if w <= 0 {
		return ""
	}
	fits := func(p string) bool { return wui.ShapeText(p, s.FontSize(noteFont), 0).Width <= w }
	if fits(dir) {
		return dir
	}
	return midCut(segs, fits)
}

// midCut 是 midDir 不量字的那一半：segs 是目录的一级级，fits 说一个写法放不放得下。
func midCut(segs []string, fits func(string) bool) string {
	last := segs[len(segs)-1]
	best := "…/" + last
	if !fits(best) {
		return best
	}
	for k := 1; k < len(segs)-1; k++ {
		p := strings.Join(segs[:k], "/") + "/…/" + last
		if !fits(p) {
			break
		}
		best = p
	}
	return best
}

// lineCounts 是提交里的文件行右边的 +12 −3（diff-tree --numstat），二进制是灰的"二进制"。
func lineCounts(ch git.Change, on func() bool, weight s.Weight) {
	if ch.Binary {
		wui.Text(i18n.T("二进制")).Style(s.FontSize(noteFont), mutedText(on), s.SingleLine(true), s.NoShrink(true))
		return
	}
	plusMinus(ch.Add, ch.Del, on, weight)
}

// plusMinus 是增删行数的写法：+12 −3，加在前、减在后，等宽，绿和红；是 0 的一边不画。
func plusMinus(add, del int, on func() bool, weight s.Weight) {
	t := theme()
	count := func(format string, n int, c s.Color) {
		if n > 0 {
			wui.Textf(format, n).Style(s.Font(mono()), s.FontSize(noteFont), s.FontWeight(weight), onAccentText(on, c), s.SingleLine(true), s.NoShrink(true))
		}
	}
	count("+%d", add, t.Success)
	count("−%d", del, t.Danger)
}

// commitFileLabel 是提交里的一个文件：changeLabel，右边是行数和状态字母。
func commitFileLabel(set *workspace.Settings, ch git.Change, on func() bool) {
	changeLabel(set, ch, on, bodyFont)
	lineCounts(ch, on, 600)
	codeLetter(ch.Code, on)
}

// lineTotals 把几个文件的行数加起来。
func lineTotals(files []git.Change) (add, del int) {
	for _, f := range files {
		add += f.Add
		del += f.Del
	}
	return add, del
}
