package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/askpass"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
)

// 地址 → 目录名（git clone 不给目录名时用的那个）；会跑的命令里地址的密码换成 ***。
func TestCloneName(t *testing.T) {
	for u, want := range map[string]string{
		"https://github.com/a/b.git":       "b",
		"https://github.com/a/b":           "b",
		"https://github.com/a/b/":          "b",
		"https://github.com/a/b.git?x=1#y": "b",
		"git@github.com:a/b":               "b",
		"git@github.com:b.git":             "b",
		"ssh://host/p/x.git/":              "x",
		"file:///tmp/src":                  "src",
		"/tmp/src/.git":                    "src",
		" https://h/a/中文.git ":             "中文",
		".git":                             "",
		"":                                 "",
		"https://h/..":                     "",
		"https://h/-x.git":                 "",
	} {
		if got := CloneName(u); got != want {
			t.Errorf("CloneName(%q) = %q，应为 %q", u, got, want)
		}
	}
	for s, want := range map[string]bool{
		"https://github.com/a/b.git": true,
		"git@github.com:a/b":         true,
		"ssh://h/x":                  true,
		"file:///tmp/x":              true,
		"/tmp/x.git":                 true,
		"hello world":                false,
		"https://a\nb":               false,
		"README.md":                  false,
		"":                           false,
	} {
		if LooksGitURL(s) != want {
			t.Errorf("LooksGitURL(%q) 应为 %v", s, want)
		}
	}
	// 剪贴板里、框里贴的：整条命令取出地址，网页换成仓库的地址，别的不动
	for s, want := range map[string]string{
		"git clone https://github.com/a/b.git":                           "https://github.com/a/b.git",
		"  $ git clone --depth 1 'git@github.com:a/b.git' dir\ncd dir\n": "git@github.com:a/b.git",
		"git clone https://github.com/a/b/tree/main":                     "https://github.com/a/b.git",
		"git clone":           "git clone",
		"git clone 哪个":        "git clone 哪个",
		" https://h/a/b.git ": "https://h/a/b.git",
		"github.com/a/b":      "https://github.com/a/b.git",
		"hello world":         "hello world",
	} {
		if got := cloneAddr(s); got != want {
			t.Errorf("cloneAddr(%q) = %q，应为 %q", s, got, want)
		}
	}
	d := CloneDialog{URL: "https://octo:tok-123@h.test/a/b.git", Name: "b", Parent: "/tmp/code", Sub: true}
	if got := d.Command(); got != "git clone --recurse-submodules https://octo:***@h.test/a/b.git /tmp/code/b" {
		t.Errorf("命令 %q", got)
	}
	if got := (&CloneDialog{}).Command(); got != "git clone … …" {
		t.Errorf("什么都没填的命令 %q", got)
	}
	if got := RedactURL("https://octo@h.test/a.git"); got != "https://octo@h.test/a.git" {
		t.Errorf("没有密码的地址被改了：%q", got)
	}
	// 输出栏里记的命令（git remote add …）也遮
	if got := gitCmdLine([]string{"remote", "add", "up", "https://octo:tok-123@h.test/a/b.git"}); got != "$ git remote add up https://octo:***@h.test/a/b.git" {
		t.Errorf("记下的命令 %q", got)
	}
}

// git clone --progress 的几段 stderr → 占位行上的字和百分比。
func TestCloneProgress(t *testing.T) {
	for _, c := range []struct {
		in   string
		text string
		pct  int
		ok   bool
	}{
		{"Cloning into 'b'...", "连接中…", -1, true},
		{"remote: Enumerating objects: 1200, done.", "整理对象", -1, true},
		{"remote: Counting objects:  40% (480/1200)", "整理对象 40%", 40, true},
		{"remote: Compressing objects: 100% (600/600), done.", "整理对象 100%", 100, true},
		{"Receiving objects:  45% (540/1200), 1.20 MiB | 2.40 MiB/s", "接收对象 45%", 45, true},
		{"Resolving deltas:   7% (12/170)", "解析差异 7%", 7, true},
		{"Updating files: 100% (90/90), done.", "检出文件 100%", 100, true},
		{"Submodule 'lib' (https://h/lib.git) registered for path 'lib'", "子模块 lib", -1, true},
		{"warning: You appear to have cloned an empty repository.", "", 0, false},
		{"remote: Total 1200 (delta 170), reused 0", "", 0, false},
	} {
		text, pct, ok := CloneProgress(c.in)
		if text != c.text || pct != c.pct || ok != c.ok {
			t.Errorf("CloneProgress(%q) = %q %d %v，应为 %q %d %v", c.in, text, pct, ok, c.text, c.pct, c.ok)
		}
	}
}

