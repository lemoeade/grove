package docs

// 这个文件是标签上给界面留的一次性请求：恢复的标签滚到哪一行（Top）、diff 刚读出来要滚进视图的那处改动
// （ToHunk，用它的 TakeHunkFocus 在 docs.go）、Markdown 预览要滚到的标题或源码行（Anchor、AnchorLine）。
// app 打开、跳转时记下，界面画的时候用掉；界面经过这里的方法改它们，不直接给字段赋值。

// RestoreTop 是恢复的标签第一帧就滚到记着的那一行（光标在视野里就不再动）。编辑器还没排过版（看不见行）时
// 请求留着，返回 true：界面再画一帧，排过版再滚一次才清掉。没有要恢复的返回 false。
func (d *Doc) RestoreTop() bool {
	if d.Top <= 0 {
		return false
	}
	d.ScrollTo(d.Top)
	if _, last := d.VisibleLines(); last > 0 {
		d.Top = 0
		return false
	}
	return true
}

// SettleTop 是编辑器排过版、有了大小之后最后滚一次，滚完就清掉。
func (d *Doc) SettleTop() {
	if d.Top > 0 {
		d.ScrollTo(d.Top)
		d.Top = 0
	}
}

// SeekHeading 让预览下一帧滚到 #slug 那个标题（预览里点了标题链接）。
func (d *Doc) SeekHeading(slug string) { d.Anchor = slug }

// HeadingFound 是要滚到的标题找到了（或者没有这个标题）：请求用掉。
func (d *Doc) HeadingFound() { d.Anchor = "" }

// SeekLine 让预览滚到源码第 line 行（从 0 起）所在的块：点大纲、并排预览跟着编辑器。
func (d *Doc) SeekLine(line int) { d.AnchorLine = line + 1 }

// LineFound 是滚到了那一行所在的块（或者那一行没有块）：请求用掉。
func (d *Doc) LineFound() { d.AnchorLine = 0 }
