package app

import (
	"slices"

	"github.com/lemoeade/grove/internal/docs"
)

// 对话框是一个栈（Window.dialogs）：确认（Ask / AskDanger）、出错提示（Fail）、关标签前问存不存、退出或换工作区前的问话、
// 新建分支、工作树、分支 / 标签 / 远程、克隆、凭据，都是推上去的一项，后推的画在上面。界面每帧按 Dialogs() 从下往上画，
// 关掉（取消、Esc、点遮罩、答完）就是 Dismiss——没有各自的"开着"标志。
//
// 栈跟着窗口：换工作区时只留下出错提示（别的都问的是旧工作区里的东西，见 switchTo）。

// Dialog 是栈里的一项。
type Dialog interface{ dialog() }

func (*ConfirmReq) dialog()     {}
func (*Alert) dialog()          {}
func (*CloseAsk) dialog()       {}
func (*Leave) dialog()          {}
func (*BranchDialog) dialog()   {}
func (*WorktreeDialog) dialog() {}
func (*RefDialog) dialog()      {}
func (*CloneDialog) dialog()    {}
func (*CredReq) dialog()        {}

// Alert 是 Fail 的出错提示（Err）或一句提示。
type Alert struct {
	Err    bool   // 出错：对话框头是红的 ✕，否则是提示
	Title  string // 标题
	Msg    string // 说明
	Detail string // git.Explain 认出来时 git 原话的最后几行（等宽小字，在说明下面），否则空
}

// CloseAsk 是关一个有没保存改动的标签之前问存不存（CloseDoc）。
type CloseAsk struct{ Doc *docs.Doc }

// Dialogs 是这一帧要画的对话框，从下到上。凭据框排队：同时只露最早的那个（git 一个一个地等）。
func (a *App) Dialogs() []Dialog {
	out := make([]Dialog, 0, len(a.W.dialogs))
	cred := false
	for _, d := range a.W.dialogs {
		if _, ok := d.(*CredReq); ok {
			if cred {
				continue
			}
			cred = true
		}
		out = append(out, d)
	}
	return out
}

// ShowDialog 把 d 推到栈顶（已经在栈里的先拿掉）。
func (a *App) ShowDialog(d Dialog) {
	a.W.dialogs = append(slices.DeleteFunc(a.W.dialogs, func(x Dialog) bool { return x == d }), d)
}

// Dismiss 关掉 d（不在栈里什么都不做）。
func (a *App) Dismiss(d Dialog) {
	a.W.dialogs = slices.DeleteFunc(a.W.dialogs, func(x Dialog) bool { return x == d })
}

// Shown 是 d 在栈里。
func (a *App) Shown(d Dialog) bool { return slices.Contains(a.W.dialogs, d) }

// dismissIf 关掉 keep 为真的那些。
func (a *App) dismissIf(drop func(Dialog) bool) { a.W.dialogs = slices.DeleteFunc(a.W.dialogs, drop) }

// Top 是栈里最上面的一个 T，没有时是零值。
func Top[T Dialog](a *App) T {
	for i := len(a.W.dialogs) - 1; i >= 0; i-- {
		if d, ok := a.W.dialogs[i].(T); ok {
			return d
		}
	}
	var zero T
	return zero
}

// All 是栈里所有的 T，从下到上。
func All[T Dialog](a *App) []T {
	var out []T
	for _, d := range a.W.dialogs {
		if t, ok := d.(T); ok {
			out = append(out, t)
		}
	}
	return out
}

// Confirming 是最上面那个在问的确认（Ask / AskDanger），没有为 nil。
func (a *App) Confirming() *ConfirmReq { return Top[*ConfirmReq](a) }

// Alerting 是开着的出错提示，没有为 nil。
func (a *App) Alerting() *Alert { return Top[*Alert](a) }

// AnswerConfirm 回答确认 q：yes 先关掉再跑它的 Fn（Fn 可能接着问下一个），否则只关掉。
func (a *App) AnswerConfirm(q *ConfirmReq, yes bool) {
	if q == nil || !a.Shown(q) {
		return
	}
	a.Dismiss(q)
	if yes {
		q.Fn()
	}
}

// Accept 是点了最上面那个确认的按钮（测试和 ⏎ 用）。
func (a *App) Accept() { a.AnswerConfirm(a.Confirming(), true) }

// Cancel 是取消最上面那个确认。
func (a *App) Cancel() { a.AnswerConfirm(a.Confirming(), false) }

// CloseAsking 是在问存不存的关标签，没有为 nil。
func (a *App) CloseAsking() *CloseAsk { return Top[*CloseAsk](a) }

// AnswerClose 回答关标签前的问话：0 取消，1 不保存，2 保存（存上了才关）。
func (a *App) AnswerClose(q *CloseAsk, choice int) {
	if !a.Shown(q) {
		return
	}
	a.Dismiss(q)
	switch choice {
	case 2:
		if a.WriteDoc(q.Doc, true) == nil {
			a.RemoveDoc(q.Doc)
		}
	case 1:
		a.RemoveDoc(q.Doc)
	}
}

// AlertShown 是开着的出错提示（一份拷贝），没开时是零值：测试和日志读标题、说明用，不用先判空。
func (a *App) AlertShown() Alert {
	if al := a.Alerting(); al != nil {
		return *al
	}
	return Alert{}
}