// 打开对话框：剪贴板里像 git 地址就预填（目录名跟着推），不像就空着；放到上次克隆的目录，没有就第一个仓库的父目录。
// 改过目录名就不再跟着地址变。父目录还没有的说会新建，照样能克隆。红字：父目录是文件、目录名带 /、目录已经有了而且不空（空目录可以）。
// 磁盘是后台看的：刚改的这一帧不报磁盘上的错，看完了才报。
func TestCloneDialogPrefill(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	clip := "git@github.com:octo/hello.git"
	a.W.Proc.ReadClipboard = func() string { return clip }

	a.Ops().OpenClone()
	d := a.Ops().CloneDlg()
	if d == nil || d.URL != clip || !d.Prefilled || d.Name != "hello" || untilde(d.Parent) != filepath.Dir(root) {
		t.Fatalf("预填：%+v", *d)
	}
	d.URL = "https://github.com/octo/other/tree/main/docs" // 浏览器里复制来的：框里不动，名字和命令照仓库的
	d.Sync()
	if d.Name != "other" || !strings.HasPrefix(d.Command(), "git clone https://github.com/octo/other.git ") {
		t.Fatalf("网页的地址：%q %q", d.Name, d.Command())
	}
	d.URL = "https://h/a/world.git"
	d.Sync()
	if d.Name != "world" {
		t.Fatalf("目录名没跟着地址：%q", d.Name)
	}
	d.Name = "mine"
	d.Sync()
	d.URL = "https://h/a/other.git"
	d.Sync()
	if d.Name != "mine" {
		t.Fatalf("改过的目录名被换了：%q", d.Name)
	}

	// probed 等后台把现在填的看一遍（again：填的没变也重看，别等 cloneProbeEvery）
	probed := func(again bool) {
		t.Helper()
		if again {
			d.asked, d.probe = cloneProbe{}, cloneProbe{}
		}
		wait("看完磁盘", func() bool { _, ok := a.Ops().cloneProbed(d); return ok })
	}
	parent := t.TempDir()
	d.Parent = parent
	probed(false)
	if p, n := a.Ops().CloneErrs(); p != "" || n != "" || !a.Ops().CloneReady() {
		t.Fatalf("能克隆的：%q %q", p, n)
	}
	d.Parent = filepath.Join(parent, "nope", "deeper")
	if p, _ := a.Ops().CloneErrs(); p != "" || a.Ops().CloneMakes() {
		t.Errorf("还没看磁盘就说了：%q %v", p, a.Ops().CloneMakes())
	}
	probed(false)
	if p, _ := a.Ops().CloneErrs(); p != "" || !a.Ops().CloneMakes() || !a.Ops().CloneReady() {
		t.Errorf("父目录还没有，应能克隆：%q %v", p, a.Ops().CloneMakes())
	}
	file := filepath.Join(parent, "file")
	os.WriteFile(file, nil, 0o644)
	os.Symlink(filepath.Join(parent, "没挂上的盘"), filepath.Join(parent, "broken"))
	for p, want := range map[string]string{
		file:                            "路径里有一段是文件，不是目录",
		filepath.Join(file, "x"):        "路径里有一段是文件，不是目录",
		filepath.Join(parent, "broken"): "没有这个目录",
		"/Volumes/grove-没接上的盘/code":     "没有这个目录",
	} {
		d.Parent = p
		probed(false)
		if got, _ := a.Ops().CloneErrs(); got != want || a.Ops().CloneMakes() || a.Ops().CloneReady() {
			t.Errorf("放到 %s：%q %v，应为 %q", p, got, a.Ops().CloneMakes(), want)
		}
	}
	d.Parent, d.Name = parent, "a/b"
	if _, n := a.Ops().CloneErrs(); n != "目录名里不能有 /" {
		t.Errorf("目录名带 /：%q", n)
	}
	d.Name = "mine"
	os.Mkdir(filepath.Join(parent, "mine"), 0o755)
	probed(false)
	if _, n := a.Ops().CloneErrs(); n != "" {
		t.Errorf("空目录应能克隆进去：%q", n)
	}
	os.WriteFile(filepath.Join(parent, "mine", "x"), nil, 0o644)
	probed(true)
	if _, n := a.Ops().CloneErrs(); n != "已经有这个目录了，而且不是空的" || a.Ops().CloneReady() {
		t.Errorf("不空的目录：%q", n)
	}
	d.URL = ""
	d.Name = "fresh"
	probed(false)
	if p, n := a.Ops().CloneErrs(); p != "" || n != "" || a.Ops().CloneReady() {
		t.Errorf("没填地址：%q %q %v", p, n, a.Ops().CloneReady())
	}

	clip = "hello world"
	a.Ops().OpenClone()
	if a.Ops().CloneDlg().URL != "" || a.Ops().CloneDlg().Prefilled || a.Ops().CloneDlg().Name != "" {
		t.Errorf("剪贴板不是地址也预填了：%+v", a.Ops().CloneDlg())
	}
	a.W.Shared.CloneDir = parent
	a.Ops().OpenClone()
	if untilde(a.Ops().CloneDlg().Parent) != parent {
		t.Errorf("没放到上次克隆的目录：%q", a.Ops().CloneDlg().Parent)
	}

	// 空工作区：放到最近的工作区旁边，找不到的跳过
	e, _ := newTestApp(t, "")
	recent := t.TempDir()
	e.W.Shared.RecentWs = []string{filepath.Join(parent, "没了的"), recent}
	e.Ops().OpenClone()
	if untilde(e.Ops().CloneDlg().Parent) != filepath.Dir(recent) || !e.Ops().CloneOpens() || a.Ops().CloneOpens() {
		t.Errorf("空工作区里先填的：%q", e.Ops().CloneDlg().Parent)
	}
}

