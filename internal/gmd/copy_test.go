package gmd

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/transfer"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// selectAll 在 Tester 里点一下 s 那段字，再全选。
func selectAll(t *testing.T, tt *wui.Tester, s string) {
	t.Helper()
	r := find(t, tt, s)
	tt.ClickAt(r.X+2, r.Y+r.H/2)
	tt.Command("selectAll")
}

// ink 是 r 这一块里画了字的横向范围（点）：和左上角底色不一样的像素最左、最右在哪。Find 给的是整个元素的框，
// 段落的框占满一栏宽，要按字落在哪儿拖选得先量出字有多宽。
func ink(tt *wui.Tester, r wui.Rect) (x0, x1 float32) {
	img := tt.Image()
	s := scaleOf(tt)
	bg := img.RGBAAt(int(r.X*s), int(r.Y*s))
	lo, hi := -1, -1
	for y := int(r.Y * s); y < int((r.Y+r.H)*s); y++ {
		for x := int(r.X * s); x < int((r.X+r.W)*s); x++ {
			c := img.RGBAAt(x, y)
			d := int(c.R) - int(bg.R) + int(c.G) - int(bg.G) + int(c.B) - int(bg.B)
			if d < -60 || d > 60 {
				if lo < 0 || x < lo {
					lo = x
				}
				hi = max(hi, x)
			}
		}
	}
	return float32(lo) / s, float32(hi+1) / s
}

// drag 在 r 这一行从字宽的 from 拖到 to（0 是字头，1 是字尾）。
func drag(tt *wui.Tester, r wui.Rect, from, to float32) {
	x0, x1 := ink(tt, r)
	y := r.Y + r.H/2
	tt.Press(x0+(x1-x0)*from, y)
	tt.Move(x0+(x1-x0)*to, y)
	tt.Release(x0+(x1-x0)*to, y)
}

// 全选复制成纯文本：块之间空一行，紧凑列表的项、代码块的行之间一个换行，表格的格之间 Tab、行之间换行；
// 标题的 #、强调的 ** 这些记号不要。
func TestCopyText(t *testing.T) {
	src := "# Title\n\nFirst **para** with `code`.\n\n- one\n- two\n\n1. a\n\n2. b\n\n```\nx := 1\ny := 2\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |\n| 3 | 4 |\n\n> quoted\n"
	tt := show(t, src, nil, testW, 900, false)
	selectAll(t, tt, "Title")
	tt.Command("copy")
	want := "Title\n\nFirst para with code.\n\none\ntwo\n\na\n\nb\n\nx := 1\ny := 2\n\na\tb\n1\t2\n3\t4\n\nquoted"
	if got := tt.Clipboard(); got != want {
		t.Errorf("复制的纯文本：\n得到 %q\n应为 %q", got, want)
	}
}

// 复制时剪贴板上有三种：纯文本、HTML（由复制的 Markdown 重新渲染）和 Markdown 源码。
func TestCopyData(t *testing.T) {
	src := "Some **bold** and [a link](https://example.com).\n"
	tt := show(t, src, nil, testW, 300, false)
	selectAll(t, tt, "Some bold and a link.")
	tt.Command("copy")
	d := tt.ClipboardData()
	read := func(f transfer.Format) string {
		b, err := d.Read(f)
		if err != nil {
			t.Fatalf("剪贴板上没有 %v：%v（有 %v）", f, err, d.Formats())
		}
		return string(b)
	}
	if got := read(transfer.Text); got != "Some bold and a link." {
		t.Errorf("纯文本 = %q", got)
	}
	if got := read(transfer.Markdown); got != strings.TrimSuffix(src, "\n") {
		t.Errorf("Markdown = %q", got)
	}
	html := read(transfer.HTML)
	for _, want := range []string{`<meta charset="utf-8">`, "<strong>bold</strong>", `<a href="https://example.com">a link</a>`} {
		if !strings.Contains(html, want) {
			t.Errorf("HTML 里没有 %q：%q", want, html)
		}
	}
}

