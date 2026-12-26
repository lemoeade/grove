package app

import (
	"slices"

	"github.com/lemoeade/grove/internal/docs"
)

// app 里说的"一帧"是界面的一跳（ui/live.go）：一个事件处理完，界面重读一遍状态，不是屏幕刷新一次；没有事件就没有。
// 一帧分几段，界面按这个顺序调：
//
//  1. BeginFrame：菜单、自动保存，再给这一帧要画的每个编辑器标签跑一遍各模块的每帧同步（诊断、语言服务器、
//     行内 blame、代码片段、补全、就地卡、Diff 里直接编辑）——界面不再在画的半路自己去调它们；
//  2. 界面重读状态，变了的地方跟着改；
//  3. EndFrame：跑这一帧里 AfterFrame 排下的事（要等列表画完才能动列表的），再看要不要接着画一帧。
//
// 帧阶段只属于窗口：AfterFrame 排的事存在 Window 上（排的时候捕获了要动的仓库 / 标签），换工作区时没跑的丢掉（SpaceMod.switchTo）。

// shownDoc 是这一帧要画在编辑器组里的一个标签和它在不在有键盘的那组。
type shownDoc struct {
	d       *docs.Doc
	focused bool
}

// shownDocs 是这一帧编辑器组里画出来的当前标签（底栏最大化时主区不画，一个也没有）。
func (a *App) shownDocs() []shownDoc {
	if a.Win().BottomMaxed() {
		return nil
	}
	var out []shownDoc
	for _, g := range a.Ed().Groups() {
		ds, sel := a.Ed().GroupDocs(g)
		if sel >= 0 && sel < len(ds) && ds[sel] != nil {
			out = append(out, shownDoc{ds[sel], g == a.Ed().FocusedGroup()})
		}
	}
	return out
}

// BeginFrame 在建树之前：跑完每帧都要对一遍的同步，画的时候看到的就是这一帧的样子。
func (a *App) BeginFrame() {
	if w := a.W.Windows; w != nil {
		w.trim.drawn(a.W.Proc.MemTrim)
	}
	a.SyncMenu()
	a.Ed().AutoSaveTick()
	a.Ed().hotTick()
	a.Ed().waitTick()
	a.Ed().syncTabPick()
	a.Space().syncAround()
	a.Ws.Tree.beginFrame()
	a.Ws.Term.beginFrame()
	a.Ws.Hist.beginFrame()
	a.Git().beginWtFrame() // 这一帧里各工作树上的 agent 只算一遍
	if !a.W.Lay.BottomBar {
		a.Ws.BottomMax = false // 底栏不管怎么关的（换工作区之类），下次打开都是普通高度
	}
	shown := a.shownDocs()
	for _, s := range shown {
		a.docFrame(s.d, s.focused)
	}
	a.LSP().EditBoxTick(a.Ed().CurrentDoc()) // 改名框、代码操作菜单：换了标签、动了光标就收掉
	a.Palette().beginFrame()
	clear(a.W.ticked) // 关掉的标签别留在底层数组里
	a.W.ticked = a.W.ticked[:0]
	for _, s := range shown {
		a.W.ticked = append(a.W.ticked, s.d)
	}
}

// docFrame 是一个要画的标签这一帧的同步：除了冲突，只对画成编辑器的（读完了、不是预览、图片和专门的视图）。
func (a *App) docFrame(d *docs.Doc, focused bool) {
	if !d.Loading {
		a.Ops().syncConflicts(d) // 冲突条：这一次冲突里解决了几处、解决完了接着留着；图片、二进制的现在是哪一边的
	}
	if d.IsChangeDiff() || IsCompare(d) {
		if d.Info == "" && d.ImgDiff == nil && !d.Loading {
			a.Ops().BindDiffEdit(d)
			a.Ed().noteEdit(d, focused)
		}
		return
	}
	if d.IsReplacePreview() { // 结果、替换词变了，跟着重新生成
		a.Search().SyncPreview(d)
		return
	}
	if !d.TextTab() { // 替换 / 重构预览、变基、终端、Markdown 预览有自己的视图
		return
	}
	if d.Loading || d.Info != "" || d.Image != nil || d.Buf == nil || d.Previewing() {
		return
	}
	a.Hist().SyncInlineBlame(d, focused) // 设置里开着行内 blame：光标行末尾那一条（只在键盘所在那组的当前标签上）
	a.Probs().SyncProblems(d)            // 检查报的问题：这个文件的变了才重设诊断
	a.LSP().SyncLSP(d)                   // 语言服务器：开着的语言第一次看见时交过去，改了发改动
	a.LSP().SnipTick(d)                  // 代码片段：补全里选了的认出来开始跳位，跳位会话跟着改动挪
	a.LSP().CompleteTick(d)              // 词补全：敲完一个整词时列表里拿掉它，回车好换行
	a.LSP().LSPTick(d)                   // 语言服务器：补全不全时接着问、签名帮助跟着打字、大纲换成服务器的（没开时什么都不做）
	a.Search().Shown().syncHits(d)       // 搜索结果在这个文件里的几处跟着字挪（搜索页没开着也挪：F4 照它跳）
	a.Ed().SyncPeek(d)                   // 就地卡跟上光标，块没了就关
	a.Ed().noteEdit(d, focused)          // 上次改动的地方
}

// AfterFrame 排一件这一帧画完再做的事（比如在列表的行循环里选了"移除仓库"：等列表画完再改列表）。
func (a *App) AfterFrame(fn func()) { a.W.after = append(a.W.after, fn) }

// maxAfterRounds 限制同一帧 EndFrame 里连续执行 AfterFrame 回调的轮数，防止自重排回调卡死主线程。
const maxAfterRounds = 16

// EndFrame 在建树之后：跑 AfterFrame 排的事、跟随当前文件；返回要不要再画一帧（做了事，或者这一帧半路换了要画的
// 标签——新换上的那个还没跑过 BeginFrame 的同步）。
func (a *App) EndFrame() bool {
	redraw := false
	a.Git().endWtFrame()
	a.Win().expireFocus()                                                      // 画完这一帧还没人拿、又等够久了的焦点请求不再等（focus.go）
	for rounds := 0; len(a.W.after) > 0 && rounds < maxAfterRounds; rounds++ { // 跑的时候又排了的接着跑，最多 maxAfterRounds 轮
		fns := a.W.after
		a.W.after = nil
		for _, fn := range fns {
			fn()
		}
		redraw = true
	}
	if a.Tree().FollowCurrent() {
		redraw = true
	}
	shown := a.shownDocs()
	if len(shown) != len(a.W.ticked) || slices.ContainsFunc(shown, func(s shownDoc) bool { return !slices.Contains(a.W.ticked, s.d) }) {
		redraw = true
	}
	a.Space().saveTick()
	a.syncItems()
	return redraw
}

// RevealDoc 是标签菜单的"在文件树里显示"：切到它的仓库、在树里选中它。
func (a *App) RevealDoc(d *docs.Doc) {
	r := a.Ed().RepoOf(d)
	if r == nil {
		return
	}
	for i, x := range a.Ws.Repos {
		if x == r {
			a.SelectRepo(i)
		}
	}
	a.Tree().Reveal(r, d.Rel)
}

// NoteSize 记下编辑器组 g 这一帧画出来的大小（能不能再分看它，见 CanSplit）。
func (g *Group) NoteSize(w, h float32) { g.W, g.H = w, h }