// 用 file:// 地址真克隆一个临时仓库（纯路径走硬链接不打进度）：进仓库列表和 state.json 的 added，记住放到的目录，
// 占位没了，输出栏记着命令。再克隆一个不存在的：出错框是 git.Explain 的人话、原话放下面，目录没留下。
// 空工作区里克隆：克隆下来的当工作区打开。
func TestCloneRuns(t *testing.T) {
	t.Cleanup(System.AskpassClose)
	src := testutil.NewRepo(t, "src")
	src.Write("a.txt", "一\n")
	src.Commit("第一个")
	_, ws := testutil.TempRepo(t)
	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws, stateDir)
	parent := t.TempDir()

	a.Win().ShowDialog(&CloneDialog{URL: "file://" + src.Root, Parent: parent})
	a.Ops().CloneDlg().Sync()
	if a.Ops().CloneDlg().Name != "src" || !a.Ops().CloneReady() {
		t.Fatalf("对话框：%+v", a.Ops().CloneDlg())
	}
	a.Ops().StartClone()
	if a.Ops().CloneDlg() != nil || len(a.Ws.Net.Clones) != 1 || !slices.Contains(a.Ops().WritesRunning(), "克隆 src") {
		t.Fatalf("开始后：对话框 %v，占位 %d，在跑 %v", a.Ops().CloneDlg() != nil, len(a.Ws.Net.Clones), a.Ops().WritesRunning())
	}
	wait("克隆完", func() bool { return len(a.Ws.Net.Clones) == 0 })
	dest := filepath.Join(parent, "src")
	if a.Win().Alerting() != nil || a.Ws.saying.Text != "已克隆 src" {
		t.Fatalf("克隆完：提示 %v %q %q，toast %q", a.Win().Alerting() != nil, a.Win().AlertShown().Msg, a.Win().AlertShown().Detail, a.Ws.saying.Text)
	}
	if !slices.ContainsFunc(a.Ws.Repos, func(r *Repo) bool { return git.SamePath(r.Root, dest) }) {
		t.Fatalf("没进仓库列表：%v", repoRoots(a))
	}
	if b, err := os.ReadFile(filepath.Join(dest, "a.txt")); err != nil || string(b) != "一\n" {
		t.Fatalf("克隆下来的 a.txt：%q %v", b, err)
	}
	st, _ := loadState(stateDir)
	if s := st.Sessions[ws]; !slices.ContainsFunc(s.Added, func(p string) bool { return git.SamePath(p, dest) }) || st.CloneDir != parent {
		t.Errorf("state.json：added %v，cloneDir %q", s.Added, st.CloneDir)
	}
	if e := a.W.Output[len(a.W.Output)-1]; e.Failed || e.Title != "$ git clone file://"+src.Root+" src" {
		t.Errorf("输出栏 %+v", e)
	}

	// 失败：原话里认得出的说一句人话
	a.Win().ShowDialog(&CloneDialog{URL: "file://" + filepath.Join(t.TempDir(), "nope.git"), Parent: parent})
	a.Ops().CloneDlg().Sync()
	a.Ops().StartClone()
	wait("克隆失败", func() bool { return len(a.Ws.Net.Clones) == 0 })
	if a.Win().Alerting() == nil || a.Win().AlertShown().Title != "克隆 nope 失败" || a.Win().AlertShown().Msg != "远程仓库不存在，或者没有权限看它。" || !strings.Contains(a.Win().AlertShown().Detail, "does not appear to be a git repository") {
		t.Fatalf("失败框：%q %q %q", a.Win().AlertShown().Title, a.Win().AlertShown().Msg, a.Win().AlertShown().Detail)
	}
	if _, err := os.Stat(filepath.Join(parent, "nope")); err == nil {
		t.Error("失败了还留着目录")
	}

	// 改一改再试：回到填好的那个框，换个地址；放到的目录还没有，克隆时新建
	again := a.Win().Alerting()
	a.Win().Dismiss(again)
	again.Again()
	d := a.Ops().CloneDlg()
	if d == nil || !strings.HasSuffix(d.URL, "nope.git") || d.Parent != parent {
		t.Fatalf("没回到填好的框：%+v", d)
	}
	deep := filepath.Join(parent, "new", "deeper")
	d.Parent, d.Name = deep, "third"
	a.Ops().StartClone()
	wait("再失败一次", func() bool { return len(a.Ws.Net.Clones) == 0 })
	if _, err := os.Stat(filepath.Join(parent, "new")); err == nil {
		t.Error("失败了还留着为它建的上级目录")
	}
	again = a.Win().Alerting()
	a.Win().Dismiss(again)
	again.Again()
	d.URL = "file://" + src.Root
	a.Ops().StartClone()
	wait("改对了", func() bool { return len(a.Ws.Net.Clones) == 0 })
	if _, err := os.Stat(filepath.Join(deep, "third", "a.txt")); err != nil || a.Win().Alerting() != nil {
		t.Fatalf("改对了还没克隆成：%v %q", err, a.Win().AlertShown().Msg)
	}
	a.Ops().OpenClone()
	if untilde(a.Ops().CloneDlg().Parent) != deep {
		t.Errorf("没记住新建的目录：%q", a.Ops().CloneDlg().Parent)
	}
	a.Win().Dismiss(a.Ops().CloneDlg())
	a.Fail("推送失败", errors.New("To h:x\n ! [rejected]        main -> main (fetch first)\nerror: failed to push some refs to 'h:x'\nhint: Updates were rejected\nhint: See git push --help."))
	if a.Win().AlertShown().Msg != "远程有本地没有的提交：先拉取（或变基到远程）再推送。" || a.Win().AlertShown().Detail != "To h:x\n ! [rejected]        main -> main (fetch first)\nerror: failed to push some refs to 'h:x'" {
		t.Errorf("推送被拒：%q %q", a.Win().AlertShown().Msg, a.Win().AlertShown().Detail)
	}
	a.Fail("取消后留下了锁文件", humanErr("仓库里有锁文件：.git/index.lock。"))
	if a.Win().AlertShown().Msg != "仓库里有锁文件：.git/index.lock。" || a.Win().AlertShown().Detail != "" {
		t.Errorf("自己写的话也拿去认了：%q %q", a.Win().AlertShown().Msg, a.Win().AlertShown().Detail)
	}
	a.Win().Dismiss(a.Win().Alerting())

	// 空工作区：克隆下来的当工作区打开
	e, wait2 := newTestAppIn(t, "", t.TempDir())
	if e.Ws.WsPath != "" {
		t.Fatalf("不是空工作区：%q", e.Ws.WsPath)
	}
	e.Win().ShowDialog(&CloneDialog{URL: "file://" + src.Root, Parent: t.TempDir(), Name: "copy"})
	e.Ops().CloneDlg().Sync()
	dest2 := e.Ops().CloneDlg().Dest()
	e.Ops().StartClone()
	wait2("空工作区里克隆完", func() bool { return len(e.Ws.Net.Clones) == 0 && e.Ws.WsPath != "" })
	if !git.SamePath(e.Ws.WsPath, dest2) || (e.Win().Alerting() != nil) {
		t.Errorf("空工作区克隆完：工作区 %q（应为 %q），提示 %q", e.Ws.WsPath, dest2, e.Win().AlertShown().Msg)
	}
	if e.Ws.saying.Text != "已克隆并打开 copy" {
		t.Errorf("空工作区克隆完说的：%q", e.Ws.saying.Text)
	}
}

