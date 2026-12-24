package docs

import (
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/text"
)

// 编辑模型的门面：光标、选择、改字、只读、诊断。App、测试和界面里不画编辑器的地方都经过这里；数据在 model.go
// （Grove 自己记，不靠 mygo 的 editor.State）。画的是 ged 时 ui/gedfile.go 每帧和 ged 对齐。
// 要界面的（看得见哪几行、滚动、查找条、补全、悬停、编辑器命令）在 edit.go。

// Caret 是主光标的字节偏移。
func (d *Doc) Caret() int { return d.Selection().Head }

// CaretPos 是主光标的行列。
func (d *Doc) CaretPos() text.Pos {
	if d.Buf == nil {
		return text.Pos{}
	}
	return d.Buf.Pos(d.Caret())
}

// Selection 是主选择。
func (d *Doc) Selection() text.Selection {
	s := d.selections()
	return s[len(s)-1]
}

// Selections 是所有选择（多光标时不止一个），按位置排好。
func (d *Doc) Selections() []text.Selection { return sorted(slices.Clone(d.selections())) }

// SetSelections 换掉所有选择（最后一个是主选择）。
func (d *Doc) SetSelections(sels ...text.Selection) { d.setSelections(sels) }

// Placed 是选择被换过几次（SetSelections、Select、GoTo……）。文字改了、光标跟着挪的不算。
func (d *Doc) Placed() int { return d.model.placed }

// Jumped 是 Placed 里要滚进视图的有几次：重新读了、重新生成了内容，光标放回原来那行的不算。
func (d *Doc) Jumped() int { return d.model.jumped }

// Select 选中 [start, end)（end 是光标那头）。
func (d *Doc) Select(start, end int) { d.setSelections([]text.Selection{{Anchor: start, Head: end}}) }

// SelectedText 是选中的字（多光标时一行一个）。
func (d *Doc) SelectedText() string {
	if d.Buf == nil {
		return ""
	}
	sn := d.Buf.Snapshot()
	var parts []string
	for _, s := range d.Selections() {
		if !s.Empty() {
			parts = append(parts, sn.Slice(s.Start(), s.End()))
		}
	}
	return strings.Join(parts, "\n")
}

// Insert 用 s 换掉每个选择里的字（只读时什么都不做），一步撤销。
func (d *Doc) Insert(s string) { d.insert(s) }

// GoTo 把光标挪到 p（收起选择）；画的是 ged 时下一帧滚进视图。
func (d *Doc) GoTo(p text.Pos) {
	if d.Buf == nil {
		return
	}
	o := d.Buf.Offset(p)
	d.setSelections([]text.Selection{{Anchor: o, Head: o}})
}

// Exec 在缓冲区和选择上执行一个不要界面的编辑命令（撤销、重做、全选），做了返回 true；别的命令要画着的编辑器（Run）。
func (d *Doc) Exec(cmd text.Command) bool {
	if d.Buf == nil {
		return false
	}
	switch cmd {
	case text.Undo, text.Redo:
		if d.readOnly {
			return false
		}
		step := d.Buf.Undo
		if cmd == text.Redo {
			step = d.Buf.Redo
		}
		return step()
	case text.SelectAll:
		d.Select(0, d.Buf.Len())
		return true
	}
	return false
}

// ReadOnly 是编辑器只读（历史版本、锁着的、编码写不回的、大文件……）。
func (d *Doc) ReadOnly() bool { return d.readOnly }

// SetReadOnly 设只读。
func (d *Doc) SetReadOnly(on bool) { d.readOnly = on }

// Diagnostics 是编辑器上标着的诊断（检查、语言服务器的），挪到缓冲区现在的样子。
func (d *Doc) Diagnostics() []text.Diagnostic { return d.diagnostics() }

// SetDiagnostics 换掉诊断：at 是它们对着的那一版文字（之后的改动会挪动它们的位置）。
// ds 从此归文档：缓冲区变了以后会原地挪到新版，调用方别再拿它当 at 那一版的用。
func (d *Doc) SetDiagnostics(at text.Snapshot, ds []text.Diagnostic) {
	d.model.diags, d.model.diagAt = ds, at
}

// DiffBase 是装订线对比的底（HEAD 的那份；没有为 nil）。
func (d *Doc) DiffBase() *text.Buffer { return d.diffBase }

// EditLabel 是编辑器的无障碍名字（“编辑 a.go”）。
func (d *Doc) EditLabel() string { return d.label }

// EditorOpts 是跟着设置和这个文件的编辑器选项（App.EditorOptions 每帧算；字体、空白字符、键位归界面）。
type EditorOpts struct {
	SoftWrap bool
	TabSize  int
	Indent   text.IndentStyle
}

// SetEditorOptions 用上 o。
func (d *Doc) SetEditorOptions(o EditorOpts) { d.model.opts = o }

// SoftWrap 是编辑器折行。
func (d *Doc) SoftWrap() bool { return d.model.opts.SoftWrap }

// TabSize 是缩进宽度（0 为按语言 / 自动）。
func (d *Doc) TabSize() int { return d.model.opts.TabSize }

// IndentStyle 是缩进用 Tab 还是空格（或自动）。
func (d *Doc) IndentStyle() text.IndentStyle { return d.model.opts.Indent }

// Offset 是第 line 行第 col 字节处的字节偏移。
func (d *Doc) Offset(line, col int) int { return d.Buf.Offset(text.Pos{Line: line, Col: col}) }
