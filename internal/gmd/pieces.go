package gmd

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/transfer"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
	"golang.org/x/net/html"
)

// Pieces 是一篇分成几段、每段一个视图（Options.ShareSelection）画的文档，选区由外面的列表管。没排着的段没有视图，
// 选区到不了它们：选到排着的头上、尾上，就是选到了整篇的头上、尾上，复制的时候没排着的照源码补上。
type Pieces struct {
	N      int
	View   func(i int) Blocks  // 画着第 i 段的视图，没排着是零值
	Source func(i int) string  // 第 i 段照文件里写的源码，段和段首尾相接
	Defs   func(string) string // 给一截源码接上它用到的链接引用定义
	Whole  func() string       // 整篇的源码
}

// pieceRun 是选区落在第 i 段里的那几截。
type pieceRun struct {
	i     int
	parts []wui.SelectedText
}

// runs 把选中的 parts 按段分开。没有哪一段认得的字（钩子画的）跟着前一截，开头的跟着后一截。
func (p Pieces) runs(parts []wui.SelectedText) []pieceRun {
	var out []pieceRun
	from, i := 0, 0
	for k, part := range parts {
		id := part.Element.ID()
		for j := i; j < p.N; j++ {
			if st := p.View(j).st; st == nil || !st.knows(id) {
				continue
			}
			if len(out) == 0 || j != i {
				if len(out) > 0 {
					out[len(out)-1].parts = parts[from:k]
					from = k
				}
				out = append(out, pieceRun{i: j})
			}
			i = j
			break
		}
	}
	if len(out) > 0 {
		out[len(out)-1].parts = parts[from:]
	}
	return out
}

// edges 是选区是不是从排着的头一个字起、到排着的最后一个字止。
func (p Pieces) edges(runs []pieceRun) (top, bottom bool) {
	if len(runs) == 0 {
		return false, false
	}
	first, last := runs[0], runs[len(runs)-1]
	a, b := first.parts[0], last.parts[len(last.parts)-1]
	silent := func(from, to int) bool { // 这几段里没有选得中的字
		for i := from; i < to; i++ {
			if st := p.View(i).st; st != nil && (len(st.elems) > 0 || len(st.nested) > 0) {
				return false
			}
		}
		return true
	}
	return a.Start == 0 && silent(0, first.i), b.End >= utf8.RuneCountInString(b.Text) && silent(last.i+1, p.N)
}

// All 是 parts 从排着的头一个字选到了最后一个字。
func (p Pieces) All(parts []wui.SelectedText) bool {
	top, bottom := p.edges(p.runs(parts))
	return top && bottom
}

// Copy 是选中的 parts 的文字和 Markdown；all 是要整篇，不管选中了什么。
func (p Pieces) Copy(parts []wui.SelectedText, all bool) (text, md string) {
	runs := p.runs(parts)
	if !all && len(runs) == 0 {
		var out []string
		for _, s := range parts {
			out = append(out, runeSlice(s.Text, s.Start, s.End))
		}
		text = strings.Join(out, "\n")
		return text, text
	}
	// 复制 from..to 这几段；cutTop、cutBottom 是从 from 的中间起、到 to 的中间止，不接着补没排着的
	from, to, cutTop, cutBottom := 0, p.N-1, false, false
	if !all {
		top, bottom := p.edges(runs)
		first, last := runs[0].i, runs[len(runs)-1].i
		if cutTop = !top || first == 0; cutTop {
			from = first
		}
		if cutBottom = !bottom || last == p.N-1; cutBottom {
			to = last
		}
	}
	var tb, mb strings.Builder
	gap := "" // 上一段和这一段之间，照源码
	for i := from; i <= to; i++ {
		k := slices.IndexFunc(runs, func(r pieceRun) bool { return r.i == i })
		src := p.Source(i)
		body := strings.TrimRight(src, "\r\n")
		t, m := "", body
		if k >= 0 && !all {
			st := p.View(i).st
			t = st.copyText(runs[k].parts)
			if cutTop && i == from || cutBottom && i == to {
				m = strings.TrimRight(st.copyMarkdown(runs[k].parts), "\r\n")
			}
		} else {
			t = plainText(p.Defs(src))
		}
		if t != "" {
			if tb.Len() > 0 {
				tb.WriteString("\n\n")
			}
			tb.WriteString(t)
		}
		mb.WriteString(gap)
		mb.WriteString(m)
		if gap = src[len(body):]; gap == "" {
			gap = "\n\n"
		}
	}
	if !cutTop && !cutBottom {
		return tb.String(), p.Whole()
	}
	return tb.String(), mb.String()
}

// Data 是放到剪贴板上的：文字、HTML 和 Markdown，同 viewState.copyData。
func (p Pieces) Data(parts []wui.SelectedText, all bool) transfer.Data {
	text, md := p.Copy(parts, all)
	return copiedData(text, md, parser.Default)
}

// Markdown 是"复制为 Markdown"放到剪贴板上的：什么都没选就是整篇。
func (p Pieces) Markdown(parts []wui.SelectedText, all bool) transfer.Data {
	_, md := p.Copy(parts, all || len(parts) == 0)
	return markdownData(md)
}

// plainText 是一段源码画出来的字，和选中整段再复制的一样：没排着的段没有元素可问。
func plainText(src string) string {
	st := &viewState{doc: parser.New(parser.Default)}
	st.doc.Set(src)
	d := st.doc
	var b strings.Builder
	prev := elemInfo{}
	put := func(i int, s string) {
		if s == "" {
			return
		}
		at := elemInfo{block: i}
		if b.Len() > 0 {
			b.WriteString(st.separator(prev, at))
		}
		b.WriteString(s)
		prev = at
	}
	for i := 1; i < d.Len(); i++ {
		switch bl := d.Block(i); bl.Kind {
		case parser.Paragraph, parser.Heading, parser.TableCell:
			put(i, plainInlines(d.Source(), d.Inlines(i)))
		case parser.CodeBlock, parser.MathBlock:
			put(i, strings.TrimSuffix(d.Lines(i), "\n"))
		case parser.HTMLBlock:
			put(i, plainHTML(d.Lines(i)))
		case parser.Quote:
			if bl.Alert != parser.NoAlert {
				put(i, bl.Alert.String())
			}
		}
	}
	return b.String()
}

// plainInlines 是一段行内的字。公式照源码，标签不出现。
func plainInlines(src string, in []parser.Inline) string {
	var b strings.Builder
	for k := range in {
		switch n := &in[k]; n.Kind {
		case parser.Text, parser.Code, parser.Mention, parser.Reference:
			b.WriteString(n.Text)
		case parser.Math:
			b.WriteString(src[n.Start:n.End])
		case parser.SoftBreak:
			b.WriteString(softBreak(in, k))
		case parser.LineBreak:
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// plainHTML 是一块 HTML 里的字：标签、<style>、<script> 不要，空白并成一个空格。
func plainHTML(src string) string {
	var words []string
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		switch {
		case n.Type == html.TextNode:
			words = append(words, strings.Fields(n.Data)...)
		case n.Data == "style" || n.Data == "script":
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for _, n := range fragment(src) {
		walk(n)
	}
	return strings.Join(words, " ")
}
