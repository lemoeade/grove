package app

import (
	"context"
	"errors"
	"slices"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
)

// WinMod 是窗口模块：对话框栈、焦点请求、列表请求、禅模式、底栏放大。零值不能用：从 App.Win() 拿。
type WinMod struct{ a *App }

// Win 是窗口模块：对话框栈、焦点请求、列表请求、禅模式、底栏放大。
func (a *App) Win() WinMod { return WinMod{a} }

// 对话框是一个栈（Window.dialogs）：确认（Ask / AskDanger）、出错提示（Fail）、关标签前问存不存、退出或换工作区前的问话、
// 新建分支、工作树、分支 / 标签 / 远程、贮藏、克隆、凭据，都是推上去的一项，后推的画在上面。界面每帧按 Dialogs() 从下往上画，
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
func (*StashDialog) dialog()    {}
func (*StashPick) dialog()      {}
func (*CredReq) dialog()        {}

// Alert 是 Fail 的出错提示（Err）或一句提示。
type Alert struct {
	Err    bool   // 出错：对话框头是红的 ✕，否则是提示
	Title  string // 标题
	Msg    string // 说明
	Detail string // git 原话的最后几行（等宽小字，带"复制"）：git.Explain 认出来时在说明下面，认不出时只有它；不是 git 说的是空的

	ShowOutput func() // 翻到底栏的"输出"看完整的（多一个按钮），nil 为没有
	Again      func() // 回到填好的框改一改再试（多一个按钮，是主按钮），nil 为没有

	repo         *Repo // 是哪个仓库的事，nil 为哪个都不是（failShow）
	overSettings bool  // 画在设置窗口上（ShowDialog）
}

// CloseAsk 是关一个有没保存改动的标签之前问存不存（CloseDoc）。
type CloseAsk struct{ Doc *docs.Doc }

// settingsWin 是跟着工作台窗口的设置窗口。用户在那边时，设置的事在那边说：问的（askSettings）、出错（Alert，仓库的事和能翻到
// "输出"的除外）和窗口底下的提示都画在设置窗口里，不把工作台窗口叫到前面，也不弹在用户没在看的窗口上。
type settingsWin struct {
	front bool   // 用户在设置窗口那边：从它到前台起，到哪个工作台窗口到前台、或它关掉为止（切到别的应用不算离开）
	beat  func() // 设置窗口重读一遍（ui.SettingsView 装上；没开着是 nil）

	list func() []SettingRef // 设置窗口里有哪些项（OnListSettings）
}

// SettingsShown 是设置窗口建好了：beat 让它重读一遍应用的状态。
func (wi WinMod) SettingsShown(beat func()) { wi.a.W.settings.beat = beat }

// OnListSettings 装上列出设置窗口里各项的函数（ui.View）；没装时命令面板不找设置。
func (w *Window) OnListSettings(fn func() []SettingRef) { w.settings.list = fn }

// SettingRefs 是设置窗口里的各项；没装 OnListSettings 时是空的。
func (w *Window) SettingRefs() []SettingRef {
	if w.settings.list == nil {
		return nil
	}
	return w.settings.list()
}

// AtSettings 说用户到设置窗口那边去了（on），或者回到了工作台窗口。
func (wi WinMod) AtSettings(on bool) {
	w := wi.a.W
	if w.settings.front == on {
		return
	}
	w.settings.front = on
	for _, o := range wi.a.Space().peers() { // 菜单栏归最后到前台的那个工作台窗口，不一定是设置窗口跟着的这个
		o.W.Changed()
	}
}

// inSettings 是用户在设置窗口那边，不管它跟着哪个工作台窗口。
func (wi WinMod) inSettings() bool {
	return slices.ContainsFunc(wi.a.Space().peers(), func(o *App) bool { return o.W.settings.front })
}

// SettingsClosed 是设置窗口关了：在它上面问的算取消，出错提示算看过了；还没弹出来的提示归工作台窗口。
func (wi WinMod) SettingsClosed() {
	wi.a.W.settings = settingsWin{}
	wi.dismissIf(overSettings)
	wi.a.W.Changed()
}

// overSettings 是 d 画在设置窗口上。
func overSettings(d Dialog) bool {
	switch d := d.(type) {
	case *ConfirmReq:
		return d.overSettings
	case *Alert:
		return d.overSettings
	}
	return false
}

// Dialogs 是这一帧工作台窗口要画的对话框，从下到上。凭据框和出错框各自排队：同时只露最早的那个（git 一个一个地等；几个仓库都失败了，
// 看完一个再看下一个，正要按 ⏎ 时也不会换成另一个）。
func (wi WinMod) Dialogs() []Dialog { return wi.dialogsIn(false) }

// SettingsDialogs 是这一帧设置窗口要画的（settingsWin），排法一样。
func (wi WinMod) SettingsDialogs() []Dialog { return wi.dialogsIn(true) }

func (wi WinMod) dialogsIn(settings bool) []Dialog {
	out := make([]Dialog, 0, len(wi.a.W.dialogs))
	cred, alert := false, false
	for _, d := range wi.a.W.dialogs {
		if overSettings(d) != settings {
			continue
		}
		var queued *bool
		switch d.(type) {
		case *CredReq:
			queued = &cred
		case *Alert:
			queued = &alert
		}
		if queued != nil {
			if *queued {
				continue
			}
			*queued = true
		}
		out = append(out, d)
	}
	return out
}

// ShowDialog 把 d 推到栈顶（已经在栈里的先拿掉）。用户在设置窗口那边时，出错提示画在那边（settingsWin）。
func (wi WinMod) ShowDialog(d Dialog) {
	if al, ok := d.(*Alert); ok {
		al.overSettings = wi.a.W.settings.front && al.repo == nil && al.ShowOutput == nil
	}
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

// Alerting 是最近弹的那个还开着的出错提示，没有为 nil。
func (wi WinMod) Alerting() *Alert { return Top[*Alert](wi.a) }

// AnswerConfirm 回答确认 q：yes 先关掉再跑它的 Fn（Fn 可能接着问下一个），否则只关掉。
func (wi WinMod) AnswerConfirm(q *ConfirmReq, yes bool) {
	if q == nil {
		return
	}
	fn := q.Fn
	if !yes {
		fn = nil
	}
	wi.answer(q, fn)
}

// AnswerAlt 是选了确认 q 的另一个做法。
func (wi WinMod) AnswerAlt(q *ConfirmReq) { wi.answer(q, q.AltFn) }

// answer 关掉 q，再跑选的 fn（取消是 nil）。
func (wi WinMod) answer(q *ConfirmReq, fn func()) {
	if !wi.Shown(q) {
		return
	}
	wi.Dismiss(q)
	if q.back != FocusNone {
		wi.RequestFocus(q.back)
	}
	if fn != nil {
		fn()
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
		wi.a.Ed().saveAndRemove(q.Doc)
	case 1:
		wi.a.Ed().RemoveDoc(q.Doc)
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
