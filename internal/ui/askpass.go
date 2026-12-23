package ui

import (
	"regexp"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/askpass"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/shellrun"
)

// credDialog 是 git / ssh 要凭据时的框（a.Cred()，app/askpass.go；排着的一次露一个）：HTTPS 用户名 + 密码 / 令牌、只要密码、
// SSH 密钥口令、确认主机指纹、认不出的提示各一种脸。都是提问的图标，标题前是发起命令的仓库；Esc / 取消 = 回不 ok。
func credDialog(answerCred func(ok bool), cred func() *app.CredReq, q *app.CredReq, copyText func(text string)) {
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
	f := credFaceOf(q, submit)
	if q.Repo != "" {
		f.Title = q.Repo + i18n.Colon() + f.Title
	}
	dialogFrame(f.dialogOpts, cancel, func() {
		f.body()
		if f.cmd != "" {
			wui.Column().Style(s.Gap(4), s.MinWidth(0)).Children(func() {
				wui.Text(f.hint).Style(s.FontSize(noteFont), s.LineHeight(16.0/noteFont), s.TextColor(s.Palette.TextMuted), s.MinWidth(0))
				dlgOutput(f.cmd, i18n.T("复制命令，到终端里自己跑"), copyText)
			})
		}
	}, func() {
		dlgCancel(cancel)
		if q.Finger != "" {
			dlgButton(i18n.T("复制指纹"), btnPlain, nil, false, func() { copyText(q.Finger) })
		}
		dlgButton(f.button, btnPrimary, func() bool { return !app.CredReady(q) }, q.Kind == askpass.HostKey, submit)
	})
}

// credFace 是一种提示的脸：标题和说明、主按钮上的字、要填的，和以后不用再填的办法（hint 一句话，cmd 要到终端里跑的命令；可以没有）。
type credFace struct {
	dialogOpts
	button, hint, cmd string
	body              func()
}

// tokenOnly 是只认个人访问令牌、不认网站密码的几家。
var tokenOnly = map[string]bool{"github.com": true, "gitlab.com": true, "gitee.com": true, "bitbucket.org": true}

// credFaceOf 是 q 的脸。
func credFaceOf(q *app.CredReq, submit func()) (f credFace) {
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
	token := i18n.T("有的服务只认个人访问令牌，不认网站密码。")
	if tokenOnly[q.Host] {
		token = i18n.T("要的是个人访问令牌，不是网站密码。")
	}
	f.Kind, f.button = dlgQuestion, i18n.T("继续")
	switch q.Kind {
	case askpass.Username, askpass.Password:
		f.Title, f.Note, f.button = i18n.Tf("登录 %s", q.Host), token, i18n.T("登录")
		f.hint, f.cmd = i18n.T("要让 git 记住，在终端里跑："), "git config --global credential.helper osxkeychain"
		if q.Kind == askpass.Username {
			f.body = func() {
				field(i18n.T("用户名"), in.User, false, true)
				field(i18n.T("密码 / 令牌"), in.Pass, true, false)
			}
			return f
		}
		if q.User != "" {
			f.Note = i18n.Tf("用户 %s。", q.User) + token
		}
		f.body = func() { field(i18n.T("密码 / 令牌"), in.Pass, true, true) }
	case askpass.Passphrase:
		f.Title, f.Note = i18n.T("密钥口令"), i18n.Tf("解开 %s 要口令。", files.Tilde(q.Key))
		f.hint, f.cmd = i18n.T("不想每次输，在终端里跑："), "ssh-add --apple-use-keychain "+shellrun.Quote(q.Key)
		f.body = func() { field(i18n.T("口令"), in.Pass, true, true) }
	case askpass.HostKey:
		f.Title, f.Note = i18n.Tf("第一次连 %s", q.Host), i18n.T("和服务方公布的指纹一样再继续，之后不再问。")
		f.Width, f.Enter, f.button = dlgWide, submit, i18n.T("继续连接")
		f.body = func() {
			if q.Finger == "" { // 认不出的格式照贴原文
				dlgQuote(q.Prompt.Text)
				return
			}
			dlgFacts([][2]string{{i18n.T("IP 地址"), q.Addr}, {i18n.T("类型"), q.KeyType}, {i18n.T("指纹"), q.Finger}})
			if q.Extra != "" { // 如这把钥匙在 known_hosts 里已经有别的名字
				dlgQuote(q.Extra)
			}
		}
	default:
		f.Title = q.Title()
		f.body = func() {
			dlgField(i18n.T("回答"), "", func() { input(q.Title(), in.Answer, reSecret.MatchString(q.Prompt.Text), true) })
		}
	}
	return f
}

// reSecret 是认不出的提示像在要密码（如 ssh 的 "git@host's password:"、"Enter PIN"）：回答框遮成点。
var reSecret = regexp.MustCompile(`(?i)\b(password|passphrase|pin|token)\b`)
