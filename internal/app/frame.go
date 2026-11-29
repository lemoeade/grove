package app

import (
	"slices"

	"github.com/lemoeade/grove/internal/docs"
)

// 一帧分几段，组合根（ui.root）按这个顺序调：
//
//  1. BeginFrame：菜单、自动保存，再给这一帧要画的每个编辑器标签跑一遍各模块的每帧同步（诊断、语言服务器、
//     行内 blame、代码片段、补全、就地卡、Diff 就地编辑）——界面不再在画的半路自己去调它们；
//  2. 建树：界面只读状态、调方法；
//  3. EndFrame：跑这一帧里 AfterFrame 排下的事（要等列表画完才能动列表的），再看要不要接着画一帧。
//
// 帧阶段只属于窗口：AfterFrame 排的事存在 Window 上，换工作区不丢（排的时候捕获了要动的仓库 / 标签）。

// shownDoc 是这一帧要画在编辑器组里的一个标签和它在不在有键盘的那组。
type shownDoc struct {
	d       *docs.Doc
	focused bool
}

// shownDocs 是这一帧编辑器组里画出来的当前标签（底栏最大化时主区不画，一个也没有）。
func (a *App) shownDocs() []shownDoc {
	if a.BottomMaxed() {
		return nil
	}
	var out []shownDoc
	for _, g := range a.Groups() {
		ds, sel := a.GroupDocs(g)
		if sel >= 0 && sel < len(ds) && ds[sel] != nil {
			out = append(out, shownDoc{ds[sel], g == a.Ws.Grp})
		}
	}
	return out
}

// BeginFrame 在建树之前：跑完每帧都要对一遍的同步，画的时候看到的就是这一帧的样子。
func (a *App) BeginFrame() {
	a.SyncMenu()
	a.AutoSaveTick()
	a.Ws.treeFocused = false // 文件树画出来时再写
	a.Ws.termFocused = false // 终端那一格画出来时再写（底栏和编辑器区的）
	if !a.W.Lay.BottomBar {
		a.Ws.BottomMax = false // 底栏不管怎么关的（换工作区之类），下次打开都是普通高度
	}
	shown := a.shownDocs()
	for _, s := range shown {
		a.docFrame(s.d, s.focused)
	}
	a.W.ticked = a.W.ticked[:0]
	for _, s := range shown {
		a.W.ticked = append(a.W.ticked, s.d)
	}
}

// docFrame 是一个要画的标签这一帧的同步：只对画成编辑器的（读完了、不是预览、图片和专门的视图）。
func (a *App) docFrame(d *docs.Doc, focused bool) {
	switch d.Kind {
	case docs.Diff:
		if d.Info == "" && d.ImgDiff == nil && !d.Loading {
			a.BindDiffEdit(d)
		}
		return
	case docs.ReplacePreview, docs.RefactorPreview, docs.Compare, docs.Rebase, docs.Term, docs.MDPreview:
		return
	}
	if d.Loading || d.Info != "" || d.Bitmap != nil || d.Buf == nil || d.Preview {
		return
	}
	a.SyncInlineBlame(d, focused) // 设置里开着行内 blame：光标行末尾那一条（只在键盘所在那组的当前标签上）
	a.SyncProblems(d)             // 检查报的问题：这个文件的变了才重设诊断
	a.SyncLSP(d)                  // 语言服务器：开着的语言第一次看见时交过去，改了发改动
	a.SnipTick(d)                 // 代码片段：补全里选了的认出来开始跳位，跳位会话跟着改动挪
	a.CompleteTick(d)             // 词补全：敲完一个整词时列表里拿掉它，回车好换行
	a.LSPTick(d)                  // 语言服务器：补全不全时接着问、签名帮助跟着打字、大纲换成服务器的（没开时什么都不做）
	a.SyncPeek(d)                 // 就地卡跟上光标，块没了就关
}

// AfterFrame 排一件这一帧画完再做的事（比如在列表的行循环里选了"移除仓库"：等列表画完再改列表）。
func (a *App) AfterFrame(fn func()) { a.W.after = append(a.W.after, fn) }

// EndFrame 在建树之后：跑 AfterFrame 排的事、跟随当前文件；返回要不要再画一帧（做了事，或者这一帧半路换了要画的
// 标签——新换上的那个还没跑过 BeginFrame 的同步）。
func (a *App) EndFrame() bool {
	redraw := false
	for len(a.W.after) > 0 { // 跑的时候又排了的接着跑
		fns := a.W.after
		a.W.after = nil
		for _, fn := range fns {
			fn()
		}
		redraw = true
	}
	if a.FollowCurrent() {
		redraw = true
	}
	shown := a.shownDocs()
	if len(shown) != len(a.W.ticked) || slices.ContainsFunc(shown, func(s shownDoc) bool { return !slices.Contains(a.W.ticked, s.d) }) {
		redraw = true
	}
	return redraw
}

// RevealDoc 是标签菜单的"在文件树里显示"：切到它的仓库、在树里选中它。
func (a *App) RevealDoc(d *docs.Doc) {
	r := a.RepoOf(d)
	if r == nil {
		return
	}
	for i, x := range a.Ws.Repos {
		if x == r {
			a.SelectRepo(i)
		}
	}
	a.Reveal(r, d.Rel)
}

// 界面每帧报回来的这一帧的情形（指针在哪行、键盘在不在文件树、有没有行在拖）：应用据此分点击和按键、
// 决定 ⌘N 建在哪、拖的时候树不跟着当前文件动。BeginFrame 清掉要每帧重报的那些。

// HoverGitRow 报 Git 栏指针所在的行（-1 为不在哪行上）。
func (a *App) HoverGitRow(i int) { a.Ws.gitHover = i }

// HoverFileRow 报文件树指针所在的行（-1 为不在哪行上）。
func (a *App) HoverFileRow(i int) { a.Ws.fileHover = i }

// FileHovered 是文件树指针所在的行（HoverFileRow 报的），-1 为不在哪行上。
func (a *App) FileHovered() int { return a.Ws.fileHover }

// NoteTreeFocus 报这一帧文件树有没有键盘。
func (a *App) NoteTreeFocus(on bool) { a.Ws.treeFocused = on }

// TreeHasFocus 是这一帧文件树有键盘。
func (a *App) TreeHasFocus() bool { return a.Ws.treeFocused }

// NoteTreeDrag 报这一帧文件树里有没有行在拖。
func (a *App) NoteTreeDrag(on bool) { a.Ws.treeDragging = on }

// TreeDragged 是文件树里有行在拖（这一帧到目前为止、或上一帧报的）。
func (a *App) TreeDragged() bool { return a.Ws.treeDragging }

// TermHasFocus 是这一帧键盘在终端里（底栏或编辑器区）。
func (a *App) TermHasFocus() bool { return a.Ws.termFocused }

// ShowToast 在下一帧显示一句 toast（复制了、跳不到…）；后说的盖掉先说的。
func (a *App) ShowToast(msg string) { a.Ws.Toast = msg }

// TakeToast 拿走等着显示的 toast（界面每帧拿一次，没有是 ""）。
func (a *App) TakeToast() string {
	m := a.Ws.Toast
	a.Ws.Toast = ""
	return m
}

// NoteGroupSize 记下编辑器组 g 这一帧画出来的大小（能不能再分看它，见 CanSplit）。
func (a *App) NoteGroupSize(g *Group, w, h float32) { g.W, g.H = w, h }
