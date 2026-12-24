package docs

// 这个文件是标签上给界面留的一次性请求：恢复的标签滚到哪一行（Top）、diff 刚读出来要滚进视图的那处改动
// （ToHunk，用它的 TakeHunkFocus 在 docs.go）、Markdown 预览要滚到的标题或源码行（Anchor、AnchorLine）。
// app 打开、跳转时记下，界面画的时候用掉；界面经过这里的方法改它们，不直接给字段赋值。

// RestoreTop 是标签第一帧就滚到记着的那一行。请求留着：光标滚进视图会把它推开，排过版再滚一次（SettleTop）才清掉。
func (d *Doc) RestoreTop() {
	if d.Top > 0 {
		d.ScrollTo(d.Top)
	}
}

// SettleTop 是编辑器排过版、有了大小之后最后滚一次，滚完就清掉。
func (d *Doc) SettleTop() {
	if d.Top > 0 {
		d.ScrollTo(d.Top)
		d.Top = 0
	}
}

// SeekHeading 让预览下一帧滚到 #slug 那个标题（预览里点了标题链接）；step 是找到了就在 ‹ › 里记一步（TakeAnchorStep）。
func (d *Doc) SeekHeading(slug string, step bool) { d.Anchor, d.anchorStep = slug, step && slug != "" }

// TakeAnchorStep 是要滚到的标题找到了、还没滚过去：这一趟要不要在 ‹ › 里记一步，问过就清掉。
func (d *Doc) TakeAnchorStep() bool {
	step := d.anchorStep
	d.anchorStep = false
	return step
}

// HeadingFound 是要滚到的标题找到了（或者没有这个标题）：请求用掉。
func (d *Doc) HeadingFound() { d.Anchor, d.anchorStep = "", false }

// SeekLine 让预览滚到源码第 line 行（从 0 起，可带小数）所在的块：点大纲、并排预览跟着编辑器。
func (d *Doc) SeekLine(line float64) { d.AnchorLine, d.fromSource = line+1, false }

// SeekSource 同 SeekLine，这一处是源码正停着的地方：滚到了、没再动过，切回源码时源码也不动（PreviewMoved）。
func (d *Doc) SeekSource(line float64) { d.AnchorLine, d.fromSource = line+1, true }

// FromSource 是等着滚到的那一处是 SeekSource 来的。
func (d *Doc) FromSource() bool { return d.fromSource }

// LineFound 是滚到了那一行所在的块（或者那一行没有块）：请求用掉。
func (d *Doc) LineFound() { d.AnchorLine, d.fromSource = 0, false }
