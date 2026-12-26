package app

// 焦点请求：动作（从面板打开文件、新建终端、展开提交框、点了放大镜…）说"下一帧把键盘给 X"（RequestFocus），
// 界面画到 X 的那一处用 TakeFocus 拿走这个请求、真把焦点给它。键盘只能在一处，所以同一时刻只有一个请求：
// 后说的盖掉先说的（以前每处一个开关，没画出来的那处的开关会一直等着，过后抢走键盘）。
//
// 请求跟着窗口，换工作区时清掉（见 switchTo）。没人拿的请求不能一直等：画完一帧时已经等了 focusTTL 还没被拿走的
// 撤掉（expireFocus）。不按"一帧没拿就撤"：要给的东西常常过几帧才画出来（文件还在读、终端还在起、侧栏刚换页）。

import "time"

// focusTTL 是一个焦点请求最多等多久：够文件读完、终端起来，又不至于几分钟后别处一画出来就抢走键盘。
const focusTTL = 5 * time.Second

// focusState 是窗口里排着的焦点请求和它是什么时候说的。
type focusState struct {
	req FocusReq
	at  time.Time
}

// FocusTarget 是请求把键盘给谁。
type FocusTarget int

const (
	FocusNone     FocusTarget = iota
	FocusEditor               // 有键盘的那组的当前标签（编辑器、图片、Rebase 列表、编辑器区的终端…）
	FocusFiles                // 文件树（输入框收起之后、菜单没选就关了）
	FocusTerminal             // 终端：Term 指名的标签（编辑器区的、或底栏的），nil 为底栏当前的
	FocusTermFind             // 一格终端的查找框（Pane）
	FocusHistory              // 右栏历史的搜索框
	FocusHistList             // 右栏历史的提交列表（搜索框收起之后）
	FocusSearch               // 侧栏搜索框
	FocusResults              // 侧栏搜索的结果列表；都排除了时是中间的"恢复"
	FocusReplace              // 侧栏搜索的替换框
	FocusCommit               // 一个仓库的提交信息框（Repo）
	FocusGit                  // 侧栏 Git 页的列表
	FocusOutline              // 侧栏大纲页的符号树
)

// FocusReq 是一个焦点请求。
type FocusReq struct {
	To   FocusTarget
	Term *TermTab  // FocusTerminal：哪个终端标签，nil 为底栏当前的
	Pane *TermPane // FocusTermFind：哪一格
	Repo *Repo     // FocusCommit：哪个仓库
}

// RequestFocus 请求下一帧把键盘给 to。
func (wi WinMod) RequestFocus(to FocusTarget) { wi.RequestFocusOn(FocusReq{To: to}) }

// RequestTermFocus 请求把键盘给终端标签 tab 里有键盘的那一格（nil 为底栏当前的标签）。
func (wi WinMod) RequestTermFocus(tab *TermTab) {
	wi.RequestFocusOn(FocusReq{To: FocusTerminal, Term: tab})
}

// RequestFocusOn 请求下一帧把键盘给 r 指名的那一个（提交信息框给哪个仓库、查找框给哪一格）。
func (wi WinMod) RequestFocusOn(r FocusReq) { wi.a.W.kbd.focus = focusState{req: r, at: wi.now()} }

// expireFocus 撤掉等了 focusTTL 还没被拿走的请求（EndFrame 调：这一帧画完了它要的东西还是没拿）。
func (wi WinMod) expireFocus() {
	if f := wi.a.W.kbd.focus; f.req.To != FocusNone && wi.now().Sub(f.at) >= focusTTL {
		wi.a.W.kbd.focus = focusState{}
	}
}

// now 是窗口的钟（测试换的 Host.clock，没换为 time.Now）。
func (wi WinMod) now() time.Time {
	if wi.a.W.Host.clock != nil {
		return wi.a.W.Host.clock()
	}
	return time.Now()
}

// Focusing 是还没被拿走的焦点请求（没有时 To 为 FocusNone）。
func (wi WinMod) Focusing() FocusReq { return wi.a.W.kbd.focus.req }

// focusingTerm 是排着的焦点请求要把键盘给终端标签 tab（标签关了时要撤掉）。
func (wi WinMod) focusingTerm(tab *TermTab) bool {
	f := wi.a.W.kbd.focus.req
	return f.To == FocusTerminal && f.Term == tab
}

// keepFocus 记下现在排着的请求，返回的函数把它放回去：一件事顺手要了键盘、而这回不该动键盘时（终端在后台自己退了）。
func (wi WinMod) keepFocus() (restore func()) {
	was := wi.a.W.kbd.focus
	return func() { wi.a.W.kbd.focus = was }
}

// WantsFocus 是有一个给 to 的请求在等着。
func (wi WinMod) WantsFocus(to FocusTarget) bool { return wi.a.W.kbd.focus.req.To == to }

// TakeFocus 拿走给 to 的请求：有就清掉、返回真，界面接着把焦点给它。
func (wi WinMod) TakeFocus(to FocusTarget) bool {
	if wi.a.W.kbd.focus.req.To != to {
		return false
	}
	wi.a.W.kbd.focus = focusState{}
	return true
}

// TakeTermFocus 拿走给终端标签 tab 的请求（inEditor：tab 在编辑器区；请求没指名标签时只给底栏的）。
func (wi WinMod) TakeTermFocus(tab *TermTab, inEditor bool) bool {
	f := wi.a.W.kbd.focus.req
	if f.To != FocusTerminal || f.Term != tab && (f.Term != nil || inEditor) {
		return false
	}
	wi.a.W.kbd.focus = focusState{}
	return true
}

// TakeFocusOn 拿走正好是 r 的请求（提交信息框、查找框：指名的那一个画出来时）。
func (wi WinMod) TakeFocusOn(r FocusReq) bool {
	if wi.a.W.kbd.focus.req != r {
		return false
	}
	wi.a.W.kbd.focus = focusState{}
	return true
}

// DropFocus 撤掉给 to 的请求（给的东西没了、或这回不用给了）；请求的是别的就不动。
func (wi WinMod) DropFocus(to FocusTarget) {
	if wi.a.W.kbd.focus.req.To == to {
		wi.a.W.kbd.focus = focusState{}
	}
}
