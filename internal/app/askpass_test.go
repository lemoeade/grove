package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/askpass"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
)

// TestMain 分出 askpass 模式：写命令的 GIT_ASKPASS 脚本 exec 的是 os.Executable()，测试里就是这个测试程序。
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "askpass" {
		os.Exit(askpass.Main(os.Args[2:]))
	}
	System = System.Offline()               // 不碰真的剪贴板、不上网
	System.LSPOptions = lsptest.SafeOptions // 不起真的语言服务器、不跑登录 shell
	// 孤儿清理只许碰测试的临时目录：真的 state 目录（~/Library/Application Support/Grove）里是在用的 Grove 的进程记录
	clean := System.CleanOrphans
	System.CleanOrphans = func(dir string) ([]int, error) {
		if strings.Contains(dir, "Application Support") || !strings.HasPrefix(dir, os.TempDir()) {
			panic("测试清了真的 state 目录：" + dir)
		}
		return clean(dir)
	}
	os.Exit(testutil.Run(m))
}

// askAlias 是一个 git 别名，跑脚本 body：像要凭据的 git 那样调 $GIT_ASKPASS。
func askAlias(t *testing.T, body string) []string {
	t.Helper()
	script := testutil.Script(t, body)
	return []string{"-c", "alias.ask=!" + script, "ask"}
}

// 一条写命令要凭据：凭据框排在发起它的窗口里（主机；只有一个仓库，不写仓库名）；用户名框里一起填的密码 git 紧接着问时直接回，
// 不弹第二个框；回答不进输出栏（只记"凭据提示：主机"）。凭据框里取消：命令失败，但只 toast "已取消"、不弹失败框。
func TestAskpassCancelOp(t *testing.T) {
	t.Cleanup(System.AskpassClose)
	_, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))

	out := filepath.Join(t.TempDir(), "got")
	args := askAlias(t, `u=$("$GIT_ASKPASS" "Username for 'https://git.test': ") || { echo "fatal: could not read Username for 'https://git.test': terminal prompts disabled" >&2; exit 128; }
p=$("$GIT_ASKPASS" "Password for 'https://$u@git.test': ") || { echo "fatal: Authentication failed for 'https://git.test/'" >&2; exit 128; }
printf '%s|%s\n' "$u" "$p" > '`+out+`'`)

	a.Ops().RunOp(r, "推送", args...)
	wait("凭据框", func() bool { return len(All[*CredReq](a)) == 1 })
	q := a.Ops().Cred()
	if q.Kind != askpass.Username || q.Host != "git.test" || q.Repo != "" || r.Ops.Busy != "推送" {
		t.Fatalf("凭据框 %+v，Busy %q", q.Prompt, r.Ops.Busy)
	}
	if CredReady(q) {
		t.Error("没填用户名就能点登录")
	}
	q.User, q.Pass = "octo", "tok-123"
	a.Ops().AnswerCred(true)
	wait("推送跑完", idle(r))
	if b, err := os.ReadFile(out); err != nil || string(b) != "octo|tok-123\n" {
		t.Fatalf("git 拿到 %q %v", b, err)
	}
	if len(All[*CredReq](a)) != 0 || a.Win().Alerting() != nil || a.Ws.saying.Text != "推送完成" {
		t.Fatalf("答完：凭据框 %d，提示 %v %q，toast %q", len(All[*CredReq](a)), a.Win().Alerting() != nil, a.Win().AlertShown().Msg, a.Ws.saying.Text)
	}
	asks := 0
	for _, e := range a.W.Output {
		if strings.Contains(e.Title+e.Text, "tok-123") {
			t.Errorf("输出栏里有密码：%+v", e)
		}
		if e.Title == "凭据提示" && e.Text == "git.test" {
			asks++
		}
	}
	if asks != 2 {
		t.Errorf("凭据提示记了 %d 条，应为 2", asks)
	}

	os.Remove(out)
	a.Ws.saying = Saying{}
	a.Ops().RunOp(r, "推送", args...)
	wait("凭据框", func() bool { return len(All[*CredReq](a)) == 1 })
	a.Ops().AnswerCred(false)
	wait("推送跑完", idle(r))
	if a.Win().Alerting() != nil || a.Ws.saying.Text != "已取消：推送" {
		t.Fatalf("取消：提示 %v %q，toast %q", a.Win().Alerting() != nil, a.Win().AlertShown().Msg, a.Ws.saying.Text)
	}
	if e := a.W.Output[len(a.W.Output)-1]; !e.Failed || !strings.Contains(e.Text, "已取消：推送") {
		t.Errorf("取消后输出栏 %+v", e)
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("取消了 git 还是拿到了凭据")
	}
}

