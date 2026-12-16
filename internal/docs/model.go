package docs

import (
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/linediff"
	"github.com/lemoeade/grove/internal/text"
)

// 编辑模型：文件标签的光标、选择、只读、诊断和编辑器选项，Grove 自己记（不靠 mygo 的 editor.State）。画的是 ui 的
// ged 编辑器，ged 改了光标推过来、App 挪了光标 ged 下一帧拉过去（ui/gedfile.go 的 edPull / edPush）。
//
// 位置都是缓冲区的字节偏移，记着是按哪一版文字算的（rev / ver）。之后缓冲区被别处改了（格式化、重命名、撤销、
// 语言服务器的编辑……），读的时候拿那一版和现在的比出改了哪一段（前后相同的部分之外），把位置挪过来：
// 在改动前面的不动，在后面的跟着挪，在改动里面的夹进改了的那段。

// Revision 是一版文字：text.Snapshot，或者 StringRev（检查、语言服务器按它算位置的那份字）。
type Revision interface {
	Len() int
	Slice(start, end int) string
}

// StringRev 是一段字当 Revision 用。
type StringRev string

func (s StringRev) Len() int                    { return len(s) }
func (s StringRev) Slice(start, end int) string { return string(s)[start:end] }

// editModel 是 Doc 里的编辑模型。
type editModel struct {
	sels    []text.Selection // 主选择最后（不一定按位置排）；空为光标在开头
	selRev  Revision         // sels 按哪一版文字算的
	selBuf  *text.Buffer
	selVer  uint64
	diags   []text.Diagnostic
	diagRev Revision
	diagBuf *text.Buffer
	diagVer uint64
	opts    EditorOpts
}

// rebase 是 rev 那一版里的偏移在 now 里挪到哪：前面 pre 个字节、后面 suf 个字节两版一样，中间换了。
type rebase struct {
	pre, oldEnd, newEnd int // 改动在旧的一版是 [pre, oldEnd)，在新的一版是 [pre, newEnd)
}

func (r rebase) at(off int) int {
	switch {
	case off < r.pre:
		return off
	case off >= r.oldEnd: // 纯插入（pre == oldEnd）时插在它前面的字把它往后推
		return off + r.newEnd - r.oldEnd
	case off == r.pre:
		return off
	}
	return min(off, r.newEnd)
}

// diffRevs 比出 old 和 now 前后相同的部分；两版一样时 pre 是全长。
func diffRevs(old, now Revision) rebase {
	pre, suf := linediff.Ends(pieces(old), pieces(now))
	return rebase{pre: pre, oldEnd: old.Len() - suf, newEnd: now.Len() - suf}
}

// pieces 是 r 顺着拼起来的几段，没有空段：快照是绳子的叶子（不拷贝），别的整份一段。
func pieces(r Revision) (out []string) {
	add := func(s string) bool {
		if s != "" {
			out = append(out, s)
		}
		return true
	}
	if sn, ok := r.(text.Snapshot); ok {
		sn.Chunks(0, sn.Len(), add)
	} else {
		add(r.Slice(0, r.Len()))
	}
	return out
}

// current 是 buf 现在的那一版；rev / buf / ver 记的和它不是一版时返回把位置挪过来的 rebase（ok 为 true）。
func current(buf *text.Buffer, rev Revision, rbuf *text.Buffer, ver uint64) (now text.Snapshot, r rebase, moved bool) {
	now = buf.Snapshot()
	if rbuf == buf && ver == now.Version() || rev == nil {
		return now, rebase{}, false
	}
	return now, diffRevs(rev, now), true
}

