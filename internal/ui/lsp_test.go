package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// lspReady 是当前标签的语言服务器就绪了（状态栏上怎么写见 TestLSPStatusItem）。
func lspReady(a *app.App) bool {
	all := a.LSP().LSPStatuses()
	return len(all) > 0 && uitest.ServerState(all[0]) == lsp.Ready
}

// ged 的编辑器里悬停：先给按名字找的，语言服务器的回复到了原地换掉；回复到之前提示关了就不再弹出来（回复进缓存，
// 下次悬停直接用）。
func TestLSPHoverReplace(t *testing.T) {
	uiFakeLSP(t, lsptest.Config{Mode: lsptest.Slow, Delay: 300 * time.Millisecond}, langserver.Gopls)
	a, tt, d, _, wait := openGedFile(t)
	lspOn(t, a, langserver.Gopls)
	wait("就绪", func() bool { tt.Frame(); return lspReady(a) })
	at := uitest.Buf(d).Offset(text.Pos{Line: 10, Col: len("\tfoo")}) // g 里调 foobar 的那处
	wait("符号索引", func() bool { tt.Frame(); return a.LSP().HoverAt(d, at) != nil })
	uitest.Select(d, at, at)
	tt.Frame()

	// 先关掉再等回复：不弹出来
	d.Run(text.ShowHover)
	tt.Frame()
	if uitest.Tip(d) == nil || !strings.Contains(uitest.TipCode(d), "foobar() int") {
		t.Fatalf("先该是按名字找的声明：%+v", uitest.Tip(d))
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	wait("回复进了缓存", func() bool { tt.Frame(); return a.LSP().LSPHover(d, at, nil) != nil })
	tt.Frame()
	if uitest.Tip(d) != nil {
		t.Fatalf("关掉以后回复到了又弹出来：%+v", uitest.Tip(d))
	}

	// 回复已经进了缓存：再悬停直接是服务器的
	d.Run(text.ShowHover)
	tt.Frame()
	if uitest.Tip(d) == nil || uitest.TipCode(d) != "func foobar()" {
		t.Fatalf("缓存里的服务器提示：%+v", uitest.Tip(d))
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()

	// 改了内容（缓存对不上了）：先按名字的，回复到了原地换掉（提示一直开着）
	uitest.Buf(d).Edit(text.Edit{Start: uitest.Buf(d).Len(), End: uitest.Buf(d).Len(), Text: "\n"})
	wait("交过去改动", func() bool { tt.Frame(); return a.LSP().HoverAt(d, at) != nil })
	uitest.Select(d, at, at)
	tt.Frame()
	d.Run(text.ShowHover)
	tt.Frame()
	if uitest.Tip(d) == nil || !strings.Contains(uitest.TipCode(d), "foobar() int") {
		t.Fatalf("改了以后先该是按名字找的：%+v", uitest.Tip(d))
	}
	wait("换成服务器的", func() bool {
		tt.Frame()
		return uitest.Tip(d) != nil && uitest.TipCode(d) == "func foobar()"
	})
}

// lspLabel 是状态栏语言服务器那一项现在的标签（没有时为 ""）。
func lspLabel(tt *uitest.Tester) string {
	for _, st := range []lsp.State{lsp.Idle, lsp.Starting, lsp.Ready, lsp.Failed, lsp.Missing, lsp.Disabled, lsp.Stopped} {
		s := lspStatusLabel(langclient.LSPServerInfo{Name: langserver.Gopls, State: st})
		if shows(tt, s) {
			return s
		}
	}
	return ""
}

// 状态栏的语言服务器：只在当前标签的语言有内置服务器、并且开着时出现；标签带着状态；点开是重启、停止、日志、设置。
func TestLSPStatusItem(t *testing.T) {
	alpha, beta, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.go", "package a\n\nfunc Foo() {}\n")
	beta.Write("notes.txt", "没有语言服务器\n")
	uiFakeLSP(t, lsptest.Config{}, langserver.Gopls)
	a, tt, wait := newUI(t, ws, termState(t, false))
	lspLoaded(a, wait)
	ra, rb := a.RepoFor(alpha.Root), a.RepoFor(beta.Root)
	ready := lspStatusLabel(langclient.LSPServerInfo{Name: langserver.Gopls, State: lsp.Ready})

	// 关着：Go 文件也没有这一项
	d := a.Ed().OpenFile(ra, "a.go", true)
	wait("读好 a.go", func() bool { return uitest.Ready(d) })
	tt.Frame()
	if l := lspLabel(tt); l != "" {
		t.Fatalf("没开语言服务器时状态栏有 %q", l)
	}
	lspOn(t, a, langserver.Gopls)
	wait("就绪", func() bool { tt.Frame(); return shows(tt, ready) })
	if !tt.HasText(langserver.Gopls) {
		t.Errorf("状态栏没写服务器的名字：%q", tt.Texts())
	}
	// 别的仓库里没有内置服务器的文件：没有这一项
	a.Ed().OpenFile(rb, "notes.txt", true)
	tt.Frame()
	if l := lspLabel(tt); l != "" {
		t.Errorf("纯文本标签的状态栏有 %q", l)
	}
	a.Ed().OpenFile(ra, "a.go", true)
	tt.Frame()

	open := func(item string) {
		t.Helper()
		l := lspLabel(tt)
		if l == "" {
			t.Fatalf("状态栏没有语言服务器那一项：%q", tt.Texts())
		}
		mustClick(t, tt, l)
		if tt.Menu() == nil {
			t.Fatal("语言服务器那一项该开弹出菜单")
		}
		want := []string{i18n.Tf("重启 %s", langserver.Gopls), i18n.Tf("停止 %s", langserver.Gopls), i18n.T("显示语言服务器日志"), i18n.T("语言服务器设置…")}
		got := shownMenu(t, tt)
		for _, w := range want {
			if !slices.Contains(got, w) {
				t.Fatalf("菜单 %q 里没有 %q", got, w)
			}
		}
		if err := chooseMenu(t, tt, item); err != nil {
			t.Fatalf("选 %q：%v", item, err)
		}
		tt.Frame()
	}

	// 停止：标签是"已停止"，字淡一档
	open(i18n.Tf("停止 %s", langserver.Gopls))
	stopped := lspStatusLabel(langclient.LSPServerInfo{Name: langserver.Gopls, State: lsp.Stopped})
	wait("停了", func() bool { tt.Frame(); return shows(tt, stopped) })
	// 重启：又就绪
	open(i18n.Tf("重启 %s", langserver.Gopls))
	wait("重启后就绪", func() bool { tt.Frame(); return shows(tt, ready) })
	// 日志：打开底栏的输出页
	open(i18n.T("显示语言服务器日志"))
	if uitest.BottomTab(a) != app.BottomOutput || !uitest.BottomBar(a) {
		t.Errorf("显示日志后底栏 %v、页 %v", uitest.BottomBar(a), uitest.BottomTab(a))
	}
	// 设置：开设置窗口，翻到"语言服务器"页
	opened := 0
	uitest.OnOpenSettings(a, func() { opened++ })
	t.Cleanup(func() { a.W.Proc.TakeSettingsPage() })
	open(i18n.T("语言服务器设置…"))
	if want := a.W.Proc.TakeSettingsPage(); opened != 1 || want != lspPageName {
		t.Fatalf("开设置 %d 次、要翻到 %q", opened, want)
	}
	a.W.Proc.WantSettingsPage(lspPageName) // 看过了放回去，下面的设置窗口取走
	st := newTester(t, SettingsView(a), 860, 900)
	st.SetLocale(i18n.Locale())
	st.Frame()
	if a.W.Proc.TakeSettingsPage() != "" || !st.HasText(i18n.Tf("展开 %s", langserver.Gopls)) {
		t.Fatalf("设置窗口没翻到语言服务器页：%q", st.Texts())
	}

	// 关掉：这一项没了
	a.LSP().LSPToggle(langserver.Gopls)
	tt.Frame()
	if l := lspLabel(tt); l != "" {
		t.Errorf("关了以后状态栏还有 %q", l)
	}
}

// 一个 Python 文件交给 ty 和 ruff：状态栏那一项写 "ty, ruff"，无障碍标签两段各带状态；有一个出错就带琥珀色的点；
// 点开的重启、停止对两个一起，日志、设置照旧。
func TestLSPStatusTwoServers(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.py", "x = 1  # BAD\n")
	sp := uiFakeLSP(t, lsptest.Config{}, langserver.TyServer, langserver.Ruff)
	a, tt, wait := newUI(t, ws, termState(t, false))
	lspLoaded(a, wait)
	lspOn(t, a, langserver.TyServer, langserver.Ruff)
	d := a.Ed().OpenFile(a.RepoFor(alpha.Root), "a.py", true)
	wait("读好 a.py", func() bool { return uitest.Ready(d) })
	label := func(ty, ruff lsp.State) string {
		return lspStatusesLabel([]langclient.LSPServerInfo{{Name: langserver.TyServer, State: ty}, {Name: langserver.Ruff, State: ruff}})
	}
	ready := label(lsp.Ready, lsp.Ready)
	wait("两个都就绪", func() bool { tt.Frame(); return shows(tt, ready) })
	if !tt.HasText("ty, ruff") {
		t.Fatalf("状态栏该写两个名字：%q", tt.Texts())
	}
	if want := i18n.Tf("语言服务器：%s（%s）", langserver.TyServer, lspStateWord(lsp.Ready)) + i18n.Comma() +
		i18n.Tf("语言服务器：%s（%s）", langserver.Ruff, lspStateWord(lsp.Ready)); ready != want {
		t.Errorf("标签 %q", ready)
	}
	open := func(item string) {
		t.Helper()
		cur := ""
		for _, l := range []string{ready, label(lsp.Stopped, lsp.Stopped), label(lsp.Failed, lsp.Ready)} {
			if shows(tt, l) {
				cur = l
			}
		}
		if cur == "" {
			t.Fatalf("状态栏没有那一项：%q", tt.Texts())
		}
		mustClick(t, tt, cur)
		got := shownMenu(t, tt)
		for _, w := range []string{i18n.Tf("重启 %s", "ty, ruff"), i18n.Tf("停止 %s", "ty, ruff"), i18n.T("显示语言服务器日志")} {
			if !slices.Contains(got, w) {
				t.Fatalf("菜单 %q 里没有 %q", got, w)
			}
		}
		if err := chooseMenu(t, tt, item); err != nil {
			t.Fatalf("选 %q：%v", item, err)
		}
		tt.Frame()
	}
	open(i18n.Tf("停止 %s", "ty, ruff"))
	wait("两个都停了", func() bool {
		tt.Frame()
		return shows(tt, label(lsp.Stopped, lsp.Stopped)) && len(sp.Named(langserver.TyServer)) == 0 && len(sp.Named(langserver.Ruff)) == 0
	})
	open(i18n.Tf("重启 %s", "ty, ruff"))
	wait("两个都重启", func() bool { tt.Frame(); return shows(tt, ready) })

	// ty 崩了：ruff 照常，标签里 ty 出错
	sp.Named(langserver.TyServer)[0].Crash()
	wait("ty 出错", func() bool { tt.Frame(); return shows(tt, label(lsp.Failed, lsp.Ready)) })
	if !strings.Contains(lspStatusTip(a.LSP().LSPStatuses()), i18n.Tf("语言服务器：%s（%s）", langserver.Ruff, lspStateWord(lsp.Ready))) {
		t.Errorf("悬停提示：%q", lspStatusTip(a.LSP().LSPStatuses()))
	}
}

// 找不到命令：字是"gopls 未找到"、标签是"未找到"；起不来（不回 initialize）：先转圈"正在启动"，超时后是"出错"带琥珀色的点。
func TestLSPStatusStates(t *testing.T) {
	setup := func(t *testing.T, cfg lsptest.Config, names ...string) (*app.App, *uitest.Tester, func(string, func() bool)) {
		alpha, _, _, ws := testutil.ThreeRepos(t)
		alpha.Write("a.go", "package a\n")
		uiFakeLSP(t, cfg, names...)
		a, tt, wait := newUI(t, ws, termState(t, false))
		lspLoaded(a, wait)
		lspOn(t, a, langserver.Gopls)
		d := a.Ed().OpenFile(a.RepoFor(alpha.Root), "a.go", true)
		wait("读好 a.go", func() bool { return uitest.Ready(d) })
		return a, tt, wait
	}
	t.Run("missing", func(t *testing.T) {
		_, tt, wait := setup(t, lsptest.Config{})
		missing := lspStatusLabel(langclient.LSPServerInfo{Name: langserver.Gopls, State: lsp.Missing})
		wait("未找到", func() bool { tt.Frame(); return shows(tt, missing) })
		if !tt.HasText(i18n.Tf("%s 未找到", langserver.Gopls)) {
			t.Errorf("状态栏的字：%q", tt.Texts())
		}
	})
	t.Run("failed", func(t *testing.T) {
		_, tt, wait := setup(t, lsptest.Config{Mode: lsptest.Garbage}, langserver.Gopls)
		starting := lspStatusLabel(langclient.LSPServerInfo{Name: langserver.Gopls, State: lsp.Starting})
		wait("正在启动", func() bool { tt.Frame(); return shows(tt, starting) })
		failed := lspStatusLabel(langclient.LSPServerInfo{Name: langserver.Gopls, State: lsp.Failed})
		wait("出错", func() bool { tt.Frame(); return shows(tt, failed) })
	})
}

// 跳到仓库外的定义（服务器知道、客户端没开的文件，比如模块缓存）：只读打开，状态栏写"只读 · 不在工作区的仓库里"，
// 打不了字；在里面还能接着跳。
func TestLSPDefinitionOutsideRepos(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\tOutside()\n}\n")
	ext := filepath.Join(t.TempDir(), "modcache", "ext", "outside.go")
	extSrc := "package ext\n\nfunc Outside() {\n\tdeeper()\n}\n\nfunc deeper() {}\n"
	os.MkdirAll(filepath.Dir(ext), 0o755)
	os.WriteFile(ext, []byte(extSrc), 0o644)
	sp := uiFakeLSP(t, lsptest.Config{UTF8: true}, langserver.Gopls)
	a, tt, wait := newUI(t, ws, termState(t, false))
	lspLoaded(a, wait)
	lspOn(t, a, langserver.Gopls)
	d := a.Ed().OpenFile(a.RepoFor(alpha.Root), "main.go", true)
	wait("就绪", func() bool { tt.Frame(); return uitest.Buf(d) != nil && lspReady(a) && len(sp.Live()) == 1 })
	wait("main.go 交过去了", func() bool {
		tt.Frame()
		_, _, ok := sp.Live()[0].Text(lsp.FileURI(uitest.Abs(d)))
		return ok
	})
	sp.Live()[0].Index(lsp.FileURI(ext), extSrc)

	i := strings.Index(uitest.Text(d), "Outside()")
	a.LSP().GoToDefinition(d, i+2)
	wait("开仓库外的", func() bool {
		tt.Frame()
		c := a.Ed().CurrentDoc()
		return c != nil && uitest.Abs(c) == ext && uitest.Ready(c)
	})
	o := a.Ed().CurrentDoc()
	wait("跳到行", func() bool { tt.Frame(); return o.CaretPos().Line == 2 })
	if !uitest.Locked(o) || o.Editable() || !o.ReadOnly() {
		t.Fatalf("仓库外的定义应只读打开：locked=%v editable=%v ro=%v", uitest.Locked(o), o.Editable(), o.ReadOnly())
	}
	if !tt.HasText(i18n.T("只读 · 不在工作区的仓库里")) {
		t.Errorf("状态栏没写只读：%q", tt.Texts())
	}
	if !tt.HasText("outside.go") || !tt.HasText("只读打开") {
		t.Errorf("应提示只读打开：%q", tt.Texts())
	}
	// 打不了字
	a.Win().RequestFocus(app.FocusEditor)
	tt.Frame()
	before := uitest.Text(o)
	tt.Type("zzz")
	tt.Frame()
	if uitest.Text(o) != before || o.Modified() {
		t.Error("只读打开的仓库外文件被改了")
	}
	// 在里面接着跳：仓库外的文件也交给了服务器（这次是客户端打开的）
	wait("仓库外的也交过去了", func() bool {
		tt.Frame()
		_, _, ok := sp.Live()[0].Text(lsp.FileURI(ext))
		return ok
	})
	j := strings.Index(uitest.Text(o), "deeper()")
	a.LSP().GoToDefinition(o, j+1)
	wait("接着跳", func() bool { tt.Frame(); return a.Ed().CurrentDoc() == o && o.CaretPos().Line == 6 })
}