// fakeSSH 让 ssh:// 地址的克隆走一个脚本（GIT_SSH_COMMAND，测试进程的环境，写命令照样带过去）。
func fakeSSH(t *testing.T, body string) {
	t.Helper()
	script := testutil.Script(t, body)
	t.Setenv("GIT_SSH_COMMAND", script)
	t.Setenv("GIT_SSH_VARIANT", "simple") // 别先拿 -G 探是不是 OpenSSH
}

// 取消：进度到了占位行上；同一个目录不能再克隆；取消后占位没了、只 toast、建了一半的目录删掉。
// 克隆要凭据：框上写的是目录名；框里取消同样只 toast。
func TestCloneCancel(t *testing.T) {
	t.Cleanup(System.AskpassClose)
	_, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	parent := t.TempDir()
	fakeSSH(t, `sleep 0.3
printf 'Receiving objects:  45%% (9/20)\r' >&2
exec sleep 30`)

	a.Win().ShowDialog(&CloneDialog{URL: "ssh://h.test/x.git", Parent: parent})
	a.Ops().CloneDlg().Sync()
	a.Ops().StartClone()
	cl := a.Ws.Net.Clones[0]
	wait("进度", func() bool { return cl.Text == "接收对象 45%" && cl.Pct == 45 })
	a.Win().ShowDialog(&CloneDialog{URL: "ssh://h.test/x.git", Parent: parent})
	a.Ops().CloneDlg().Sync()
	if _, n := a.Ops().CloneErrs(); n != "正在往这个目录克隆" {
		t.Errorf("同一个目录：%q", n)
	}
	a.Win().Dismiss(a.Ops().CloneDlg())
	a.Ops().CancelClone(cl)
	wait("取消完", func() bool { return len(a.Ws.Net.Clones) == 0 })
	if a.Win().Alerting() != nil || a.Ws.saying.Text != "已取消：克隆 x" {
		t.Fatalf("取消后：提示 %v %q，toast %q", a.Win().Alerting() != nil, a.Win().AlertShown().Msg, a.Ws.saying.Text)
	}
	if _, err := os.Stat(filepath.Join(parent, "x")); err == nil {
		t.Error("取消了还留着目录")
	}
	if e := a.W.Output[len(a.W.Output)-1]; !e.Failed || !strings.Contains(e.Text, "已取消：克隆 x") {
		t.Errorf("输出栏 %+v", e)
	}

	fakeSSH(t, `"$SSH_ASKPASS" "git@h.test's password: " >/dev/null || { echo "git@h.test: Permission denied (publickey,password)." >&2; exit 255; }
exec sleep 30`)
	a.Ws.saying = Saying{}
	a.Win().ShowDialog(&CloneDialog{URL: "ssh://git@h.test/y.git", Parent: parent})
	a.Ops().CloneDlg().Sync()
	a.Ops().StartClone()
	wait("凭据框", func() bool { return len(All[*CredReq](a)) == 1 })
	if q := a.Ops().Cred(); q.Repo != "y" || q.Kind != askpass.Other {
		t.Fatalf("克隆的凭据框：%q %+v", q.Repo, q.Prompt)
	}
	a.Ops().AnswerCred(false)
	wait("取消完", func() bool { return len(a.Ws.Net.Clones) == 0 })
	if a.Win().Alerting() != nil || a.Ws.saying.Text != "已取消：克隆 y" {
		t.Fatalf("凭据框取消后：提示 %v %q，toast %q", a.Win().Alerting() != nil, a.Win().AlertShown().Msg, a.Ws.saying.Text)
	}
	if _, err := os.Stat(filepath.Join(parent, "y")); err == nil {
		t.Error("取消了还留着目录")
	}
}

