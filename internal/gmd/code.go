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

// Open tells a block whose closing fence has not come: heavy renderers, as
// of diagrams, wait for it to close. Read in a binding, it follows the
// block.
func (b *CodeBlockView) Open() bool { return b.cs.open.Get() }

// Index is the block's in the Document, as it is now.
func (b *CodeBlockView) Index() int { return b.r.i }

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
	// list 是画着的几段，text 是代码，open 是还没写收尾的 ```；copied 是刚拷贝过。
	list   *wui.Signal[[]*codeChunk]
	text   *wui.Signal[string]
	open   *wui.Signal[bool]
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
		text: wui.NewSignal(""), open: wui.NewSignal(false), copied: wui.NewSignal(false)}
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
	r.code.open.Set(st.doc.Block(j).Open)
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

// DefaultCodeBlock builds a code block as views do without hooks: a box
// with the language and a copy button above the highlighted code.
func DefaultCodeBlock(b *CodeBlockView) wui.Element {
	th := &b.st.th
	tx := &b.st.o.Strings
	box := wui.Column().Style(codeBoxLook(th), s.Radius(th.CodeBlockRadius)).
		Role(wui.RoleGroup).Label(codeLabel(tx.or(tx.Code, "Code"), b.Language))
	return box.Children(func() {
		wui.Row().Style(s.Align(s.Center), s.Padding(em(th, 0.35), em(th, 0.4), 0, em(th, th.CodeBlockPadding))).Children(func() {
			wui.Text(b.Language).Style(s.FontSize(em(th, 0.8)), s.TextColor(th.Muted)).Unselectable()
			wui.Spacer()
			b.CopyButton()
		})
		b.Body()
	})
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

// CopyButton builds a button copying the block's code, which shows that
// it did for two seconds, and waits for a block being written to close.
func (b *CodeBlockView) CopyButton() wui.Element {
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
	btn := wui.ButtonBase().Label(tx.or(tx.CopyCode, "Copy code")).Disabled(cs.open).
		Style(s.Padding(em(th, 0.2), em(th, 0.45)), s.Radius(5), s.Gap(em(th, 0.3)), s.Hover(s.Background(th.Text.Alpha(0.08))),
			s.Disabled(s.Background(s.Transparent)))
	btn.OnClick(func() {
		c.WriteClipboard(cs.text.Peek())
		cs.copied.Set(true)
		stop()
		cancel = c.After(2*time.Second, func() { cs.copied.Set(false) })
	})
	return btn.Children(func() {
		size := em(th, 0.95)
		wui.Icon(func() *wui.SVG {
			if cs.copied.Get() {
				return checkIcon
			}
			return copyIcon
		}).Style(s.Width(size), s.Height(size), s.TextColor(th.Muted))
		wui.Text(func() string {
			if cs.copied.Get() {
				return tx.or(tx.Copied, "Copied")
			}
			return tx.or(tx.Copy, "Copy")
		}).Style(s.FontSize(em(th, 0.8)), s.TextColor(th.Muted))
	})
}

// Body builds the block's code, highlighted, selectable with the view's
// text, scrolling sideways unless Options.WrapCode.
func (b *CodeBlockView) Body() wui.Element {
	st := b.st
	th := &st.th
	pad := em(th, th.CodeBlockPadding)
	wrap := st.o.WrapCode
	return codeScroller(th, wrap, s.Padding(em(th, 0.25), pad, pad, pad), func() {
		wui.For(b.cs.list, func(ch *codeChunk) *codeChunk { return ch }, func(ch *codeChunk) {
			st.note(wui.Spans(ch.spans).Style(s.NoWrap(!wrap)), b.r, ch.first)
		})
	})
}

// codeScroller 是代码的字外面那两层：横着滚的一栏（wrap 时不滚）和里面留白的一栏。
func codeScroller(th *Theme, wrap bool, pad s.Attr, fill func()) wui.Element {
	outer := wui.Column().Style(codeTextLook(th))
	if !wrap {
		outer.Style(s.Overflow(s.ScrollX), s.Align(s.Start))
	}
	return outer.Children(func() {
		col := wui.Column().Style(pad)
		if !wrap {
			col.Style(s.NoShrink(true), s.Align(s.Start))
		}
		col.Children(fill)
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
	n := 1
	for k := range lines {
		n += 2 + len(toks[k])
	}
	out := make([]span, 0, n)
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

// highlightCode 按语言 lang 把源码分词上色（供未设样式的 HTML <pre><code> 复用）。
func highlightCode(code, lang string, th *Theme) []span {
	if code == "" {
		return []span{{text: " "}}
	}
	var tok text.Tokenizer
	if lang != "" {
		if l := highlight.LanguageNamed(lang); l != nil {
			tok = l.Tokenizer
		}
	}
	if tok == nil || th.CodeColors == nil {
		sp := span{text: code}
		if th.CodeColors != nil {
			sp.color = th.CodeColors.Text
		}
		return []span{sp}
	}
	lines := strings.Split(code, "\n")
	toks := make([][]text.Token, len(lines))
	state := uint64(0)
	for k, line := range lines {
		toks[k], state = tok.Tokenize(line, state, nil)
	}
	return codeSpans(lines, toks, th)
}
