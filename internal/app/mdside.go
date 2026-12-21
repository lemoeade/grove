package app

import (
	"slices"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是并排的 Markdown 预览：源文件留在这一组接着改，旁边一组放一个跟着它画的预览标签（docs.MDPreview），
// 编辑器滚到哪预览跟到哪（ui 的 markdownPreview 看源文件编辑器最上面那一行）。

// sidePreviewKey 是 d 的并排预览标签的 Key（和 Doc.Key 算出来的一样）。
func sidePreviewKey(d *docs.Doc) docs.Key {
	k := docs.Key{Kind: docs.MDPreview, Root: d.Root, Path: d.Rel}
	if d.Root == "" {
		k.Path = d.Abs
	}
	return k
}

// SidePreviewOf 是开着的 d 的并排预览标签，没有是 nil。
func (em EdMod) SidePreviewOf(d *docs.Doc) *docs.Doc {
	if d == nil || !d.IsFile() {
		return nil
	}
	g, i := em.locate(sidePreviewKey(d))
	if g == nil {
		return nil
	}
	ds, _ := em.GroupDocs(g)
	return ds[i]
}

// CanSidePreview 是当前标签能不能开 / 关并排预览：Markdown 文件，或者就是一个并排预览。
func (em EdMod) CanSidePreview() bool {
	d := em.CurrentDoc()
	return d != nil && (d.Kind == docs.MDPreview || d.IsFile() && d.CanPreview() && docs.IsMarkdown(d.Name()))
}

// sidePreviewOn 是菜单里“在旁边预览”打不打勾：当前标签旁边开着预览，或者它就是一个并排预览。
func (em EdMod) sidePreviewOn() bool {
	d := em.CurrentDoc()
	return d != nil && (d.Kind == docs.MDPreview || em.SidePreviewOf(d) != nil)
}

// ToggleSidePreview 是 ⌥⇧⌘V：Markdown 文件旁边没有预览就在旁边一组开一个（只有一组时向右分出一组），键盘留在源文件；
// 已经有了就关掉它。在并排预览上按是关掉它自己，键盘回源文件。
func (em EdMod) ToggleSidePreview() {
	d := em.CurrentDoc()
	switch {
	case d == nil:
		return
	case d.Kind == docs.MDPreview:
		src := d.Side.Source
		em.RemoveDoc(d)
		if src != nil && slices.Contains(em.AllDocs(), src) {
			em.focusDocIn(src)
		}
		return
	case !d.IsFile() || !d.CanPreview() || !docs.IsMarkdown(d.Name()):
		return
	}
	if pv := em.SidePreviewOf(d); pv != nil {
		em.RemoveDoc(pv)
		em.focusDocIn(d)
		return
	}
	from, side := em.st().Grp, em.sideOf(em.st().Grp)
	if side == nil && !from.roomFor(true) {
		em.a.Ws.Toast = i18n.T("这一组太小，分不开了")
		return
	}
	pv := &docs.Doc{Kind: docs.MDPreview, Document: &docs.Document{Root: d.Root, Rel: d.Rel, Abs: d.Abs, Title: sidePreviewTitle(d, false)}, Side: docs.SidePreview{Source: d}}
	if first, last := d.VisibleLines(); last > 0 && first > 0 {
		pv.AnchorLine = first + 1 // 一开就是编辑器正看着的那一节
	}
	em.st().Docs = append(em.st().Docs, pv)
	pv.Pinned = true
	if side == nil {
		em.splitOff(pv, from, SideRight)
	} else {
		em.MoveDocTo(pv, side, -1)
	}
	em.focusDocIn(d)
}

// focusDocIn 把键盘还给 d 所在的组、选中 d、交给它的编辑器。
func (em EdMod) focusDocIn(d *docs.Doc) {
	g := em.GroupOf(d)
	if g == nil {
		return
	}
	em.swapTo(g)
	if i := slices.Index(em.st().Docs, d); i >= 0 {
		em.SelectDoc(i)
	}
	em.a.Win().RequestFocus(FocusEditor)
	em.a.Git().syncChangeSel()
}

// closeSidePreviews 在 d 关了以后（RemoveDoc 末尾调）处理跟着它的并排预览：同一个文件还有别的份开着就改跟那一份，没有就关掉。
func (em EdMod) closeSidePreviews(d *docs.Doc) {
	if !d.IsFile() {
		return
	}
	all := slices.Clone(em.AllDocs()) // 下面边走边关：只剩一组时 AllDocs 就是 Editor.Docs 本身，RemoveDoc 会改它
	var other *docs.Doc
	if i := slices.IndexFunc(all, func(o *docs.Doc) bool { return o != d && o.IsFile() && o.Key() == d.Key() }); i >= 0 {
		other = all[i]
	}
	for _, pv := range all {
		if pv.Kind != docs.MDPreview || pv.Side.Source != d {
			continue
		}
		if other != nil {
			pv.Side.Source = other
			pv.Title = sidePreviewTitle(other, pv.Side.Locked)
		} else {
			em.RemoveDoc(pv)
		}
	}
}

// sidePreviewsMoved 在文件标签换了路径（应用里的重命名 / 移动）之后让跟着它们的并排预览也换过去：路径、标题，
// 图片和链接按新目录解析，SidePreviewOf 也认得出来。
func (em EdMod) sidePreviewsMoved() {
	for _, pv := range em.AllDocs() {
		if src := pv.Side.Source; pv.Kind == docs.MDPreview && src != nil && (pv.Root != src.Root || pv.Rel != src.Rel || pv.Abs != src.Abs) {
			pv.Root, pv.Rel, pv.Abs = src.Root, src.Rel, src.Abs
			pv.Title = sidePreviewTitle(src, pv.Side.Locked)
		}
	}
}

// sidePreviewTitle 是并排预览标签的标题：锁定的写成“[预览] guide.md”（VS Code 的写法），跟着走的是“预览 guide.md”。
func sidePreviewTitle(src *docs.Doc, locked bool) string {
	if locked {
		return i18n.Tf("[预览] %s", src.Title)
	}
	return i18n.Tf("预览 %s", src.Title)
}

// FollowSidePreview 让没锁定的并排预览 pv 跟着换到当前的 Markdown 标签（照 VS Code：预览显示最近用的那个 Markdown 编辑器）。
// 当前标签在 pv 那一组、不是 Markdown、已经有自己的并排预览时不换。预览画的时候每帧调；换了返回 true。
func (em EdMod) FollowSidePreview(pv *docs.Doc) bool {
	if pv == nil || pv.Kind != docs.MDPreview || pv.Side.Locked {
		return false
	}
	cur := em.CurrentDoc()
	if cur == nil || cur == pv.Side.Source || !cur.IsFile() || !cur.CanPreview() || !docs.IsMarkdown(cur.Name()) {
		return false
	}
	if em.GroupOf(cur) == em.GroupOf(pv) || em.SidePreviewOf(cur) != nil {
		return false
	}
	em.rekey(func() { // 还是同一个标签：‹ › 和 ⌃Tab 的顺序里留着位置
		pv.Side.Source, pv.Root, pv.Rel, pv.Abs = cur, cur.Root, cur.Rel, cur.Abs
	})
	pv.Title = sidePreviewTitle(cur, false)
	pv.Anchor = ""
	pv.AnchorLine = 1 // 滚到新文件的开头，或者编辑器正停着的那一行（不然留着上一个文件滚过的位置）
	if first, last := cur.VisibleLines(); last > 0 && first > 0 {
		pv.AnchorLine = first + 1
	}
	return true
}

// IsSidePreview 是 d 是旁边的 Markdown 预览标签。
func IsSidePreview(d *docs.Doc) bool { return d != nil && d.Kind == docs.MDPreview }

// PreviewSource 是旁边的预览标签 d 跟着的源文件标签；不是预览标签、源文件的标签没了为 nil。
func PreviewSource(d *docs.Doc) *docs.Doc {
	if !IsSidePreview(d) {
		return nil
	}
	return d.Side.Source
}

// PreviewLocked 是旁边的预览标签 d 锁定了（不跟着换到别的 Markdown 标签）。
func PreviewLocked(d *docs.Doc) bool { return IsSidePreview(d) && d.Side.Locked }

// lockTarget 是“锁定预览”作用的并排预览：当前标签就是一个，或者当前 Markdown 标签旁边开着的那个。
func (em EdMod) lockTarget() *docs.Doc {
	d := em.CurrentDoc()
	if d != nil && d.Kind == docs.MDPreview {
		return d
	}
	return em.SidePreviewOf(d)
}

// ToggleLockPreview 锁定 / 解锁并排预览：锁定的不跟着换到别的 Markdown 标签。
func (em EdMod) ToggleLockPreview() { em.LockPreview(em.lockTarget()) }

// LockPreview 切换并排预览 pv 锁不锁（标签右键菜单用）。
func (em EdMod) LockPreview(pv *docs.Doc) {
	if pv == nil || pv.Kind != docs.MDPreview || pv.Side.Source == nil {
		return
	}
	pv.Side.Locked = !pv.Side.Locked
	pv.Title = sidePreviewTitle(pv.Side.Source, pv.Side.Locked)
}

// RevealSource 是在预览里双击（VS Code 的 markdown.preview.doubleClickToSwitchToEditor）：回到源码的第 line 行（从 0 起）。
// 并排预览把键盘交给源文件的标签；标签里的预览（⇧⌘V）切回源码。
func (em EdMod) RevealSource(d *docs.Doc, line int) {
	src := d
	switch {
	case d.Kind == docs.MDPreview:
		src = d.Side.Source
		if src == nil || !slices.Contains(em.AllDocs(), src) {
			return
		}
		em.focusDocIn(src)
	case d.Preview:
		d.Preview, d.Anchor = false, ""
		em.a.Win().RequestFocus(FocusEditor)
	default:
		return
	}
	src.JumpTo(docs.Jump{Line: max(line, 0)})
}