// 克隆失败只删这次克隆自己建的目录：断了的符号链接（指着没挂上的外接盘）、git 起来之前别处刚建的目录都不是。
func TestCloneFailKeepsOthers(t *testing.T) {
	t.Cleanup(System.AskpassClose)
	src := testutil.NewRepo(t, "src")
	_, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	parent := t.TempDir()
	start := func(name string) {
		a.Win().ShowDialog(&CloneDialog{URL: "file://" + src.Root, Parent: parent, Name: name})
		a.Ops().StartClone()
	}
	failed := func(why string) {
		t.Helper()
		wait("克隆失败", func() bool { return len(a.Ws.Net.Clones) == 0 })
		if a.Win().Alerting() == nil || !strings.Contains(a.Win().AlertShown().Msg+a.Win().AlertShown().Detail, why) {
			t.Fatalf("失败框：%+v", a.Win().AlertShown())
		}
		a.Win().Dismiss(a.Win().Alerting())
	}

	link := filepath.Join(parent, "link")
	if err := os.Symlink(filepath.Join(parent, "没挂上的盘", "x"), link); err != nil {
		t.Fatal(err)
	}
	start("link")
	failed("File exists")
	if _, err := os.Lstat(link); err != nil {
		t.Errorf("符号链接没了：%v", err)
	}
	a.Win().ShowDialog(&CloneDialog{URL: "file://" + src.Root, Parent: parent, Name: "link"})
	wait("看完磁盘", func() bool { _, ok := a.Ops().cloneProbed(a.Ops().CloneDlg()); return ok })
	if _, n := a.Ops().CloneErrs(); n == "" {
		t.Error("断了的符号链接，对话框里没说不能用")
	}
	a.Win().Dismiss(a.Ops().CloneDlg())

	release := testutil.HoldGit(t, "clone")
	start("late")
	time.Sleep(50 * time.Millisecond) // 等后台看过目录还不在
	mine := filepath.Join(parent, "late", "mine.txt")
	if err := errors.Join(os.Mkdir(filepath.Dir(mine), 0o755), os.WriteFile(mine, []byte("别处的\n"), 0o644)); err != nil {
		t.Fatal(err)
	}
	release()
	failed("目标目录已经存在，而且不是空的。")
	if _, err := os.Stat(mine); err != nil {
		t.Errorf("别处刚建的目录删了：%v", err)
	}
}

// clone.go：切换工作区后旧克隆的 cloneDone 不得污染新工作区。
func TestCloneDoneAfterSwitch(t *testing.T) {
	alpha, _, _, ws1 := testutil.ThreeRepos(t)
	_, ws2 := testutil.TempRepo(t)
	a, _ := newTestApp(t, ws1)
	t.Cleanup(a.Close)

	oldScope := wsScope(a)
	cl := &Clone{
		URL:    "https://example.com/repo.git",
		Parent: filepath.Dir(alpha.Root),
		Name:   "cloned",
		Dest:   filepath.Join(t.TempDir(), "cloned"),
		ask:    &askOwner{},
		ws:     oldScope,
	}
	a.Space().OpenWorkspace(ws2)
	if oldScope.Alive() {
		t.Fatal("切换工作区后旧 wsScope 应已取消")
	}
	a.Ws.saying = Saying{}
	a.Ops().cloneDone(cl, "", errors.New("network failed"))
	a.Ops().cloneDone(cl, "", nil)
	if a.Ws.saying.Text != "" || a.Win().Alerting() != nil {
		t.Fatalf("旧克隆回调污染了新工作区：toast=%q alert=%v", a.Ws.saying.Text, a.Win().Alerting() != nil)
	}
}
