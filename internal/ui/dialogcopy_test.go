package ui

import (
	"errors"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/askpass"
	"github.com/lemoeade/grove/internal/testutil"
)

// 要拷走的东西点一下就到剪贴板：登录框里让 git 记住的命令、密钥口令的 ssh-add（路径里有空格也能直接跑）、主机的指纹、
// git 的报错。复制了框还在，⏎ 照样是主按钮。
func TestDialogCopy(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, _ := newUI(t, ws, t.TempDir())
	copied := ""
	a.W.Proc.CopyText = func(text string) { copied = text }
	const host = "The authenticity of host 'github.com (140.82.121.4)' can't be established.\nED25519 key fingerprint is SHA256:abc+/9.\n"
	const ask = "Are you sure you want to continue connecting (yes/no/[fingerprint])? "
	cred := func(prompt string) func() app.Dialog {
		return func() app.Dialog {
			q := &app.CredReq{Prompt: askpass.Classify(prompt)}
			a.Win().ShowDialog(q)
			return q
		}
	}
	for _, c := range []struct {
		name, button, want string
		open               func() app.Dialog
		shows, hides       string // 框里该有、不该有的字
	}{
		{name: "登录", button: "复制", want: "git config --global credential.helper osxkeychain", open: cred("Username for 'https://github.com': ")},
		{name: "口令", button: "复制", want: "ssh-add --apple-use-keychain '/tmp/my key'", open: cred("Enter passphrase for key '/tmp/my key': ")},
		{name: "指纹", button: "复制指纹", want: "SHA256:abc+/9", open: cred(host + "This key is not known by any other names.\n" + ask), shows: "140.82.121.4", hides: "authenticity"},
		{name: "指纹：ssh 还说了别的", button: "复制指纹", want: "SHA256:abc+/9", open: cred(host + "No matching host key fingerprint found in DNS.\n" + ask), shows: "No matching host key", hides: "authenticity"},
		{name: "认不出的指纹", open: cred("The authenticity of host 'h (10.0.0.1)' can't be established.\nWhatever ssh says next.\n" + ask), shows: "Whatever ssh says next."},
		{name: "报错", button: "复制", want: "fatal: 一\n  二", open: func() app.Dialog {
			al := &app.Alert{Err: true, Title: "推送失败", Msg: errors.New("一句人话").Error(), Detail: "fatal: 一\n  二"}
			a.Win().ShowDialog(al)
			return al
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			copied = ""
			d := c.open()
			tt.Frame()
			tt.Frame()
			defer func() { a.Win().Dismiss(d); tt.Frame() }()
			if c.shows != "" && !tt.HasText(c.shows) || c.hides != "" && tt.HasText(c.hides) {
				t.Errorf("该有 %q、不该有 %q：%q", c.shows, c.hides, tt.Texts())
			}
			if c.button == "" {
				if _, ok := tt.AccessByRole(wui.RoleButton, "复制指纹"); ok {
					t.Error("没认出指纹还有“复制指纹”")
				}
				return
			}
			mustClick(t, tt, c.button)
			tt.Frame()
			if copied != c.want || !a.Win().Shown(d) {
				t.Errorf("复制到 %q，要 %q；框还在：%v", copied, c.want, a.Win().Shown(d))
			}
		})
	}
}
