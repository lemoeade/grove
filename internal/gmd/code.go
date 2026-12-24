package gmd

import (
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/highlight"
	"github.com/lemoeade/grove/internal/text"
)

// CodeBlockView is a code block as Options.CodeBlock and Options.Code make
// it.
type CodeBlockView struct {
	// Language is the language its fence names, as "go", and Info the
	// whole info string after the fence, as the block was made.
	Language, Info string

	st *viewState
	r  *blockRow
	cs *codeState
}

// Code returns the block's code, its lines ending with newlines: read in a
// binding, it follows the block as it changes.
func (b *CodeBlockView) Code() string { return b.cs.text.Get() }

// codeState is what a view keeps of a code block: the tokens of its lines
// and the spans of its chunks of lines, to highlight only what changed.
type codeState struct {
	lang   string
	tok    text.Tokenizer
	thRev  uint64
	lines  []string
	ends   []uint64
	toks   [][]text.Token
	chunks []*codeChunk
	// list 是画着的几段，text 是代码；copied 是刚拷贝过。
	list   *wui.Signal[[]*codeChunk]
	text   *wui.Signal[string]
	copied *wui.Signal[bool]
}

// codeChunk is chunkLines lines of a code block, laid out as one text, so
// that an edit lays out only the chunks it touches anew.
type codeChunk struct {
	first int // 从第几行起
	spans *wui.Signal[[]wui.Span]
	ok    bool
}

const chunkLines = 32

func newCodeState(lang string) *codeState {
	cs := &codeState{lang: lang, list: wui.NewSignalFunc[[]*codeChunk](nil, slices.Equal),
		text: wui.NewSignal(""), copied: wui.NewSignal(false)}
	if l := highlight.LanguageNamed(lang); l != nil && lang != "" {
		cs.tok = l.Tokenizer
	}
	return cs
}

// syncCode 让代码块的状态跟着第 j 块（围栏后面那一串在 blockKey 里，换了语言是另一行）。
func (st *viewState) syncCode(r *blockRow, j int) {
	if r.code == nil {
		r.code = newCodeState(st.doc.Block(j).Language())
	}
	r.code.text.Set(st.doc.Lines(j))
	st.highlight(r.code, j)
}

// codeBlock builds a code block, through the hooks of the options.
func (st *viewState) codeBlock(r *blockRow) {
	cb := &CodeBlockView{Language: r.code.lang, Info: r.key.info, st: st, r: r, cs: r.code}
	switch f := st.o.Code[cb.Language]; {
	case f != nil:
		f(cb)
	case st.o.CodeBlock != nil:
		st.o.CodeBlock(cb)
	default:
		DefaultCodeBlock(cb)
	}
}

// DefaultCodeBlock 画没有钩子接手的代码块：一个框，里面是上了色的代码；语言在右上角，指针在块里时换成复制按钮。
// 框和字一样宽，最长的一行放不下才跟着变宽（Fit）。
func DefaultCodeBlock(b *CodeBlockView) wui.Element {
	th := &b.st.th
	tx := &b.st.o.Strings
	return b.Fit(func() {
		wui.Column().Style(codeBoxLook(th), s.Radius(th.CodeBlockRadius)).Group().
			Role(wui.RoleGroup).Label(codeLabel(tx.or(tx.Code, "Code"), b.Language)).Children(func() {
			b.Body()
			b.corner()
		})
	})
}

// Fit 是一栏靠左的东西：至少和字一样宽，里面的更宽时跟着宽，最多占满。字不限宽（Options.TextWidth 是 0）时占满。
func (b *CodeBlockView) Fit(fill func()) wui.Element {
	st, r := b.st, b.r
	if st.o.TextWidth <= 0 {
		return wui.Column().Style(s.AlignSelf(s.Stretch)).Children(fill)
	}
	return wui.Column().Style(s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100))).Children(func() {
		wui.Box().Style(s.Height(0), s.Width(func() float32 { return st.o.TextWidth - st.inset(r) }), s.MaxWidth(s.Percent(100)))
		fill()
	})
}

// TextColumn 把 Fit 里的一段字限在字的那一栏里：长了在那里换行，不把这一栏撑宽。
func (b *CodeBlockView) TextColumn() s.Attr {
	st, r := b.st, b.r
	if st.o.TextWidth <= 0 {
		return s.Attr{}
	}
	return s.MaxWidth(func() float32 { return st.o.TextWidth - st.inset(r) })
}

