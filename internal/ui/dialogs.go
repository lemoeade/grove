package ui

import (
	"strings"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
)

// dialogKey 给栈里每个对话框一份自己的元素状态（输入框、焦点）：换了一个对话框框里是新的。
type dialogKey struct{ d app.Dialog }

// dialogs 画窗口里的对话框：快速打开 / 命令面板在下面，上面是 a.Dialogs() 的栈（确认、出错、新建分支、工作树、
// 分支 / 标签 / 远程、克隆、关标签和退出时的"没保存"、凭据），后推的在上面。都走 dialogFrame（命令面板是自己的框，脸对齐）；
// 每个框画的时候 open 是真，Esc / 点遮罩 / 取消把它置假，画完就 a.Dismiss。
func dialogs(a *app.App, c *wui.Context) {
	palette(a.W, a.Ws, a, a.Git(), a.Palette(), a.Win(), c)
	for _, d := range a.Win().Dialogs() {
		cc := c.Key(dialogKey{d})
		switch d := d.(type) {
		case *app.ConfirmReq:
			confirmDialog(a.Win().AnswerConfirm, cc, d)
		case *app.Alert:
			alertDialog(a.Win().Dismiss, cc, d)
		case *app.BranchDialog:
			branchDialog(a.Ws, a.Ops(), a, a.Win(), cc, d)
		case *app.WorktreeDialog:
			worktreeDialog(a.Ws, a, a.Win(), a.Wt(), cc, d)
		case *app.RefDialog:
			refDialog(a.Ws.Repos, a.Ops(), a.Win(), a, cc, d)
		case *app.CloneDialog:
			cloneDialog(a.Ops(), a.Win(), cc, d)
		case *app.CloseAsk:
			closeDialog(a.Win().AnswerClose, cc, d)
		case *app.Leave:
			leaveDialog(a.Space().LeaveAnswer, a.Space().LeaveQuestion, cc, d)
		case *app.CredReq:
			credDialog(a.Ops().AnswerCred, a.Ops().Cred, cc, d)
		}
	}
}

// confirmDialog 是 a.Ask / a.AskDanger 的确认：问号（危险的是红的警告和红按钮），⏎ 是确认、Esc 和点遮罩是取消。
func confirmDialog(answerConfirm func(q *app.ConfirmReq, yes bool), c *wui.Context, q *app.ConfirmReq) {
	kind, btn := dlgQuestion, btnPrimary
	if q.Danger {
		kind, btn = dlgDanger, btnDanger
	}
	yes, open := false, true
	dialogFrame(c, &open, dialogOpts{Kind: kind, Title: q.Title, Note: q.Message, Width: dlgConfirm, Hint: q.Button,
		Enter: func() { yes = true }}, nil, func() {
		if dlgButton(c, i18n.T("取消"), btnPlain, false, false) {
			open = false
		}
		if dlgButton(c, q.Button, btn, false, true) {
			yes = true
		}
	})
	if yes || !open {
		answerConfirm(q, yes) // 先关掉再跑 Fn：Fn 可能接着问下一个
	}
}

// alertDialog 是 a.Fail 的出错提示（红的 ✕），一个"好"。认出了 git 的原话时（AlertDetail）说明是一句人话，原话的最后几行等宽小字放在下面、能选中拷走。
func alertDialog(dismiss func(d app.Dialog), c *wui.Context, al *app.Alert) {
	kind := dlgInfo
	if al.Err {
		kind = dlgError
	}
	ok := false
	var body func()
	width := float32(dlgConfirm)
	if al.Detail != "" {
		t := c.Theme()
		width = cloneWidth // 原话里常有地址，宽一档
		body = func() {
			wui.Column(c).Padding(7, 10).Radius(6).Background(t.Text.Alpha(0.05)).Selectable().MinWidth(0).Children(func() {
				wui.Text(c, al.Detail).Font(mono()).FontSize(10.5).LineHeight(1.45).TextColor(t.TextMuted).MinWidth(0)
			})
		}
	}
	open := true
	dialogFrame(c, &open, dialogOpts{Kind: kind, Title: al.Title, Note: al.Msg, Width: width, Hint: i18n.T("好"),
		Single: true, Enter: func() { ok = true }}, body, func() {
		if dlgButton(c, i18n.T("好"), btnPrimary, false, true) {
			ok = true
		}
	})
	if ok || !open {
		dismiss(al)
	}
}

// branchDialogOpsActs 是 branchDialog 要Git 操作模块做的事（app.OpsMod 满足它）。
type branchDialogOpsActs interface {
	CreateBranch(r *app.Repo, name string, from string)
}

