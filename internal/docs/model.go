package docs

import (
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/text"
)

// 编辑模型：文件标签的光标、选择、只读、诊断和编辑器选项，Grove 自己记（不靠 mygo 的 editor.State）。画的是 ui 的
// ged 编辑器，ged 改了光标推过来、App 挪了光标 ged 下一帧拉过去（ui/gedfile.go 的 edPull / push）。
//
// 位置都是缓冲区的字节偏移，记着是按哪一版文字算的（selAt / diagAt）。之后缓冲区被别处改了（格式化、重命名、撤销、
// 语言服务器的编辑……），读的时候问从那一版到现在改了哪几处（text.Snapshot.Since），把位置挪过来：在改动前面的不动，
// 在后面的跟着挪；在换掉的字里面的，光标留在那段的第几行第几列，诊断丢掉。

// editModel 是 Doc 里的编辑模型。
type editModel struct {
	sels   []text.Selection // 主选择最后（不一定按位置排）；空为光标在开头
	selAt  text.Snapshot    // sels 按哪一版文字算的；还没读好文件时记下的是零值
	placed int              // 选择被换过几次（Placed）
	jumped int              // 其中几次要滚进视图（Jumped）
	diags  []text.Diagnostic
	diagAt text.Snapshot
	opts   EditorOpts
}

// selections 是现在的选择（挪到缓冲区现在的那一版，夹进全长），主选择最后；没有记过是开头一个光标。
// 是模型自己的切片，要改、要留着的先 Clone。
func (d *Doc) selections() []text.Selection {
	if d.Buf == nil {
		return []text.Selection{{}}
	}
	m, now := &d.model, d.Buf.Snapshot()
	n, move := now.Len(), func(off int) int { return off }
	if !m.selAt.Zero() {
		es := now.Since(m.selAt)
		move = func(off int) int { return es.Caret(m.selAt, now, off) }
	}
	for i, s := range m.sels {
		m.sels[i] = text.Selection{Anchor: max(0, min(move(s.Anchor), n)), Head: max(0, min(move(s.Head), n))}
	}
	m.selAt = now
	if len(m.sels) == 0 {
		m.sels = []text.Selection{{}}
	}
	return m.sels
}

// setSelections 换上选择（主选择最后），画的是 ged 时下一帧滚进视图。
func (d *Doc) setSelections(sels []text.Selection) {
	if len(sels) > 0 {
		d.place(sels)
		d.model.jumped++
	}
}

// stay 是换了内容以后把光标放回 p（原来那行），视图留在原来的地方。
func (d *Doc) stay(p text.Pos) {
	o := d.Buf.Offset(p)
	d.place([]text.Selection{{Anchor: o, Head: o}})
}

// place 换上选择 sels（至少一个，主选择最后），按缓冲区现在的那一版记。
func (d *Doc) place(sels []text.Selection) {
	m := &d.model
	m.sels = slices.Clone(sels)
	m.placed++
	if d.Buf == nil {
		m.selAt = text.Snapshot{}
		return
	}
	now := d.Buf.Snapshot()
	n := now.Len()
	for i, s := range m.sels {
		m.sels[i] = text.Selection{Anchor: max(0, min(s.Anchor, n)), Head: max(0, min(s.Head, n))}
	}
	m.selAt = now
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
	now := d.Buf.Snapshot()
	m.diags, m.diagAt = MoveDiagnostics(m.diags, now.Since(m.diagAt)), now
	return slices.Clone(m.diags)
}

// MoveDiagnostics 把诊断 ds 原地沿改动 es 挪过去，整个落在换掉的字里面的丢掉。
func MoveDiagnostics(ds []text.Diagnostic, es text.Edits) []text.Diagnostic {
	out := ds[:0]
	for _, g := range ds {
		if s, e, ok := es.Move(g.Start, g.End); ok {
			g.Start, g.End = s, e
			out = append(out, g)
		}
	}
	return out
}