// ⇧⌘C 复制成 Markdown：全选时是整篇源码（去掉结尾的换行），剪贴板上纯文本和 Markdown 两种都是源码。
func TestCopyAsMarkdown(t *testing.T) {
	src := "# Title\n\nFirst **para**.\n\n- one\n- [two](x.md)\n\n| a | b |\n|---|---|\n| 1 | 2 |\n"
	tt := show(t, src, nil, testW, 600, false)
	selectAll(t, tt, "Title")
	tt.Key(wui.Cmd|wui.Shift, wui.KeyC)
	want := strings.TrimSuffix(src, "\n")
	if got := tt.Clipboard(); got != want {
		t.Errorf("复制成 Markdown：\n得到 %q\n应为 %q", got, want)
	}
	if b, err := tt.ClipboardData().Read(transfer.Markdown); err != nil || string(b) != want {
		t.Errorf("Markdown 那一种：%q %v", b, err)
	}
}

// 从强调、行内代码中间拖到段尾，复制成 Markdown 时补上被切掉的开头记号。
func TestCopyMarkdownPartial(t *testing.T) {
	cases := []struct {
		src, text string
		prefix    string
		suffix    string
	}{
		{"Some **bold text**", "Some bold text", "**", "text**"},
		{"Some `inline code`", "Some inline code", "`", "code`"},
		{"Some ~~gone away~~", "Some gone away", "~~", "away~~"},
		{"Some [linked text](https://e.com)", "Some linked text", "[", "text](https://e.com)"},
		{"Some ***both kinds***", "Some both kinds", "***", "kinds***"},
	}
	for _, c := range cases {
		tt := show(t, c.src, nil, testW, 300, false)
		// 从字尾外面往回拖到第二个词中间（在链接上按下是点链接，不是选字）
		drag(tt, find(t, tt, c.text), 1.02, 0.6)
		tt.Key(wui.Cmd|wui.Shift, wui.KeyC)
		got := tt.Clipboard()
		if !strings.HasPrefix(got, c.prefix) || !strings.HasSuffix(got, c.suffix) || strings.Contains(got, "Some") {
			t.Errorf("%q 拖选后半截：复制成 Markdown 得到 %q，应以 %q 开头、%q 结尾", c.src, got, c.prefix, c.suffix)
		}
	}
}

// 行内公式画成一块（InlineMath 给的），复制纯文本时换回 $…$ 源码。
func TestCopyInlineMath(t *testing.T) {
	o := &Options{InlineMath: func(tex string, size float32) (InlineObject, bool) {
		return InlineObject{Width: 30, Height: size, Depth: 2, Draw: func(p *wui.Painter, r wui.Rect) {}}, true
	}}
	src := "Area $$\\pi r^2$$ here.\n"
	tt := show(t, src, o, testW, 300, false)
	selectAll(t, tt, "Area \uFFFC here.")
	tt.Command("copy")
	if got := tt.Clipboard(); got != "Area $$\\pi r^2$$ here." {
		t.Errorf("行内公式复制成 %q", got)
	}
}

// 跨块拖选复制纯文本：上一段的后半截和下一段的前半截之间空一行。
func TestCopyAcrossBlocks(t *testing.T) {
	tt := show(t, "alpha beta\n\ngamma delta\n", nil, testW, 300, false)
	a, b := find(t, tt, "alpha beta"), find(t, tt, "gamma delta")
	ax0, ax1 := ink(tt, a)
	bx0, bx1 := ink(tt, b)
	tt.Press(ax0+(ax1-ax0)*0.7, a.Y+a.H/2)
	tt.Move(bx0+(bx1-bx0)*0.3, b.Y+b.H/2)
	tt.Release(bx0+(bx1-bx0)*0.3, b.Y+b.H/2)
	tt.Command("copy")
	got := tt.Clipboard()
	if !strings.Contains(got, "eta\n\nga") || strings.Contains(got, "alpha") || strings.Contains(got, "delta") {
		t.Errorf("跨块复制 = %q", got)
	}
}