// branchDialogAppActs 是 branchDialog 要应用做的事（*app.App 满足它）。
type branchDialogAppActs interface {
	RepoFor(root string) *app.Repo
}

// branchDialogWinActs 是 branchDialog 要窗口模块做的事（app.WinMod 满足它）。
type branchDialogWinActs interface {
	Dismiss(d app.Dialog)
}

func branchDialog(wsp *app.Workspace, actOps branchDialogOpsActs, actApp branchDialogAppActs, actWin branchDialogWinActs, c *wui.Context, b *app.BranchDialog) {
	r := b.Repo
	if r == nil || actApp.RepoFor(r.Root) != r {
		r = wsp.Current()
	}
	if r == nil {
		actWin.Dismiss(b)
		return
	}
	from := r.Status.Branch
	if b.From != "" {
		from = i18n.Tf("提交 %s", b.From)
	}
	create := func() {
		name := strings.TrimSpace(b.Name)
		if name == "" {
			return
		}
		start := b.From
		actWin.Dismiss(b)
		actOps.CreateBranch(r, name, start)
	}
	ok := strings.TrimSpace(b.Name) != ""
	o := dialogOpts{Title: i18n.T("新建分支"), Note: i18n.Tf("在 %s 里从 %s 新建并切换过去", r.Name, from), Hint: i18n.T("新建")}
	open := true
	dialogFrame(c, &open, o, func() {
		dlgField(c, i18n.T("分支名"), "", func() {
			if dlgInput(c, wui.TextInput(c, b.NameInput()).Placeholder(i18n.T("分支名")).Label(i18n.T("分支名")).AutoFocus()).Submitted() {
				create()
			}
		})
		if name := strings.TrimSpace(b.Name); name != "" {
			cmd := "git switch -c " + name
			if b.From != "" {
				cmd += " " + b.From
			}
			dlgCommand(c, cmd)
		}
	}, func() {
		if dlgButton(c, i18n.T("取消"), btnPlain, false, false) {
			open = false
		}
		if dlgButton(c, i18n.T("新建"), btnPrimary, !ok, false) {
			create()
		}
	})
	if !open {
		actWin.Dismiss(b)
	}
}

// closeDialog 是关一个有没保存改动的标签时的确认：⏎ 保存、Esc 取消。
func closeDialog(answerClose func(q *app.CloseAsk, choice int), c *wui.Context, q *app.CloseAsk) {
	d := q.Doc
	choice, open := -1, true
	o := dialogOpts{Kind: dlgWarning, Title: i18n.Tf("保存对 %s 的修改？", d.Title), Note: i18n.T("不保存的话这些改动就丢了。"),
		Width: dlgConfirm, Hint: i18n.T("保存"), Enter: func() { choice = 2 }}
	dialogFrame(c, &open, o, nil, func() {
		for i, b := range []string{i18n.T("取消"), i18n.T("不保存"), i18n.T("保存")} {
			k := btnPlain
			if i == 2 {
				k = btnPrimary
			}
			if dlgButton(c, b, k, false, i == 2) {
				choice = i
			}
		}
	})
	if choice < 0 && !open {
		choice = 0
	}
	if choice >= 0 {
		answerClose(q, choice)
	}
}

// leaveDialog 是退出或换工作区之前问的（app.Leave）：没保存的文件、在跑的 git 写命令、终端里在跑的程序，一步一个。
// 按钮的最后一个是主按钮（⏎），Esc 和点遮罩答 wui.AlertDismissed（和取消一样）。
func leaveDialog(leaveAnswer func(i int), leaveQuestion func() (title string, msg string, buttons []string), c *wui.Context, l *app.Leave) {
	title, msg, buttons := leaveQuestion()
	choice, open := -1, true
	o := dialogOpts{Kind: dlgWarning, Title: title, Note: msg, Width: dlgConfirm}
	if n := len(buttons); n > 0 {
		o.Hint, o.Enter = buttons[n-1], func() { choice = n - 1 }
	}
	dialogFrame(c, &open, o, nil, func() {
		for i, b := range buttons {
			k := btnPlain
			if i == len(buttons)-1 {
				k = btnPrimary
			}
			if dlgButton(c, b, k, false, i == len(buttons)-1) {
				choice = i
			}
		}
	})
	switch {
	case choice >= 0:
		leaveAnswer(choice)
	case !open:
		leaveAnswer(wui.AlertDismissed)
	}
}
