package app

import (
	"context"
	"errors"
	"slices"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/core"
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
func (wi WinMod) Dialogs() []Dialog {
	out := make([]Dialog, 0, len(wi.a.W.dialogs))
	cred := false
	for _, d := range wi.a.W.dialogs {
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
func (wi WinMod) ShowDialog(d Dialog) {
	wi.a.W.dialogs = append(slices.DeleteFunc(wi.a.W.dialogs, func(x Dialog) bool { return x == d }), d)
}

// Dismiss 关掉 d（不在栈里什么都不做）；关掉时若对话框支持取消钩子（如凭据框）则通知其收尾。
func (wi WinMod) Dismiss(d Dialog) {
	if !wi.Shown(d) {
		return
	}
	wi.a.W.dialogs = slices.DeleteFunc(wi.a.W.dialogs, func(x Dialog) bool { return x == d })
	if cd, ok := d.(interface{ cancel() }); ok {
		cd.cancel()
	}
}

// Shown 是 d 在栈里。
func (wi WinMod) Shown(d Dialog) bool { return slices.Contains(wi.a.W.dialogs, d) }

// dismissIf 关掉 drop 为真的那些，并通知支持取消钩子的被关对话框收尾。
func (wi WinMod) dismissIf(drop func(Dialog) bool) {
	var dropped []Dialog
	wi.a.W.dialogs = slices.DeleteFunc(wi.a.W.dialogs, func(x Dialog) bool {
		if drop(x) {
			dropped = append(dropped, x)
			return true
		}
		return false
	})
	for _, d := range dropped {
		if cd, ok := d.(interface{ cancel() }); ok {
			cd.cancel()
		}
	}
}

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
func (wi WinMod) Confirming() *ConfirmReq { return Top[*ConfirmReq](wi.a) }

// Alerting 是开着的出错提示，没有为 nil。
func (wi WinMod) Alerting() *Alert { return Top[*Alert](wi.a) }

// AnswerConfirm 回答确认 q：yes 先关掉再跑它的 Fn（Fn 可能接着问下一个），否则只关掉。
func (wi WinMod) AnswerConfirm(q *ConfirmReq, yes bool) {
	if q == nil || !wi.Shown(q) {
		return
	}
	wi.Dismiss(q)
	if yes {
		q.Fn()
	}
}

// Accept 是点了最上面那个确认的按钮（测试和 ⏎ 用）。
func (wi WinMod) Accept() { wi.AnswerConfirm(wi.Confirming(), true) }

// Cancel 是取消最上面那个确认。
func (wi WinMod) Cancel() { wi.AnswerConfirm(wi.Confirming(), false) }

// CloseAsking 是在问存不存的关标签，没有为 nil。
func (wi WinMod) CloseAsking() *CloseAsk { return Top[*CloseAsk](wi.a) }

// AnswerClose 回答关标签前的问话：0 取消，1 不保存，2 保存（存上了才关）。
func (wi WinMod) AnswerClose(q *CloseAsk, choice int) {
	if !wi.Shown(q) {
		return
	}
	wi.Dismiss(q)
	switch choice {
	case 2:
		wi.ed().saveAndRemove(q.Doc)
	case 1:
		wi.ed().RemoveDoc(q.Doc)
	}
}

// AlertShown 是开着的出错提示（一份拷贝），没开时是零值：测试和日志读标题、说明用，不用先判空。
func (wi WinMod) AlertShown() Alert {
	if al := wi.Alerting(); al != nil {
		return *al
	}
	return Alert{}
}

// openDialog 在后台弹系统的打开面板：Host.OpenDialog 未装时不弹，取消（mygo.ErrCanceled、未选中、期间换了工作区）静默返回，
// 其他错误经 a.Fail 报告，选好了在主线程调 onPick(paths)。
func openDialog(a *App, parent *mygo.Window, opts mygo.OpenDialogOptions, onPick func([]string)) {
	open := a.W.Host.OpenDialog
	if open == nil {
		return
	}
	opts.Parent = parent
	title := opts.Title
	core.Go(wsScope(a), func(context.Context) ([]string, error) {
		return open(opts)
	}, func(paths []string, err error) {
		if err != nil {
			// 选的时候换了工作区：wsScope 取消，apply 拿到的是 context.Canceled，不是出错（以前弹一句 "context canceled"）
			if !errors.Is(err, mygo.ErrCanceled) && !errors.Is(err, context.Canceled) {
				a.Fail(title, err)
			}
			return
		}
		if len(paths) == 0 {
			return
		}
		onPick(paths)
	})
}

// WinMod 是窗口模块：对话框栈、焦点请求、列表请求、禅模式、底栏放大（29 个方法，原来挂在 App 上）。零值不能用：从 App.Win() 拿。
type WinMod struct{ a *App }

// Win 是窗口模块：对话框栈、焦点请求、列表请求、禅模式、底栏放大。
func (a *App) Win() WinMod { return WinMod{a} }

// 窗口模块经过下面的消费者接口用别的模块：每个接口只列它用到的方法（≤8 个），从同名的访问器拿（见 docs/architecture/app.md 的 Modules）。

// winEdDeps 是窗口模块用的编辑器模块方法。
type winEdDeps interface {
	RemoveDoc(d *docs.Doc)
	saveAndRemove(d *docs.Doc)
}

func (wi WinMod) ed() winEdDeps { return wi.a.Ed() }

// winHistDeps 是窗口模块用的历史模块方法。
type winHistDeps interface {
	EnsureHistory(r *Repo)
}

func (wi WinMod) hist() winHistDeps { return wi.a.Hist() }