// codeBoxLook 是代码块外框的样子（圆角另给），codeTextLook 是里面的字。
func codeBoxLook(th *Theme) s.Attr {
	return s.Of(s.Background(th.CodeBlockBackground), s.BorderWidth(1), s.BorderColor(th.CodeBlockBorder), s.AlignSelf(s.Stretch), s.Overflow(s.Clip))
}

func codeTextLook(th *Theme) s.Attr {
	return s.Of(s.AlignSelf(s.Stretch), s.Font(th.CodeFont), s.FontSize(em(th, th.CodeSize)), s.LineHeight(th.CodeLineHeight))
}

func codeLabel(code, lang string) string {
	if lang == "" {
		return code
	}
	return code + ", " + lang
}

var (
	copyIcon  = wui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3"><rect x="5.5" y="5.5" width="8" height="8" rx="1.6"/><path d="M10.5 3.6V3.2A1.7 1.7 0 0 0 8.8 1.5H4.2A1.7 1.7 0 0 0 2.5 3.2v4.6a1.7 1.7 0 0 0 1.7 1.7h.4"/></svg>`))
	checkIcon = wui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M3.5 8.5l3 3 6-7"/></svg>`))
)

// corner 是代码块的右上角：平时是语言名，指针移进来、键盘停在里面时换成复制按钮。按钮一直在，读屏的随时找得到。
// 它盖在代码上面，所以有不透明的底；代码右边留出这么宽（cornerWidth），滚到头什么都不挡。
func (b *CodeBlockView) corner() {
	st := b.st
	th := &st.th
	line := em(th, th.CodeSize) * th.CodeLineHeight
	size := em(th, cornerSize)
	top := em(th, th.CodeBlockPadding) + (line-size)/2
	bg := th.CodeBlockBackground.Over(st.backdrop())
	place := s.Of(s.Position(s.Absolute), s.Top(top), s.Right(em(th, 0.45)), s.Height(size), s.Background(bg), s.Radius(5))
	fade := func(rest, over float32) s.Attr {
		return s.Of(s.Opacity(rest), s.GroupHover(s.Opacity(over)), s.GroupFocusWithin(s.Opacity(over)))
	}
	if b.Language != "" {
		wui.Row().Style(place, fade(1, 0), s.Align(s.Center), s.Padding(0, em(th, 0.45))).Children(func() {
			wui.Text(b.Language).Style(s.FontSize(em(th, 0.8)), s.TextColor(th.Muted)).Unselectable()
		})
	}
	b.copyButton().Style(place, fade(0, 1), s.Width(size), s.Align(s.Center), s.Justify(s.Center))
}

const cornerSize = 1.6 // 右上角复制按钮的边长，em

// cornerWidth 是右上角占多宽。
func (b *CodeBlockView) cornerWidth() float32 {
	th := &b.st.th
	w := em(th, cornerSize)
	if b.Language != "" {
		w = max(w, b.st.measure([]span{{b.Language, look{font: th.Font, size: em(th, 0.8)}}}, "")+em(th, 0.9))
	}
	return w + em(th, 0.45)
}

// copyButton 是复制这一块代码的按钮，点了打两秒钟的勾。
func (b *CodeBlockView) copyButton() wui.Element {
	c := wui.Current()
	th := &b.st.th
	cs := b.cs
	tx := &b.st.o.Strings
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
		}
	}
	wui.OnCleanup(stop)
	label := func() string {
		if cs.copied.Get() {
			return tx.or(tx.Copied, "Copied")
		}
		return tx.or(tx.CopyCode, "Copy code")
	}
	btn := wui.ButtonBase().Label(label).Tooltip(label)
	btn.OnClick(func() {
		c.WriteClipboard(cs.text.Peek())
		cs.copied.Set(true)
		stop()
		cancel = c.After(2*time.Second, func() { cs.copied.Set(false) })
	})
	return btn.Children(func() {
		size := em(th, 0.95)
		wui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.Hover(s.Background(th.Text.Alpha(0.08)))).Children(func() {
			wui.Icon(func() *wui.SVG {
				if cs.copied.Get() {
					return checkIcon
				}
				return copyIcon
			}).Style(s.Width(size), s.Height(size), s.TextColor(th.Muted))
		})
	})
}

