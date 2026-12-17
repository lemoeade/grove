package ui

import (
	"path"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是列表行上几处共用的小零件：展开的箭头、仓库圆点、git 状态字母，和一项变更的名字、目录、行数
// （Git 栏、文件树、右栏历史都用）。on（listLook.on）是"这一行现在画在实心的强调色底上"，nil 是从不。

// mutedText 是行上次要的字（目录、时间、个数）的颜色：次级色，在强调色底上是淡一点的 AccentText。
func mutedText(on func() bool) s.Attr {
	return onColor(on, theme().TextMuted, theme().AccentText.Alpha(0.75))
}

// chevron 是目录 / 仓库行前面可以点的箭头，16 见方，图标 size（文件树 iconTool，别处 iconRow），字色 color；
// name 是目录或仓库的名字，读屏念"展开 name" / "收起 name"。点在它上面不算点了这一行。
func chevron(size float32, open func() bool, name string, color s.Attr, toggle func()) wui.Element {
	on := read(open)
	// 光标保持箭头（VS Code、访达都是）
	b := wui.Box().Style(s.Width(16), s.Height(16), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true))
	b.Children(func() { foldArrow(size, on.Get).Style(color) })
	return b.Label(foldName(name, on.Get)).OnClick(toggle)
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

// repoColor 是仓库的颜色（文件树、Git 栏的仓库行、"所有仓库"的历史、终端标签、起始页上的圆点和胶囊）：按仓库在工作区里的顺序
// 在灰蓝、灰绿、灰沙、灰紫、灰玫、灰青六个之间轮换。
func repoColor(repos []*app.Repo, t *wui.Theme, r *app.Repo) style.Color {
	light := [...]style.Color{
		style.RGB(0x6f, 0x86, 0xa0),
		style.RGB(0x7f, 0xa3, 0x93),
		style.RGB(0xb7, 0x9a, 0x73),
		style.RGB(0x92, 0x86, 0xa8),
		style.RGB(0xa7, 0x80, 0x8f),
		style.RGB(0x6f, 0x9a, 0xa0),
	}
	dark := [...]style.Color{
		style.RGB(0x8f, 0xa4, 0xbc),
		style.RGB(0x86, 0xb0, 0x9d),
		style.RGB(0xc9, 0xab, 0x82),
		style.RGB(0xa7, 0x9c, 0xc0),
		style.RGB(0xc5, 0x9a, 0xab),
		style.RGB(0x86, 0xb3, 0xb8),
	}
	return pick(t, light, dark)[max(0, slices.Index(repos, r))%len(light)]
}

// histDotD 是仓库圆点的直径。
const histDotD = 7

// repoTone 是 wsp 里仓库 r 的颜色（repoColor），挪了、移除了前面的仓库跟着换。
func repoTone(wsp *app.Workspace, r *app.Repo) *wui.Memo[style.Color] {
	t := theme()
	return read(func() style.Color { return repoColor(wsp.Repos, t, r) })
}

// repoDot 是仓库行、"所有仓库"视图每行左边 7 px 的仓库圆点（悬停是仓库的路径）。
func repoDot(wsp *app.Workspace, r *app.Repo, on func() bool) {
	t, tone := theme(), repoTone(wsp, r)
	wui.Box().Style(s.Width(histDotD), s.Height(histDotD), s.Radius(histDotD/2), s.NoShrink(true), s.Background(func() s.Color {
		if on != nil && on() {
			return t.AccentText
		}
		return tone.Get()
	})).Tooltip(r.Name + "\n" + r.Root)
}

// codeLetter 是文件树和 Git 栏行末的 git 状态字母（M / A / ? …），在强调色底上（on）是白的。
func codeLetter(code byte, on func() bool) {
	wui.Text(string(code)).Style(s.Font(mono()), s.FontSize(sideSub), s.FontWeight(700), onAccentText(on, codeColor(theme(), code)), s.NoShrink(true))
}

// changeLabel 是一项变更的文件图标（和文件树同一个）、文件名和目录（或重命名前的路径）。它撑满这一行：
// 接着画的东西靠右。状态字母 codeLetter 在行尾，由调用的人画，变更行悬停时让给按钮。
func changeLabel(set *workspace.Settings, ch git.Change, on func() bool, size float32) {
	fileGlyph(set, ch.Path, on).Style(s.NoShrink(true))
	pathLabel(ch, on, size)
}

// pathLabel 是 changeLabel 去掉图标：文件名、子模块标记、目录（或重命名前的路径）。整个未跟踪的目录
// （git status 给的是 "scripts/"）名字写成 "scripts/"，后面是它的上级目录。
// 文件名优先：路径的基准宽是 0，只分文件名剩下的地方，放不下先缩路径；文件名比整行还长时才自己截断。
func pathLabel(ch git.Change, on func() bool, size float32) {
	dir, base := path.Split(strings.TrimSuffix(ch.Path, "/"))
	if strings.HasSuffix(ch.Path, "/") {
		base += "/"
	}
	wui.Text(base).Style(s.FontSize(size), oneLine(), s.Shrink(1))
	if ch.Sub != "" {
		tip := i18n.T("子模块：父仓库里记的是它的一次提交")
		if sub := git.SubText(ch.Sub); sub != "" {
			tip = i18n.Tf("子模块：%s", sub)
		}
		pill(i18n.T("子模块"), theme().TextMuted, on).Tooltip(tip)
	}
	rest := strings.TrimSuffix(dir, "/")
	if ch.Orig != "" {
		rest = "← " + ch.Orig
	}
	if rest == "" {
		wui.Spacer()
		return
	}
	// 裁在一个盒子里：一点地方都不剩时 Text 还会画出一个"…"，跟在截断的文件名后面成了两个
	box := wui.Box().Style(s.Basis(0), s.Grow(1), s.MinWidth(0), s.Overflow(s.Clip))
	room := box.Size() // Basis(0) Grow(1)：宽度是文件名剩下的地方，和写了什么无关
	box.Children(func() {
		wui.Text(func() string {
			if ch.Orig != "" {
				return rest
			}
			return midDir(rest, room.Get().Width)
		}).Style(s.FontSize(sideSub), mutedText(on), oneLine(), s.Shrink(1))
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
	fits := func(p string) bool { return wui.ShapeText(p, s.FontSize(sideSub), 0).Width <= w }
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

// lineCounts 是提交里的文件行右边的 +12 −3（diff-tree --numstat），二进制是灰的"二进制"，是 0 的一边不画。
func lineCounts(ch git.Change, on func() bool, weight s.Weight) {
	t := theme()
	if ch.Binary {
		wui.Text(i18n.T("二进制")).Style(s.FontSize(sideSub), mutedText(on), s.SingleLine(true), s.NoShrink(true))
		return
	}
	count := func(format string, n int, c s.Color) {
		if n > 0 {
			wui.Textf(format, n).Style(s.Font(mono()), s.FontSize(sideSub), s.FontWeight(weight), onAccentText(on, c), s.SingleLine(true), s.NoShrink(true))
		}
	}
	count("+%d", ch.Add, t.Success)
	count("−%d", ch.Del, t.Danger)
}

// commitFileLabel 是提交里的一个文件：changeLabel，右边是行数和状态字母。
func commitFileLabel(set *workspace.Settings, ch git.Change, on func() bool) {
	changeLabel(set, ch, on, sideFont())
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
