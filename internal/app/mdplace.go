package app

import (
	"github.com/lemoeade/grove/internal/docs"
)

// 这个文件是 ⇧⌘V 的预览和源码之间带着位置：
//   - 切到预览，源码顶上那一行在预览顶上；切回来，预览滚过就让源码停在预览看着的地方，没滚过源码不动；
//   - 去源码的一行（搜索结果、:行号、问题、定义、冲突）先换回源码，‹ 回到预览刚才那里；
//   - 去一节（大纲、标题栏的路径、@、#标题 的链接）留在预览里滚过去，也算 ‹ › 的一步。

// showPreview 让 d 显示预览，停在源码顶上那一行。
func (em EdMod) showPreview(d *docs.Doc) {
	d.Preview = true
	d.SeekHeading("", false)
	if top, ok := d.TopLine(); ok && !docs.IsSVG(d.Name()) {
		d.SeekSource(top)
	}
}

// toSource 让显示着预览的 d 换回源码，停在预览看着的地方；本来就是源码返回假。
func (em EdMod) toSource(d *docs.Doc) bool {
	if !d.Previewing() {
		return false
	}
	top, ok := d.PreviewTop()
	if ok && d.PreviewMoved() {
		scrollSource(d, top)
	}
	em.hidePreview(d)
	return true
}

// hidePreview 让 d 显示源码，不管位置：马上要跳去别处。
func (em EdMod) hidePreview(d *docs.Doc) {
	d.Preview = false
	d.SeekHeading("", false)
	d.LineFound()
}

// scrollSource 让 d 的源码第 top 行（带小数）在最上面；光标看不见了才挪过去。
func scrollSource(d *docs.Doc, top float64) {
	line := int(top)
	first, last := d.VisibleLines()
	if p, ok := d.Cursor(); !ok || p.Line < line || p.Line > line+last-first-1 {
		d.JumpTo(docs.Jump{Line: line})
	}
	d.ScrollTo(line)
	d.Top = line // 编辑器还没在画，光标也会滚进视图：排过版再滚一次
}

// findSource 是要在当前标签里查找、替换：查的是源码。显示着预览就换回源码、停在同一处，在旁边的预览里就去源文件的标签；
// 换了返回真（键盘留给查找条，不给编辑器）。
func (em EdMod) findSource() bool {
	d := em.CurrentDoc()
	src := em.shownSource(d)
	if src != nil {
		em.focusDocIn(src)
	}
	moved := em.toSource(em.CurrentDoc()) || src != nil
	if moved {
		em.a.Win().DropFocus(FocusEditor)
	}
	return moved
}

// shownSource 是旁边的预览 d 跟着的源文件标签，d 不是预览标签、源文件关了是 nil。
func (em EdMod) shownSource(d *docs.Doc) *docs.Doc {
	if src := PreviewSource(d); src != nil && em.GroupOf(src) != nil {
		return src
	}
	return nil
}

// ShowLine 去当前标签的第 j.Line 行所在的那一节：显示着 Markdown 预览就在预览里滚过去，不然光标跳过去。
func (em EdMod) ShowLine(j docs.Jump) {
	d := em.CurrentDoc()
	if d == nil || !d.Previewing() || docs.IsSVG(d.Name()) {
		em.JumpHere(j)
		return
	}
	em.markNav()
	d.SeekLine(float64(j.Line))
	em.stepTo(navPoint{key: d.Key(), preview: true, top: float64(j.Line), at: true}, true)
}

// NoteAnchor 在预览 d 要滚到链接的 #标题 之前调：刚才看着的地方留在 ‹ › 里，标题算下一步。
func (em EdMod) NoteAnchor(d *docs.Doc) {
	if d.TakeAnchorStep() && em.CurrentDoc() == d {
		em.markNav()
		em.st().nav.push(navPoint{key: d.Key(), preview: true})
	}
}

// resumeNav 让 d 回到 ‹ › 的那一步 np：看的是预览就显示预览、滚到那时顶上的那一行，不然是源码的光标。
func (em EdMod) resumeNav(d *docs.Doc, np navPoint) {
	was := d.Previewing()
	switch {
	case np.preview:
		d.Preview = d.CanPreview() // 旁边的预览标签本来就是预览
		d.SeekHeading("", false)
		if np.at {
			d.SeekLine(np.top)
		}
	case np.at:
		em.hidePreview(d)
		d.JumpTo(docs.Jump{Line: np.pos.Line, Col: np.pos.Col})
	}
	if d.Previewing() != was { // 换了一个部件画：键盘跟过去
		em.a.Win().RequestFocus(FocusEditor)
	}
}