// Body builds the block's code, highlighted, selectable with the view's
// text, scrolling sideways.
func (b *CodeBlockView) Body() wui.Element {
	st := b.st
	th := &st.th
	pad := em(th, th.CodeBlockPadding)
	return codeScroller(th, s.Padding(pad, max(pad, b.cornerWidth()), pad, pad), func() {
		wui.For(b.cs.list, func(ch *codeChunk) *codeChunk { return ch }, func(ch *codeChunk) {
			st.note(wui.Spans(ch.spans).Style(s.NoWrap(true)), b.r, ch.first)
		})
	})
}

// codeScroller 是代码的字外面那两层：横着滚的一栏和里面留白的一栏。
func codeScroller(th *Theme, pad s.Attr, fill func()) wui.Element {
	return wui.Column().Style(codeTextLook(th), s.Overflow(s.ScrollX), s.Align(s.Start)).Children(func() {
		wui.Column().Style(pad, s.NoShrink(true), s.Align(s.Start)).Children(fill)
	})
}

// highlight tokenizes the lines of code block i that changed, and makes
// the spans of the chunks they are in anew.
func (st *viewState) highlight(cs *codeState, i int) {
	d := st.doc
	n := d.LineCount(i)
	want := max(1, (n+chunkLines-1)/chunkLines)
	// The first line that differs from those tokenized.
	k0 := 0
	for k0 < n && k0 < len(cs.lines) {
		line, _ := d.Line(i, k0)
		if line != cs.lines[k0] {
			break
		}
		k0++
	}
	themed := cs.thRev == st.thRev
	cs.thRev = st.thRev
	if themed && k0 == n && len(cs.lines) == n && len(cs.chunks) == want {
		return
	}
	cs.lines, cs.ends, cs.toks = cs.lines[:k0], cs.ends[:k0], cs.toks[:k0]
	state := uint64(0)
	if k0 > 0 {
		state = cs.ends[k0-1]
	}
	for k := k0; k < n; k++ {
		line, _ := d.Line(i, k)
		var toks []text.Token
		if cs.tok != nil {
			toks, state = cs.tok.Tokenize(line, state, nil)
		}
		cs.lines = append(cs.lines, line)
		cs.ends = append(cs.ends, state)
		cs.toks = append(cs.toks, toks)
	}
	for len(cs.chunks) < want {
		cs.chunks = append(cs.chunks, &codeChunk{first: len(cs.chunks) * chunkLines, spans: wui.NewSignalFunc[[]wui.Span](nil, nil)})
	}
	cs.chunks = cs.chunks[:want]
	for k, ch := range cs.chunks {
		if themed && k < k0/chunkLines && ch.ok {
			continue
		}
		last := min(ch.first+chunkLines, n)
		ch.spans.Set(uiSpans(codeSpans(cs.lines[min(ch.first, n):last], cs.toks[min(ch.first, n):last], &st.th)))
		ch.ok = true
	}
	if !slices.Equal(cs.list.Peek(), cs.chunks) {
		cs.list.Set(slices.Clone(cs.chunks))
	}
}

// codeSpans 是几行代码按分词上色以后的字，行间是换行；一个字也没有的是一个空格（占住一行高）。
func codeSpans(lines []string, toks [][]text.Token, th *Theme) []span {
	var out []span
	cc := th.CodeColors
	var plain look
	if cc != nil {
		plain.color = cc.Text
	}
	for l, line := range lines {
		if l > 0 {
			out = append(out, span{text: "\n"})
		}
		start := 0
		for _, t := range toks[l] {
			end := min(t.End, len(line))
			if end > start && cc != nil {
				out = append(out, span{line[start:end], tokenLook(cc, t.Kind)})
				start = end
			}
		}
		if start < len(line) {
			out = append(out, span{line[start:], plain})
		}
	}
	if len(out) == 0 {
		out = append(out, span{text: " "})
	}
	return out
}

// highlightCode 是语言 lang 的一段代码上好色的字（HTML 的 <pre> 用）。
func highlightCode(code, lang string, th *Theme) []span {
	lines := strings.Split(code, "\n")
	toks := make([][]text.Token, len(lines))
	if l := highlight.LanguageNamed(lang); lang != "" && l != nil && l.Tokenizer != nil {
		state := uint64(0)
		for k, line := range lines {
			toks[k], state = l.Tokenizer.Tokenize(line, state, nil)
		}
	}
	return codeSpans(lines, toks, th)
}
