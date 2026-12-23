package ui

import (
	"regexp"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/askpass"
	"github.com/lemoeade/grove/internal/i18n"
)

// credDialog 是 git / ssh 要凭据时的框（a.Cred()，app/askpass.go；排着的一次露一个）：HTTPS 用户名 + 密码 / 令牌、只要密码、
// SSH 密钥口令、确认主机指纹、认不出的提示各一种脸。都是提问的图标，标题前是发起命令的仓库；Esc / 取消 = 回不 ok。
func credDialog(answerCred func(ok bool), cred func() *app.CredReq, q *app.CredReq) {
	submit := func() {
		if app.CredReady(q) {
			answerCred(true)
		}
	}
	cancel := func() {
		if cred() == q {
			answerCred(false)
		}
	}
	o, button, foot, body := credFace(q, submit)
	if q.Repo != "" {
		o.Title = q.Repo + i18n.Colon() + o.Title
	}
	dialogFrame(o, cancel, func() {
		body()
		if foot != "" {
			wui.Text(foot).Selectable().Style(s.FontSize(capFont), s.LineHeight(16.0/capFont), s.TextColor(s.Palette.TextMuted), s.MinWidth(0))
		}
	}, func() {
		dlgCancel(cancel)
		dlgButton(button, btnPrimary, func() bool { return !app.CredReady(q) }, q.Kind == askpass.HostKey, submit)
	})
}

// credFace 是这种提示的脸：标题和说明、主按钮上的字、底下一行小字（可以没有）、要填的。
func credFace(q *app.CredReq, submit func()) (o dialogOpts, button, foot string, body func()) {
	in := q.Inputs()
	// input 是一栏；secret 的遮成点。不遮的那栏是用户名：从英文模式起（密码框系统本来就不让用输入法）
	input := func(label string, p *string, secret, focus bool) {
		box := textField(bound(func() *string { return p }, nil)).Password(secret).OnSubmit(submit)
		if !secret {
			box.Keyboard(wui.KeyboardASCII)
		}
		el := box.Label(label)
		if focus {
			el.AutoFocus()
		}
	}
	field := func(label string, p *string, secret, focus bool) {
		dlgField(label, "", func() { input(label, p, secret, focus) })
	}
	token := i18n.T("GitHub / Gitee 这类 HTTPS 远程要的是个人访问令牌，不是网站密码。")
	remember := i18n.T("要让 git 记住：在终端里 git config --global credential.helper osxkeychain")
	o, button = dialogOpts{Kind: dlgQuestion}, i18n.T("继续")
	switch q.Kind {
	case askpass.Username:
		o.Title, o.Note, button = i18n.Tf("登录 %s", q.Host), token, i18n.T("登录")
		return o, button, remember, func() {
			field(i18n.T("用户名"), in.User, false, true)
			field(i18n.T("密码 / 令牌"), in.Pass, true, false)
		}
	case askpass.Password:
		o.Title, o.Note, button = i18n.Tf("登录 %s", q.Host), token, i18n.T("登录")
		if q.User != "" {
			o.Note = i18n.Tf("用户 %s。", q.User) + token
		}
		return o, button, remember, func() { field(i18n.T("密码 / 令牌"), in.Pass, true, true) }
	case askpass.Passphrase:
		o.Title, o.Note = i18n.T("密钥口令"), i18n.Tf("解开 %s 要口令。", q.Key)
		return o, button, i18n.Tf("不想每次输：在终端里 ssh-add --apple-use-keychain %s", q.Key), func() { field(i18n.T("口令"), in.Pass, true, true) }
	case askpass.HostKey:
		o.Title, o.Width, o.Enter, button = i18n.T("确认远程主机指纹"), 460, submit, i18n.T("继续连接")
		o.Note = i18n.Tf("第一次连 %s：核对下面的指纹和服务方公布的一样再继续，之后 ssh 记在 ~/.ssh/known_hosts 里。", q.Host)
		return o, button, "", func() {
			wui.Column().Style(quoteLook(theme()), s.MinWidth(0)).Selectable().Children(func() {
				wui.Text(q.Prompt.Text).Style(s.Font(mono()), s.FontSize(capFont), s.LineHeight(1.45), s.TextColor(s.Palette.TextMuted), s.MinWidth(0))
			})
		}
	}
	o.Title = q.Title()
	return o, button, "", func() {
		dlgField(i18n.T("回答"), "", func() { input(q.Title(), in.Answer, reSecret.MatchString(q.Prompt.Text), true) })
	}
}

// reSecret 是认不出的提示像在要密码（如 ssh 的 "git@host's password:"、"Enter PIN"）：回答框遮成点。
var reSecret = regexp.MustCompile(`(?i)\b(password|passphrase|pin|token)\b`)
