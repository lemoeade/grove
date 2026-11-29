package docs

import "github.com/lemoeade/grove/internal/text"

// 编辑模型：光标、选择、改字、只读、诊断、内嵌提示。App、测试和界面里不画编辑器的地方都经过这里，不直接碰 St——
// 现在这些还由 mygo 的 editor.State（St）做，第 5b 期换成 Grove 自己的（ged 和这里），那时只改这个文件。
// 要界面的（看得见哪几行、滚动、查找条、补全、悬停）在 edit.go。

// Caret 是主光标的字节偏移。
func (d *Doc) Caret() int { return d.St.Cursor() }

// CaretPos 是主光标的行列。
func (d *Doc) CaretPos() text.Pos { return d.St.CursorPos() }

// Selection 是主选择。
func (d *Doc) Selection() text.Selection { return d.St.Selection() }

// Selections 是所有选择（多光标时不止一个），按位置排好。
func (d *Doc) Selections() []text.Selection { return d.St.Selections() }

// SetSelections 换掉所有选择（最后一个是主选择）。
func (d *Doc) SetSelections(sels ...text.Selection) { d.St.SetSelections(sels...) }

// Select 选中 [start, end)（end 是光标那头）。
func (d *Doc) Select(start, end int) { d.St.Select(start, end) }

// SelectedText 是选中的字（多光标时一行一个）。
func (d *Doc) SelectedText() string { return d.St.SelectedText() }

// Insert 用 s 换掉每个选择里的字（只读时什么都不做）。
func (d *Doc) Insert(s string) { d.St.Insert(s) }

// GoTo 把光标挪到 p（收起选择），滚进视图。
func (d *Doc) GoTo(p text.Pos) { d.St.GoTo(p) }

// Exec 在缓冲区和选择上执行一个编辑命令（撤销、删行……），不经过界面；做了返回 true。
// 菜单、命令面板来的、要界面的（查找条、跳行）用 Run。
func (d *Doc) Exec(cmd text.Command) bool { return d.St.Run(cmd) }

// ReadOnly 是编辑器只读（历史版本、锁着的、编码写不回的、大文件……）。
func (d *Doc) ReadOnly() bool { return d.St.ReadOnly }

// SetReadOnly 设只读。
func (d *Doc) SetReadOnly(on bool) { d.St.ReadOnly = on }

// Diagnostics 是编辑器上标着的诊断（检查、语言服务器的）。
func (d *Doc) Diagnostics() []text.Diagnostic { return d.St.Diagnostics() }

// SetDiagnostics 换掉诊断：version 是它们对着的缓冲区版本（之后的改动会挪动它们的位置）。
func (d *Doc) SetDiagnostics(version uint64, ds []text.Diagnostic) { d.St.SetDiagnostics(version, ds) }

// SetInlays 换掉内嵌提示（参数名、类型）。
func (d *Doc) SetInlays(inlays []text.Inlay) { d.St.SetInlays(inlays) }

// Folded 是折起来的行（每段的第一行）。
func (d *Doc) Folded() []int { return d.St.Folded() }

// DiffBase 是装订线对比的底（HEAD 的那份；没有为 nil）。
func (d *Doc) DiffBase() *text.Buffer { return d.St.DiffBase }

// EditLabel 是编辑器的无障碍名字（“编辑 a.go”）。
func (d *Doc) EditLabel() string { return d.St.Label }

// EditorOpts 是跟着设置和这个文件的编辑器选项（App.EditorOptions 每帧算；字体归界面）。
type EditorOpts struct {
	Bindings   []text.Binding
	SoftWrap   bool
	Whitespace text.Whitespace
	TabSize    int
	Indent     text.IndentStyle
}

// SetEditorOptions 用上 o。
func (d *Doc) SetEditorOptions(o EditorOpts) {
	st := &d.St
	st.Bindings, st.SoftWrap, st.Whitespace, st.TabSize, st.Indent = o.Bindings, o.SoftWrap, o.Whitespace, o.TabSize, o.Indent
}

// SoftWrap 是编辑器折行。
func (d *Doc) SoftWrap() bool { return d.St.SoftWrap }

// TabSize 是缩进宽度（0 为按语言 / 自动）。
func (d *Doc) TabSize() int { return d.St.TabSize }

// IndentStyle 是缩进用 Tab 还是空格（或自动）。
func (d *Doc) IndentStyle() text.IndentStyle { return d.St.Indent }

// Offset 是第 line 行第 col 字节处的字节偏移。
func (d *Doc) Offset(line, col int) int { return d.Buf.Offset(text.Pos{Line: line, Col: col}) }
