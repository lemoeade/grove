package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// dialogs 画窗口里的对话框：快速打开 / 命令面板在下面，上面是 a.Dialogs() 的栈（确认、出错、新建分支、工作树、
// 分支 / 标签 / 远程、克隆、关标签和退出时的"没保存"、凭据），后推的在上面。都走 dialogFrame（命令面板是自己的框，脸对齐）；
// 在栈里就开着，Esc / 点遮罩 / 取消让应用把它拿掉（a.Dismiss）。
func dialogs(a *app.App) {
	palette(a.W.Settings(), a.Ws.PaletteView(), a, a.Palette(), a.Win())
	wui.For(readList(a.Win().Dialogs), func(d app.Dialog) app.Dialog { return d }, func(d app.Dialog) {
		switch d := d.(type) {
		case *app.ConfirmReq:
			confirmDialog(a.Win().AnswerConfirm, d)
		case *app.Alert:
			alertDialog(a.Win().Dismiss, d)
		case *app.WorktreeDialog:
			worktreeDialog(a.Ws, a, a.Win(), a.Wt(), d)
		case *app.RefDialog:
			refDialog(a.Ws, a.Ops(), a.Win(), a, d)
		case *app.CloneDialog:
			cloneDialog(a.Ops(), a.Win(), d)
		case *app.CloseAsk:
			closeDialog(a.Win().AnswerClose, d)
		case *app.Leave:
			leaveDialog(a.Space().LeaveAnswer, a.Space().LeaveQuestion)
		case *app.CredReq:
			credDialog(a.Ops().AnswerCred, a.Ops().Cred, d)
		}
	})
}

// confirmDialog 是 a.Ask / a.AskDanger 的确认：问号（危险的是红的警告和红按钮），⏎ 是确认、Esc 和点遮罩是取消。
func confirmDialog(answerConfirm func(q *app.ConfirmReq, yes bool), q *app.ConfirmReq) {
	kind, btn := dlgQuestion, btnPrimary
	if q.Danger {
		kind, btn = dlgDanger, btnDanger
	}
	no, yes := func() { answerConfirm(q, false) }, func() { answerConfirm(q, true) } // 应用先关掉再跑 Fn：Fn 可能接着问下一个
	dialogFrame(dialogOpts{Kind: kind, Title: q.Title, Note: q.Message, Width: dlgConfirm, Hint: q.Button, Enter: yes}, no, nil, func() {
		dlgButton(i18n.T("取消"), btnPlain, nil, false, no)
		dlgButton(q.Button, btn, nil, true, yes)
	})
}

// alertDialog 是 a.Fail 的出错提示（红的 ✕），一个"好"。认出了 git 的原话时（AlertDetail）说明是一句人话，原话的最后几行等宽小字放在下面、能选中拷走。
func alertDialog(dismiss func(d app.Dialog), al *app.Alert) {
	kind := dlgInfo
	if al.Err {
		kind = dlgError
	}
	var body func()
	width := float32(dlgConfirm)
	if al.Detail != "" {
		width = cloneWidth // 原话里常有地址，宽一档
		body = func() {
			wui.Column().Style(s.Padding(7, 10), s.Radius(ctlRadius), s.Background(s.Palette.Text.Alpha(0.05)), s.MinWidth(0)).Selectable().Children(func() {
				wui.Text(al.Detail).Style(s.Font(mono()), s.FontSize(capFont), s.LineHeight(1.45), s.TextColor(s.Palette.TextMuted), s.MinWidth(0))
			})
		}
	}
	ok := func() { dismiss(al) }
	dialogFrame(dialogOpts{Kind: kind, Title: al.Title, Note: al.Msg, Width: width, Hint: i18n.T("好"), Single: true, Enter: ok}, ok, body, func() {
		if al.ShowOutput != nil {
			dlgButton(i18n.T("显示输出"), btnPlain, nil, false, func() { ok(); al.ShowOutput() })
		}
		dlgButton(i18n.T("好"), btnPrimary, nil, true, ok)
	})
}

// closeDialog 是关一个有没保存改动的标签时的确认：⏎ 保存、Esc 取消。
func closeDialog(answerClose func(q *app.CloseAsk, choice int), q *app.CloseAsk) {
	answer := func(i int) func() { return func() { answerClose(q, i) } }
	o := dialogOpts{Kind: dlgWarning, Title: i18n.Tf("保存对 %s 的修改？", q.Doc.Title), Note: i18n.T("不保存的话这些改动就丢了。"),
		Width: dlgConfirm, Hint: i18n.T("保存"), Enter: answer(2)}
	dialogFrame(o, answer(0), nil, func() {
		dlgButton(i18n.T("取消"), btnPlain, nil, false, answer(0))
		dlgButton(i18n.T("不保存"), btnPlain, nil, false, answer(1))
		dlgButton(i18n.T("保存"), btnPrimary, nil, true, answer(2))
	})
}

// leaveDialog 是退出或换工作区之前问的（app.Leave）：没保存的文件、在跑的 git 写命令、终端里在跑的程序，一步一个。
// 按钮的最后一个是主按钮（⏎），第一个是取消，Esc 和点遮罩和它一样。
func leaveDialog(leaveAnswer func(i int), leaveQuestion func() (title string, msg string, buttons []string)) {
	type step struct{ title, msg, buttons string }
	remake(func() step {
		title, msg, buttons := leaveQuestion()
		return step{title, msg, strings.Join(buttons, "\n")}
	}, func(st step) {
		if st.title == "" {
			return
		}
		answer := func(i int) func() { return func() { leaveAnswer(i) } }
		buttons := strings.Split(st.buttons, "\n")
		last := len(buttons) - 1
		o := dialogOpts{Kind: dlgWarning, Title: st.title, Note: st.msg, Width: dlgConfirm, Hint: buttons[last], Enter: answer(last)}
		dialogFrame(o, answer(0), nil, func() {
			for i, b := range buttons {
				k := btnPlain
				if i == last {
					k = btnPrimary
				}
				dlgButton(b, k, nil, i == last, answer(i))
			}
		})
	})
}
