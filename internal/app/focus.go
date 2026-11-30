package app

// 焦点请求：动作（从面板打开文件、新建终端、展开提交框、点了放大镜…）说"下一帧把键盘给 X"（RequestFocus），
// 界面画到 X 的那一处用 TakeFocus 拿走这个请求、真把焦点给它。键盘只能在一处，所以同一时刻只有一个请求：
// 后说的盖掉先说的（以前每处一个开关，没画出来的那处的开关会一直等着，过后抢走键盘）。
//
// 请求跟着窗口，换工作区时清掉（见 switchTo）。

// FocusTarget 是请求把键盘给谁。
type FocusTarget int

const (
	FocusNone     FocusTarget = iota
	FocusEditor               // 有键盘的那组的当前标签（编辑器、图片、Rebase 列表、编辑器区的终端…）
	FocusFiles                // 文件树（输入框收起之后、菜单没选就关了）
	FocusTerminal             // 终端：Term 指名的标签（编辑器区的、或底栏的），nil 为底栏当前的
	FocusTermFind             // 一格终端的查找框（Pane）
	FocusHistory              // 右栏历史的搜索框
	FocusSearch               // 侧栏搜索框
	FocusReplace              // 侧栏搜索的替换框
	FocusCommit               // 一个仓库的提交信息框（Repo）
)

// FocusReq 是一个焦点请求。
type FocusReq struct {
	To   FocusTarget
	Term *TermTab  // FocusTerminal：哪个终端标签，nil 为底栏当前的
	Pane *TermPane // FocusTermFind：哪一格
	Repo *Repo     // FocusCommit：哪个仓库
}

// RequestFocus 请求下一帧把键盘给 to。
func (wi WinMod) RequestFocus(to FocusTarget) { wi.a.W.focus = FocusReq{To: to} }

// RequestTermFocus 请求把键盘给终端标签 tab 里有键盘的那一格（nil 为底栏当前的标签）。
func (wi WinMod) RequestTermFocus(tab *TermTab) {
	wi.a.W.focus = FocusReq{To: FocusTerminal, Term: tab}
}

// RequestFocusOn 请求下一帧把键盘给 r 指名的那一个（提交信息框给哪个仓库、查找框给哪一格）。
func (wi WinMod) RequestFocusOn(r FocusReq) { wi.a.W.focus = r }

// Focusing 是还没被拿走的焦点请求（没有时 To 为 FocusNone）。
func (wi WinMod) Focusing() FocusReq { return wi.a.W.focus }

// focusingTerm 是排着的焦点请求要把键盘给终端标签 tab（标签关了时要撤掉）。
func (wi WinMod) focusingTerm(tab *TermTab) bool {
	f := wi.a.W.focus
	return f.To == FocusTerminal && f.Term == tab
}

// WantsFocus 是有一个给 to 的请求在等着。
func (wi WinMod) WantsFocus(to FocusTarget) bool { return wi.a.W.focus.To == to }

// TakeFocus 拿走给 to 的请求：有就清掉、返回真，界面接着把焦点给它。
func (wi WinMod) TakeFocus(to FocusTarget) bool {
	if wi.a.W.focus.To != to {
		return false
	}
	wi.a.W.focus = FocusReq{}
	return true
}

// TakeTermFocus 拿走给终端标签 tab 的请求（inEditor：tab 在编辑器区；请求没指名标签时只给底栏的）。
func (wi WinMod) TakeTermFocus(tab *TermTab, inEditor bool) bool {
	f := wi.a.W.focus
	if f.To != FocusTerminal || f.Term != tab && (f.Term != nil || inEditor) {
		return false
	}
	wi.a.W.focus = FocusReq{}
	return true
}

// TakeFocusOn 拿走正好是 r 的请求（提交信息框、查找框：指名的那一个画出来时）。
func (wi WinMod) TakeFocusOn(r FocusReq) bool {
	if wi.a.W.focus != r {
		return false
	}
	wi.a.W.focus = FocusReq{}
	return true
}

// DropFocus 撤掉给 to 的请求（给的东西没了、或这回不用给了）；请求的是别的就不动。
func (wi WinMod) DropFocus(to FocusTarget) {
	if wi.a.W.focus.To == to {
		wi.a.W.focus = FocusReq{}
	}
}