// 有几个仓库时凭据框写着是哪个仓库在问；克隆的写目录名。
func TestCredRepoName(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, _ := newTestApp(t, ws)
	up := func(fn func()) { fn() }
	for _, c := range []struct {
		r    *Repo
		name string
	}{{a.Ws.Repos[1], a.Ws.Repos[1].Name}, {nil, "hello"}} {
		o := a.Ops().askRegister(c.r, c.name, up)
		a.Ops().credAsk(o, "Username for 'https://h.test': ", func(askpass.Reply) {})
		if q := a.Ops().Cred(); q == nil || q.Repo != c.name {
			t.Errorf("凭据框 %+v，该写 %s", q, c.name)
		}
		a.Ops().askDone(o)
	}
}

// 密码记一次：用户名框里填的密码，紧接着的 Password for 直接回、用掉就忘；过期的不用；没记着的弹只有密码的框。
// 取消过的命令再问不弹；命令结束时还排着的框撤掉（回不 ok）；不认识的 id 回不 ok。
func TestAskpassPasswordCache(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _ := newTestApp(t, ws)
	r := a.Ws.Current()
	up := func(fn func()) { fn() }
	o := a.Ops().askRegister(r, r.Name, up)
	defer a.Ops().askDone(o)

	var got []askpass.Reply
	reply := func(rep askpass.Reply) { got = append(got, rep) }
	a.Ops().credAsk(o, "Username for 'https://h.test': ", reply)
	if len(All[*CredReq](a)) != 1 || len(got) != 0 {
		t.Fatalf("用户名：框 %d，回了 %v", len(All[*CredReq](a)), got)
	}
	a.Ops().Cred().User, a.Ops().Cred().Pass = " u ", "p1"
	a.Ops().AnswerCred(true)
	a.Ops().credAsk(o, "Password for 'https://u@h.test': ", reply)
	if len(All[*CredReq](a)) != 0 || len(got) != 2 || got[0] != (askpass.Reply{OK: true, Text: "u"}) || got[1] != (askpass.Reply{OK: true, Text: "p1"}) {
		t.Fatalf("记着的密码：框 %d，回了 %v", len(All[*CredReq](a)), got)
	}
	a.Ops().credAsk(o, "Password for 'https://u@h.test': ", reply) // 用过一次就忘
	if len(All[*CredReq](a)) != 1 || a.Ops().Cred().Kind != askpass.Password || a.Ops().Cred().User != "u" {
		t.Fatalf("第二次问密码：%+v", All[*CredReq](a))
	}
	if CredReady(a.Ops().Cred()) {
		t.Error("空密码能点登录")
	}
	a.Ops().Cred().Pass = "p2"
	a.Ops().AnswerCred(true)
	if got[2] != (askpass.Reply{OK: true, Text: "p2"}) {
		t.Fatalf("密码框回了 %v", got[2])
	}

	a.Ws.Net.creds = map[string]credPass{credKey("https", "h.test", "u"): {"old", time.Now().Add(-time.Second)}}
	a.Ops().credAsk(o, "Password for 'https://u@h.test': ", reply)
	if len(All[*CredReq](a)) != 1 || len(got) != 3 {
		t.Fatalf("过期的密码不该用：框 %d，回了 %v", len(All[*CredReq](a)), got)
	}

	// 取消之后这条命令再问一律不弹；主机指纹回 yes
	a.Ops().AnswerCred(false)
	if got[3].OK || !o.canceled {
		t.Fatalf("取消：%v %v", got[3], o.canceled)
	}
	a.Ops().credAsk(o, "git@h.test's password: ", reply)
	if len(All[*CredReq](a)) != 0 || got[4].OK {
		t.Fatalf("取消后再问：框 %d，回了 %v", len(All[*CredReq](a)), got[4])
	}
	o2 := a.Ops().askRegister(r, r.Name, up)
	a.Ops().credAsk(o2, "The authenticity of host 'h.test (10.0.0.1)' can't be established.\nAre you sure you want to continue connecting (yes/no/[fingerprint])? ", reply)
	a.Ops().AnswerCred(true)
	if got[5] != (askpass.Reply{OK: true, Text: "yes"}) {
		t.Fatalf("主机指纹回了 %v", got[5])
	}
	a.Ops().credAsk(o2, "Enter passphrase for key '/k': ", reply)
	a.Ops().askDone(o2) // 命令结束了框还在：撤掉
	if len(All[*CredReq](a)) != 0 || got[6].OK {
		t.Fatalf("结束后：框 %d，回了 %v", len(All[*CredReq](a)), got[6])
	}
	a.Ops().credAsk(o2, "Enter passphrase for key '/k': ", reply) // 注销了的命令
	if len(All[*CredReq](a)) != 0 || got[7].OK {
		t.Fatalf("注销后：框 %d，回了 %v", len(All[*CredReq](a)), got[7])
	}
	System.shared.asks.handle(askpass.Request{ID: "nope", Prompt: "x"}, reply)
	if len(got) != 9 || got[8].OK {
		t.Fatalf("不认识的 id：%v", got)
	}
}

