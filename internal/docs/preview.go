package docs

// 这个文件是画着的 Markdown 预览（⇧⌘V 的、旁边的）给应用问的：看着源码的哪一行、动过没有、预看一行。
// 和 EditorView 一样由界面交来；没画着时没有可问的。

// PreviewView 是界面画着的一个 Markdown 预览。
type PreviewView interface {
	Peeker
	// TopLine 是顶上那一处对着源码的哪一行（从 0 起，带小数）；等着滚去别处的是要去的那一行，预看着时是预看以前的
	TopLine() (line float64, ok bool)
	// ReadingLine 是读到了源码的哪一行（从 0 起）：同 TopLine，不过露在顶上一点点下面的标题也算
	ReadingLine() (line int, ok bool)
	// Moved 是从源码切过来（SeekSource）以后滚过、跳过
	Moved() bool
}

// SetPreviewView 是界面画着预览 v；收掉时传 nil。
func (d *Doc) SetPreviewView(v PreviewView) { d.pvView = v }

// PreviewView 是画着的预览，没画着是 nil。
func (d *Doc) PreviewView() PreviewView { return d.pvView }

// Previewing 是标签正显示着预览（⇧⌘V），源码看不见：靠光标、选中的字、编辑器滚动的命令这时都不能动它。
func (d *Doc) Previewing() bool { return d.Preview && d.CanPreview() }

// PreviewTop 是预览顶上那一处对着源码的哪一行（从 0 起，带小数）；没画着、不是 Markdown 的（SVG）ok 为 false。
func (d *Doc) PreviewTop() (line float64, ok bool) {
	if d.pvView != nil {
		return d.pvView.TopLine()
	}
	return d.AnchorLine - 1, d.AnchorLine > 0 // 还没画，等着滚去的地方
}

// ReadingLine 是读到了源码的哪一行（从 0 起）：大纲、标题栏的路径和“跳到符号”按它说在哪一节。看着源码时是光标的那行，
// 看着预览时光标在看不见的源码里，是预览最上面的那行。
func (d *Doc) ReadingLine() (line int, ok bool) {
	p, ok := d.Cursor()
	switch {
	case !ok || !d.Previewing():
		return p.Line, ok
	case d.pvView != nil:
		return d.pvView.ReadingLine()
	}
	top, ok := d.PreviewTop()
	return int(top), ok
}

// PreviewMoved 是切到预览以后滚过、跳过：没动过的切回源码，源码停在原来的地方。
func (d *Doc) PreviewMoved() bool {
	if d.pvView != nil {
		return d.pvView.Moved()
	}
	return d.AnchorLine > 0 && !d.fromSource
}