// selections 是现在的选择（挪到缓冲区现在的那一版，夹进全长），主选择最后；没有记过是开头一个光标。
// 是模型自己的切片，要改、要留着的先 Clone。
func (d *Doc) selections() []text.Selection {
	if d.Buf == nil {
		return []text.Selection{{}}
	}
	m := &d.model
	now, r, moved := current(d.Buf, m.selRev, m.selBuf, m.selVer)
	if moved {
		for i, s := range m.sels {
			m.sels[i] = text.Selection{Anchor: r.at(s.Anchor), Head: r.at(s.Head)}
		}
	}
	n := now.Len()
	for i, s := range m.sels {
		m.sels[i] = text.Selection{Anchor: max(0, min(s.Anchor, n)), Head: max(0, min(s.Head, n))}
	}
	m.selRev, m.selBuf, m.selVer = now, d.Buf, now.Version()
	if len(m.sels) == 0 {
		m.sels = []text.Selection{{}}
	}
	return m.sels
}

// setSelections 换上选择（主选择最后），按缓冲区现在的那一版记。
func (d *Doc) setSelections(sels []text.Selection) {
	if len(sels) == 0 {
		return
	}
	m := &d.model
	m.sels = slices.Clone(sels)
	if d.Buf == nil {
		m.selRev, m.selBuf = nil, nil
		return
	}
	now := d.Buf.Snapshot()
	n := now.Len()
	for i, s := range m.sels {
		m.sels[i] = text.Selection{Anchor: max(0, min(s.Anchor, n)), Head: max(0, min(s.Head, n))}
	}
	m.selRev, m.selBuf, m.selVer = now, d.Buf, now.Version()
}

// sorted 是按位置排好的选择（Doc.Selections 的顺序）。
func sorted(sels []text.Selection) []text.Selection {
	slices.SortStableFunc(sels, func(a, b text.Selection) int { return a.Start() - b.Start() })
	return sels
}

// insert 用 s 换掉每个选择里的字，一步撤销；光标落在换上的字后面。几个选择、s 正好那么多行时一个选择一行。
func (d *Doc) insert(s string) {
	if d.Buf == nil || d.readOnly {
		return
	}
	sels := sorted(slices.Clone(d.selections()))
	parts := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	each := len(sels) > 1 && len(parts) == len(sels)
	edits := make([]text.Edit, len(sels))
	for i, c := range sels {
		t := s
		if each {
			t = parts[i]
		}
		edits[i] = text.Edit{Start: c.Start(), End: c.End(), Text: t}
	}
	d.Buf.Edit(edits...)
	out := make([]text.Selection, len(sels))
	shift := 0
	for i, e := range edits {
		at := e.Start + shift + len(e.Text)
		out[i] = text.Selection{Anchor: at, Head: at}
		shift += len(e.Text) - (e.End - e.Start)
	}
	d.setSelections(out)
}

// diagnostics 是现在的诊断（挪到缓冲区现在的那一版；整个被改掉的丢掉）。
func (d *Doc) diagnostics() []text.Diagnostic {
	m := &d.model
	if d.Buf == nil || len(m.diags) == 0 {
		return nil
	}
	now, r, moved := current(d.Buf, m.diagRev, m.diagBuf, m.diagVer)
	if moved {
		m.diags = r.diags(m.diags[:0], m.diags)
		m.diagRev, m.diagBuf, m.diagVer = now, d.Buf, now.Version()
	}
	return slices.Clone(m.diags)
}

// diags 把 ds 挪过来追加到 out 后面（out 可以和 ds 共用底层数组）；整个落在改了的那段里的丢掉。
func (r rebase) diags(out, ds []text.Diagnostic) []text.Diagnostic {
	for _, g := range ds {
		if g.Start > r.pre && g.End < r.oldEnd { // 整个在改了的那段里
			continue
		}
		g.Start, g.End = r.at(g.Start), r.at(g.End)
		out = append(out, g)
	}
	return out
}

// MoveDiagnostics 把对着 rev 那一版文字的诊断 ds 挪到 buf 现在的那一版（整个落在之后改了的那段里的丢掉），返回新的一份。
func MoveDiagnostics(buf *text.Buffer, rev Revision, ds []text.Diagnostic) []text.Diagnostic {
	if len(ds) == 0 {
		return nil
	}
	return diffRevs(rev, buf.Snapshot()).diags(make([]text.Diagnostic, 0, len(ds)), ds)
}