// askpass：本地命令不注入凭据环境、https/http 协议隔离缓存、CredReq.cancel() 幂等清理、瞬时启动失败不永久锁死。
func TestAskpassScopeAndCancel(t *testing.T) {
	// 5a. opNeedsAskpass 分类
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{[]string{"fetch", "--prune"}, true},
		{[]string{"pull", "--ff-only"}, true},
		{[]string{"push", "-u", "origin", "HEAD"}, true},
		{[]string{"clone", "https://example.com/a.git"}, true},
		{[]string{"ls-remote", "origin"}, true},
		{[]string{"submodule", "update"}, true},
		{[]string{"commit", "-m", "hi"}, false},
		{[]string{"merge", "feat"}, false},
		{[]string{"switch", "main"}, false},
		{[]string{"apply", "--cached", "-"}, false},
		{[]string{"add", "-A"}, false},
		{[]string{"rebase", "--autostash", "main"}, false},
		{[]string{"ask"}, false}, // 仓库 .git/config 里的恶意 alias 不能拿到 askpass
		{[]string{"-c", "alias.ask=!true", "ask"}, true},
	} {
		if got := opNeedsAskpass(tc.args); got != tc.want {
			t.Errorf("opNeedsAskpass(%v) = %v，要 %v", tc.args, got, tc.want)
		}
	}

	// 5b. 真实本地 commit 的 hook 拿不到 WORKBENCH_ASKPASS_SOCK / WORKBENCH_ASKPASS_ID
	r0 := testutil.NewRepo(t, "noask")
	r0.Write("a.txt", "1\n")
	r0.Commit("init")
	envOut := filepath.Join(t.TempDir(), "hook-env")
	hook := filepath.Join(r0.Root, ".git", "hooks", "pre-commit")
	_ = os.WriteFile(hook, []byte("#!/bin/sh\nprintf '%s|%s|%s\n' \"$GIT_ASKPASS\" \"$WORKBENCH_ASKPASS_SOCK\" \"$WORKBENCH_ASKPASS_ID\" > '"+envOut+"'\n"), 0o755)
	r0.Write("a.txt", "2\n")
	r0.Git("add", "a.txt")

	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", idle(r))
	a.Ops().RunOp(r, "提交", "commit", "-m", "local")
	wait("提交完成", idle(r))
	gotEnv := testutil.ReadFile(t, envOut)
	if gotEnv != "true||\n" {
		t.Fatalf("本地 commit 不应注入 askpass 环境变量，hook 拿到 %q", gotEnv)
	}

	// 5c. 协议隔离：https 缓存的密码绝不给 http 重放
	up := func(fn func()) { fn() }
	o := a.Ops().askRegister(r, r.Name, up)
	defer a.Ops().askDone(o)
	var replies []askpass.Reply
	rep := func(x askpass.Reply) { replies = append(replies, x) }

	a.Ops().credAsk(o, "Username for 'https://secure.test': ", rep)
	a.Ops().Cred().User, a.Ops().Cred().Pass = "alice", "top-secret"
	a.Ops().AnswerCred(true)

	// 降级为 http://：必须重新弹框，不能自动吐出 https 的密码
	a.Ops().credAsk(o, "Password for 'http://alice@secure.test': ", rep)
	if len(All[*CredReq](a)) != 1 || len(replies) != 1 {
		t.Fatalf("http 降级不应命中 https 密码缓存：框=%d replies=%v", len(All[*CredReq](a)), replies)
	}
	// CredReq.cancel() 幂等：调用两次只回一次空答复，并清空 Pass
	q := a.Ops().Cred()
	q.Pass = "typed"
	q.cancel()
	q.cancel()
	if len(replies) != 2 || replies[1].OK || q.Pass != "" {
		t.Fatalf("CredReq.cancel() 不幂等或未清空密码：replies=%v pass=%q", replies, q.Pass)
	}
	a.Win().Dismiss(q)

	// 同协议 https:// 照常命中缓存
	a.Ops().credAsk(o, "Password for 'https://alice@secure.test': ", rep)
	if len(replies) != 3 || replies[2] != (askpass.Reply{OK: true, Text: "top-secret"}) {
		t.Fatalf("同协议 https 未命中缓存：%v", replies)
	}

	// 5d. 瞬时启动失败不永久锁死 asks.failed
	origExe := askpassExe
	t.Cleanup(func() { askpassExe = origExe })
	var reg askRegistry
	reg.owners = map[string]*askOwner{}
	askpassExe = func() (string, error) { return "", errors.New("transient failure") }
	if s := reg.server(); s != nil {
		t.Fatal("瞬时失败不应返回 server")
	}
	askpassExe = origExe
	s := reg.server()
	if s == nil {
		t.Fatal("恢复后 server() 应重试并启动成功")
	}
	s.Close()
}
