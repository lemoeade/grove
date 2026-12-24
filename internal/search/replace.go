package search

import (
	"bytes"
	"cmp"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// 替换：按搜索结果把匹配换掉。这里只算内容，不读写文件；读进来、写回去（或者改编辑器的缓冲区）归调用方。

// Edit 是一处替换：内容里 Start 到 End 的字节换成 Text。
type Edit struct {
	Start, End int
	Text       string
}

// KeepCase 是同样的条件，on 时换上去的字跟着每一处原来的大小写走（text.KeepCase）：Plan、Replace 和 Expand 都按它算。
func (m *Matcher) KeepCase(on bool) *Matcher {
	if m == nil || m.keepCase == on {
		return m
	}
	c := *m
	c.keepCase = on
	return &c
}

// Plan 算出把 ms（同一个文件里的匹配，搜的时候的位置）换成 repl 的改动，按位置排好、不重叠。
// 每一处先核对还在原位：这一行的预览没变，这里还是一处匹配（字面的字一样、整词时两边不是字；正则从这里起还能匹配、长度一样）。
// 对不上的（搜完之后文件改了）不换，算进 stale。正则的 repl 按 regexp.Expand 展开（$1、${name}、$$），字面的原样插进去；
// 高级正则先把整个 data 配一遍再按起点核对（advHits），超时的话一处都不换；
// data 多数行用 \r\n 或 \r 换行时（textenc.LineEnding：这个文件用的换行，状态栏显示的那种）repl 里的换行（\n、\r\n）写成那一种，
// 多数是 \n 的原样插进去；没有 \r\n 的 data（编辑器缓冲区）里跨行的匹配按 BufLen 核对。
func (m *Matcher) Plan(data []byte, ms []Match, repl string) (edits []Edit, stale int) {
	p := planner{Matcher: m, orig: data, data: m.Breaks(data), repl: repl, crlf: bytes.Contains(data, []byte("\r\n"))}
	if strings.Contains(repl, "\n") { // 没有换行的 repl 不用数 data 的换行（LineEnding 要把 data 看一遍）
		if eol := textenc.LineEnding(data); eol != "\n" {
			p.repl = strings.ReplaceAll(strings.ReplaceAll(repl, "\r\n", "\n"), "\n", eol)
		}
	}
	if m.lit.text == nil {
		p.norm = m.lf(p.data[textenc.BOMLen(data):])
	}
	if m.adv != nil {
		var err error
		if p.hits, err = m.advHits(data, p.norm, p.repl); err != nil {
			return nil, len(ms)
		}
	}
	ms = slices.Clone(ms)
	slices.SortFunc(ms, func(x, y Match) int { return cmp.Or(cmp.Compare(x.Line, y.Line), cmp.Compare(x.Col, y.Col)) })
	line, lineStart, end := 0, textenc.BOMLen(data), 0 // end 是上一处改到哪
	for _, mt := range ms {
		for lineStart >= 0 && line < mt.Line {
			i := bytes.IndexByte(p.data[lineStart:], '\n')
			if i < 0 {
				lineStart = -1 // 文件变短了，后面的行都没了
				break
			}
			lineStart += i + 1
			line++
		}
		text, span, ok := p.at(lineStart, mt)
		if s := lineStart + mt.Col; ok && s >= end {
			if m.keepCase {
				text = keepCase(p.data[s:s+span], text)
			}
			edits = append(edits, Edit{s, s + span, text})
			end = s + span
			continue
		}
		stale++
	}
	return edits, stale
}

// keepCase 是 text.KeepCase，found 是内容里的那一段。
func keepCase(found []byte, repl string) string { return text.KeepCase(string(found), repl) }

// planner 是一次 Plan 里核对每一处都要用的。
type planner struct {
	*Matcher
	orig []byte // 传进来的内容，展开 $1 时从它取
	data []byte // Breaks 过的 orig
	repl string
	crlf bool           // 用 \r\n 换行：是磁盘上的，匹配的长度是 Span；不然是编辑器缓冲区，长度是 BufLen
	norm lfText         // data 去掉 BOM 之后的，正则在它上面核对
	hits map[int]advHit // 高级正则的 advHits
	eol  lineEnds       // 同一行上的匹配共用找到的行尾
}

// at 核对 mt 还在原来的地方（lineStart 是它那一行的起点，-1 是没有这一行），返回它换成的文字和在内容里的长度。
func (p *planner) at(lineStart int, mt Match) (string, int, bool) {
	span := mt.Span
	if !p.crlf {
		span = mt.BufLen()
	}
	s, e := lineStart+mt.Col, lineStart+mt.Col+span
	if lineStart < 0 || mt.Col < 0 || span <= 0 || e > len(p.data) {
		return "", 0, false
	}
	if s > p.eol.at(p.data, lineStart) {
		return "", 0, false
	}
	if text, col, _ := matchPreview(p.data, lineStart, s, e, &p.eol); text != mt.Preview || col != mt.PreviewCol {
		return "", 0, false
	}
	if p.whole && !wordBounded(p.data, s, e) {
		return "", 0, false
	}
	if p.adv != nil {
		h, ok := p.hits[s]
		if !ok || h.span != span {
			return "", 0, false
		}
		return h.text, span, true
	}
	if p.re == nil {
		if span != len(p.lit.text) || !p.lit.in(p.data[s:e]) {
			return "", 0, false
		}
		return p.repl, span, true
	}
	bom := textenc.BOMLen(p.data)
	loc := p.matchAt(p.norm.text, p.norm.of(s-bom))
	p.norm.rawLoc(loc, bom)
	if loc == nil || loc[1]-loc[0] != span {
		return "", 0, false
	}
	if !p.expand {
		return p.repl, span, true
	}
	return string(p.re.Expand(nil, []byte(p.repl), p.orig, loc)), span, true
}

// Replace 把 data 里的 ms 换成 repl（先 Plan 核对），返回新的内容、换了几处、几处对不上没换。一处都没换时 out 就是 data。
func (m *Matcher) Replace(data []byte, ms []Match, repl string) (out []byte, done, stale int) {
	edits, stale := m.Plan(data, ms, repl)
	return Apply(data, edits), len(edits), stale
}

// Apply 按 edits（Plan 给的：排好、不重叠）改 data，只分配一次；没有改动时返回 data 本身。
func Apply(data []byte, edits []Edit) []byte {
	if len(edits) == 0 {
		return data
	}
	n := len(data)
	for _, e := range edits {
		n += len(e.Text) - (e.End - e.Start)
	}
	out, at := make([]byte, 0, n), 0
	for _, e := range edits {
		out = append(out, data[at:e.Start]...)
		out = append(out, e.Text...)
		at = e.End
	}
	return append(out, data[at:]...)
}

// Expand 是 mt 换成 repl 之后的文字，给结果的预览用。正则在 Preview 里从这一处起重新匹配一次再展开：
// 预览截过、或者匹配跨行时可能对不上，这时返回 repl 和 false（界面照原样画 repl）；字面的就是 repl。
// 高级正则在整条预览里从这一处起找（环视看得到前面的字），超过 previewTimeout 也当对不上。
// 保留大小写时按预览里的那几个字配（跨行的只看得到第一行那一段）。
func (m *Matcher) Expand(mt Match, repl string) (string, bool) {
	out, ok := m.expandIn(mt, repl)
	if end := mt.PreviewCol + mt.Len; ok && m.keepCase && mt.PreviewCol >= 0 && end >= mt.PreviewCol && end <= len(mt.Preview) {
		out = text.KeepCase(mt.Preview[mt.PreviewCol:end], out)
	}
	return out, ok
}

func (m *Matcher) expandIn(mt Match, repl string) (string, bool) {
	if !m.expand {
		return repl, true
	}
	if mt.PreviewCol < 0 || mt.PreviewCol > len(mt.Preview) {
		return repl, false
	}
	if m.adv != nil {
		hit, err := m.quick.FindStringMatchStartingAt(mt.Preview, mt.PreviewCol)
		if err != nil || hit == nil {
			return repl, false
		}
		loc, names := advLoc(hit)
		if loc[0] != mt.PreviewCol {
			return repl, false
		}
		return string(expandTemplate(nil, repl, mt.Preview, loc, names)), true
	}
	src := []byte(mt.Preview)
	loc := m.matchAt(src, mt.PreviewCol)
	if loc == nil {
		return repl, false
	}
	return string(m.re.Expand(nil, []byte(repl), src, loc)), true
}

// Find 是 data 里的全部匹配（最多 MaxMatches 处），填好行、列、预览；仓库和路径由调用方填。
// 替换完之后在内存里重搜改过的文件用它（编辑器里没保存的内容不在磁盘上）。
// 高级正则超时的话是空的。
func (m *Matcher) Find(data []byte) []Match {
	ms, _ := m.file(data, MaxMatches)
	return ms
}

// Inverse 是把 data 按 edits 改成的样子改回 data 的改动。
func Inverse(data []byte, edits []Edit) []Edit {
	back, delta := make([]Edit, len(edits)), 0
	for i, e := range edits {
		s := e.Start + delta
		back[i] = Edit{s, s + len(e.Text), string(data[e.Start:e.End])}
		delta += len(e.Text) - (e.End - e.Start)
	}
	return back
}

// Shift 是 data 里 line:col 那一处在按 edits 改成 out 之后的行和列；它落在被换掉的那一段里时 ok 为假。
// 行按 \n 数，两边要先过 Breaks。
func Shift(data, out []byte, edits []Edit, line, col int) (int, int, bool) {
	off := textenc.BOMLen(data)
	for ; line > 0; line-- {
		i := bytes.IndexByte(data[off:], '\n')
		if i < 0 {
			return 0, 0, false
		}
		off += i + 1
	}
	off += col
	delta := 0
	for _, e := range edits {
		if e.Start > off {
			break
		}
		if e.End > off {
			return 0, 0, false
		}
		delta += len(e.Text) - (e.End - e.Start)
	}
	off += delta
	if off < 0 || off > len(out) {
		return 0, 0, false
	}
	start := textenc.BOMLen(out)
	n := bytes.Count(out[start:off], []byte("\n"))
	if i := bytes.LastIndexByte(out[:off], '\n'); i >= start {
		start = i + 1
	}
	return n, off - start, true
}
