package ui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/askpass"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// dlgCase 是一个对话框：open 打开它，typed 是接着在有键盘的那个框里打的字（看冒出红字、命令折行时框有没有跳）。
type dlgCase struct {
	name  string
	open  func()
	typed string
}

// TestDialogsFit 把每一种对话框在最小的窗口里（960×600）打开量一遍，中文英文、一个仓库和几个仓库各一次：框在窗口里，
// 按钮都在框里、在一行、互不重叠，字不出框、不压着按钮，打字冒出红字时标题不动，英文标题只有第一个词大写。
func TestDialogsFit(t *testing.T) {
	for _, lang := range []string{"zh", "en"} {
		for _, many := range []bool{false, true} {
			name := lang + "/一个仓库"
			if many {
				name = lang + "/几个仓库"
			}
			t.Run(name, func(t *testing.T) { dialogsFit(t, lang, many) })
		}
	}
}

func dialogsFit(t *testing.T, lang string, many bool) {
	repo := testutil.NewRepo(t, "internal-payments-reconciliation")
	repo.Write("a.txt", "a\n")
	repo.Commit("初始")
	repo.Write("a.txt", "b\n")
	repo.Commit("第二次")
	repo.Git("tag", "v1.4.0")
	repo.Git("branch", "feature/refund-flow-for-partial-orders")
	repo.Git("remote", "add", "origin", "https://github.com/example/internal-payments-reconciliation.git")
	repo.Git("worktree", "add", "-q", "-b", "side", filepath.Join(filepath.Dir(repo.Root), "internal-payments-reconciliation-side"))
	roots := []string{repo.Root}
	if many {
		roots = append(roots, testutil.NewRepo(t, "web").Root)
	}
	a, tt, wait := newUI(t, testutil.Workspace(t, roots...), "")
	t.Cleanup(func() { i18n.Set("") })
	uitest.Settings(a).Lang = lang
	i18n.Set(lang)
	a.Prefs().ApplySettings()
	tt.SetLocale(i18n.Locale())
	tt.Resize(960, 600)
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("读完", func() bool { return uitest.Idle(r)() && len(uitest.Worktrees(r)) == 1 })
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("打开", func() bool { return uitest.Ready(d) })
	uitest.Buf(d).Set("x" + uitest.Text(d))
	cs, err := git.Log(t.Context(), repo.Root, 0, 10, git.LogQuery{})
	if err != nil || len(cs) != 2 {
		t.Fatal(cs, err)
	}
	wt := uitest.Worktrees(r)[0]
	at := slices.IndexFunc(uitest.Branches(r), func(b git.Branch) bool { return strings.HasPrefix(b.Name, "feature/") })
	full := t.TempDir()
	if err := os.MkdirAll(filepath.Join(full, "web-client", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	cred := func(q string) func() {
		return func() { a.Win().ShowDialog(&app.CredReq{Prompt: askpass.Classify(q), Repo: uitest.RepoName(r)}) }
	}
	cases := []dlgCase{
		{name: "检出", open: func() { a.Ops().Checkout(r, cs[1]) }},
		{name: "还原", open: func() { a.Ops().Revert(r, cs[0]) }},
		{name: "删分支", open: func() { a.Ops().DeleteBranch(r, uitest.Branches(r)[at]) }},
		{name: "删远程", open: func() { a.Ops().DeleteRemote(r, "origin") }},
		{name: "优化", open: func() { a.Ops().Optimize(r) }},
		{name: "恢复默认设置", open: func() { uitest.Settings(a).EditorSize = 15; a.Prefs().ResetSettings() }},
		{name: "出错", open: func() { a.Fail(i18n.T("推送失败"), errors.New("exit status 1")) }},
		{name: "出错带原话", open: func() {
			a.Win().ShowDialog(&app.Alert{Err: true, Title: i18n.T("推送失败"), Msg: i18n.T(git.Explain("! [rejected] main -> main (fetch first)")),
				Detail:     "To https://github.com/example/api-server.git\n ! [rejected]        main -> main (fetch first)\nerror: failed to push some refs",
				ShowOutput: func() {}})
		}},
		{name: "新建分支", open: func() { a.Ops().OpenNewBranch(r, "") }, typed: "fix the bug.."},
		{name: "分支改名", open: func() { a.Ops().OpenRenameBranch(r) }, typed: ".."},
		{name: "新建标签", open: func() { a.Ops().OpenNewTag(r, "") }, typed: "v1.4.0"},
		{name: "删标签", open: func() { a.Ops().OpenDeleteTag(r, git.Tag{Name: "v1.4.0"}) }},
		{name: "远程改名", open: func() { a.Ops().OpenRenameRemote(r, "origin") }, typed: ".."},
		{name: "添加远程", open: func() { a.Ops().OpenAddRemote(r) }, typed: "origin"},
		{name: "新建工作树", open: func() { a.Wt().NewWorktree(r) }, typed: "a b"},
		{name: "新建工作树，长名字", open: func() { a.Wt().NewWorktree(r) }, typed: strings.Repeat("long-", 14) + "name"},
		{name: "已有分支的工作树", open: func() { a.Wt().NewWorktree(r); a.Wt().WtSetNewBranch(false) }},
		{name: "锁定工作树", open: func() { a.Wt().LockWorktree(r, wt) }, typed: "x"},
		{name: "移除工作树", open: func() { a.Wt().RemoveWorktree(r, wt) }},
		{name: "克隆", open: func() { a.Win().ShowDialog(&app.CloneDialog{Parent: t.TempDir()}) }, typed: "https://github.com/example/web-client.git"},
		{name: "克隆，目录占了", open: func() {
			a.Win().ShowDialog(&app.CloneDialog{URL: "https://github.com/example/web-client.git", Name: "web-client", Parent: full, Prefilled: true})
		}},
		{name: "登录", open: cred("Username for 'https://github.com': "), typed: "octo"},
		{name: "密码", open: cred("Password for 'https://octo@github.com': "), typed: "x"},
		{name: "口令", open: cred("Enter passphrase for key '/Users/dev/.ssh/id_ed25519': "), typed: "x"},
		{name: "指纹", open: cred("The authenticity of host 'github.com (140.82.121.4)' can't be established.\nED25519 key fingerprint is SHA256:+DiY3wvvV6TuJJhbpZisF/zLDA0zPMSvHdkr4UvCOqU.\nThis key is not known by any other names.\nAre you sure you want to continue connecting (yes/no/[fingerprint])? ")},
		{name: "别的问题", open: cred("One-time code for octo: "), typed: "1"},
		{name: "关标签", open: func() { a.Win().ShowDialog(&app.CloseAsk{Doc: d}) }},
		{name: "退出", open: func() {
			a.W.Settings().NoKeepUnsaved = true // 没保存的要问
			a.Space().RequestLeave("")
		}},
	}
	seen := map[string]bool{}
	for _, c := range cases {
		c.open()
		tt.Frame()
		if len(a.Win().Dialogs()) == 0 {
			wait(c.name, func() bool { return len(a.Win().Dialogs()) > 0 })
		}
		tt.Frame()
		title, top := dialogFits(t, tt, c.name)
		seen[title] = true
		if lang == "en" {
			sentenceCase(t, c.name, title)
		}
		if c.typed != "" {
			tt.Type(c.typed)
			tt.Frame()
			tt.Frame()
			if _, now := dialogFits(t, tt, c.name+"（打了字）"); now != top {
				t.Errorf("%s：打了字顶边从 %v 跳到 %v", c.name, top, now)
			}
		}
		for _, x := range a.Win().Dialogs() {
			a.Win().Dismiss(x)
		}
		tt.Frame()
	}
	if len(seen) < 20 {
		t.Errorf("只看到 %d 种标题：%v", len(seen), seen)
	}
}

// dialogFits 量开着的那个对话框，返回标题和顶边。
func dialogFits(t *testing.T, tt *uitest.Tester, name string) (string, float32) {
	t.Helper()
	all := tt.AccessAll()
	i := slices.IndexFunc(all, func(x wui.AccessInfo) bool { return x.Role == wui.RoleDialog })
	if i < 0 {
		t.Fatalf("%s：没有对话框", name)
	}
	title, panel := all[i].Name, all[i].Bounds
	if panel.X < dlgEdge || panel.Y < dlgEdge || panel.X+panel.W > 960-dlgEdge || panel.Y+panel.H > 600-dlgEdge {
		t.Errorf("%s：框 %v 离窗口边太近", name, panel)
	}
	inside := func(b wui.Rect) bool {
		return b.X >= panel.X+dlgPad-0.5 && b.Y >= panel.Y+dlgPad-0.5 && b.X+b.W <= panel.X+panel.W-dlgPad+0.5 && b.Y+b.H <= panel.Y+panel.H-dlgPad+0.5
	}
	over := func(a, b wui.Rect) bool {
		return a.X < b.X+b.W-0.5 && b.X < a.X+a.W-0.5 && a.Y < b.Y+b.H-0.5 && b.Y < a.Y+a.H-0.5
	}
	var buttons, texts []wui.AccessInfo
	for _, x := range all[i+1:] {
		switch {
		case x.Role == wui.RoleButton && x.Name != "":
			buttons = append(buttons, x)
		case x.Role == wui.RoleText && x.Name != "":
			texts = append(texts, x)
		default:
			continue
		}
		if x.Bounds.W == 0 || !inside(x.Bounds) {
			t.Errorf("%s：%q 在 %v，出了框 %v", name, x.Name, x.Bounds, panel)
		}
	}
	if len(buttons) == 0 || len(texts) == 0 {
		t.Fatalf("%s：没找到按钮或字：%+v", name, all[i:])
	}
	last, foot := buttons[len(buttons)-1].Bounds, false
	for k, b := range buttons {
		foot = foot || b.Name == i18n.T("取消") // 底下那一行从"取消"开始
		for _, c := range buttons[k+1:] {
			if over(b.Bounds, c.Bounds) {
				t.Errorf("%s：按钮 %q 和 %q 叠在一起", name, b.Name, c.Name)
			}
		}
		if foot && b.Bounds.Y != last.Y {
			t.Errorf("%s：按钮 %q 折到了另一行：%v 和 %v", name, b.Name, b.Bounds, last)
		}
		for _, x := range texts {
			if x.Name != b.Name && !strings.Contains(b.Name, x.Name) && over(b.Bounds, x.Bounds) {
				t.Errorf("%s：%q 压着按钮 %q", name, x.Name, b.Name)
			}
		}
	}
	return title, panel.Y
}

// sentenceCase 看英文标题只有第一个词大写（专名除外）；按钮和菜单里的命令名才每个词大写。
func sentenceCase(t *testing.T, name, title string) {
	t.Helper()
	if _, rest, ok := strings.Cut(title, ": "); ok {
		title = rest
	}
	for i, w := range strings.Fields(title) {
		if i > 0 && unicode.IsUpper([]rune(w)[0]) && !slices.Contains([]string{"HEAD", "Git", "Grove", "UTF-8", "Trash", "Finder"}, strings.Trim(w, "?.,")) {
			t.Errorf("%s：标题 %q 里 %q 不该大写", name, title, w)
		}
	}
}