// 选区头尾是视图自己不认得来源的字（Block 钩子画的 front matter 卡片、没读好的图）时，⇧⌘C 跳过它们照样复制成 Markdown，
// 不退回纯文本；提示块的标题是视图自己写的，来源是 > [!NOTE] 那一行。
func TestCopyMarkdownHookedEnds(t *testing.T) {
	hook := &Options{Block: func(c *wui.Context, d *parser.Document, i int) bool {
		if b := d.Block(i); b.Kind == parser.CodeBlock && b.Language() == "meta" {
			wui.Text(c, "META "+strings.TrimSpace(d.Lines(i)))
			return true
		}
		return false
	}}
	cases := []struct {
		name, src, click, want string
		o                      *Options
	}{
		{"钩子画的块在头尾", "```meta\nk: v\n```\n\n# Title\n\nSome **bold**.\n\n```meta\nend\n```\n", "Title", "# Title\n\nSome **bold**.", hook},
		{"提示块在开头", "> [!NOTE]\n> Be **careful**.\n\nAfter *this*.\n", "After this.", "> [!NOTE]\n> Be **careful**.\n\nAfter *this*.", nil},
		{"提示块在结尾", "Before *this*.\n\n> [!WARNING]\n> Mind **it**.\n", "Before this.", "Before *this*.\n\n> [!WARNING]\n> Mind **it**.", nil},
	}
	for _, c := range cases {
		tt := show(t, c.src, c.o, testW, 600, false)
		selectAll(t, tt, c.click)
		tt.Key(wui.Cmd|wui.Shift, wui.KeyC)
		if got := tt.Clipboard(); got != c.want {
			t.Errorf("%s：复制成 Markdown\n得到 %q\n应为 %q", c.name, got, c.want)
		}
	}
}

// 嵌在块里、共用选区的视图（<details> 的正文、大文件的一段）复制成纯文本时按它自己的块拼：表格的格之间 Tab、
// 段落之间空一行，和外面的块之间也空一行（以前它的字外面不认识，一律一个换行）。
func TestCopyTextNested(t *testing.T) {
	inner := "| a | b |\n|---|---|\n| 1 | 2 |\n\nP1\n\nP2\n"
	o := &Options{Code: map[string]func(c *wui.Context, b *CodeBlockView){
		"inner": func(c *wui.Context, b *CodeBlockView) { View(c, inner, &Options{ShareSelection: true}) },
	}}
	tt := show(t, "Intro\n\n```inner\nx\n```\n\nOutro\n", o, testW, 600, false)
	selectAll(t, tt, "Intro")
	tt.Command("copy")
	want := "Intro\n\na\tb\n1\t2\n\nP1\n\nP2\n\nOutro"
	if got := tt.Clipboard(); got != want {
		t.Errorf("复制的纯文本：\n得到 %q\n应为 %q", got, want)
	}
}

// <br> 记录实际源码偏移并保留所在链接与样式：复制含 <br> 的段落/链接时不会错从字节 0（文档开头）截起。
func TestCopyBrCoordinatesAndLink(t *testing.T) {
	src := "# Heading\n\nAlpha<br>Beta and [LinkA<br>LinkB](https://example.com)\n"
	d := parser.New(parser.Default)
	d.Set(src)
	// 找到正文段落块
	block := -1
	for i := 1; i < d.Len(); i++ {
		if d.Block(i).Kind == parser.Paragraph {
			block = i
			break
		}
	}
	if block < 0 {
		t.Fatal("没有段落")
	}
	var sb spanBuilder
	sb.d = d
	th := markdown.DefaultTheme(wui.LightTheme())
	sb.th = th
	sb.block = block
	var p para
	sb.build(&p, spanStyle{})

	// 段落里每个 runMark 的 src 都必须 >= 段落起点（绝不能是 0）
	paraStart := d.Block(block).Start
	if paraStart == 0 {
		t.Fatal("段落不应在字节 0")
	}
	for _, m := range p.marks {
		if m.src < paraStart || m.end < m.src {
			t.Errorf("<br> 的 runMark 坐标错误：%+v（段落起于 %d）", m, paraStart)
		}
	}
	// [LinkA<br>LinkB] 里的 <br> 应留在同一个链接 piece 里（整个段落只有：plain "Alpha\nBeta and " + link "LinkA\nLinkB"）
	linkPieces := 0
	for _, pc := range p.pieces {
		if pc.link >= 0 {
			linkPieces++
		}
	}
	if linkPieces != 1 {
		t.Errorf("链接里的 <br> 不应把链接拆成多段：linkPieces=%d", linkPieces)
	}

	// 验证 sourceAt 在 <br> 位置（rune 5）返回 <br> 的实际偏移而非 0
	brOff := strings.Index(src, "<br>")
	if got := p.sourceAt(src, 5, false); got != brOff {
		t.Errorf("sourceAt(<br>, start) = %d，应为 %d", got, brOff)
	}
	if got := p.sourceAt(src, 6, true); got != brOff+len("<br>") {
		t.Errorf("sourceAt(<br>后, end) = %d，应为 %d", got, brOff+len("<br>"))
	}
}
