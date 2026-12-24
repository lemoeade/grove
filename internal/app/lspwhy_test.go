package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// 没有服务器能答时按 F2、⌘.、⌘F12、⇧⌘Space：说要用哪个服务器，按钮当场启用；起来了就能用。
func TestLSPKeySaysWhy(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {}\n")
	alpha.Write("a.lua", "x = 1\n")
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := lspTestApp(t, ws)
	d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	press := func(mods ui.Modifiers, key ui.Key) (bool, Saying) {
		a.Ws.saying = Saying{}
		return a.RunKey(mods, key), a.Ws.saying
	}
	for _, c := range []struct {
		mods ui.Modifiers
		key  ui.Key
		want string
	}{
		{0, ui.KeyF2, "重命名要用 gopls，它还没启用"},
		{ui.Cmd, ui.KeyPeriod, "代码操作要用 gopls，它还没启用"},
		{ui.Cmd, ui.KeyF12, "跳到实现要用 gopls，它还没启用"},
		{ui.Cmd | ui.Shift, ui.KeySpace, "签名帮助要用 gopls，它还没启用"},
	} {
		if ok, s := press(c.mods, c.key); !ok || s.Text != c.want || s.Action != "启用" || s.Kind != SayingNot {
			t.Errorf("按了 %v+%v：%v %+v，要 %q", c.mods, c.key, ok, s, c.want)
		}
	}

	// 键盘不在编辑器这边：键是按给终端、文件树的
	a.Term().st().focused = true
	if ok, s := press(0, ui.KeyF2); ok || s.Text != "" {
		t.Errorf("键盘在终端里：%v %q", ok, s.Text)
	}
	a.Term().st().focused = false

	// 没有内置服务器的语言：直说，没有按钮
	openSynced(t, a, wait, a.Ws.Repos[0], "a.lua")
	if ok, s := press(0, ui.KeyF2); !ok || s.Text != "Lua 没有内置的语言服务器，可以在设置里加一个" || s.Action != "" {
		t.Errorf("Lua：%v %+v", ok, s)
	}
	if why := a.WhyNot(Find("editor.rename")); why != "Lua 没有内置的语言服务器" {
		t.Errorf("Lua 在面板里：%q", why)
	}

	// 从命令面板选也一样：面板关掉，提示带着按钮
	a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	a.Palette().OpenPalette(">跳到类型定义")
	a.Palette().UpdatePalette()
	if n := len(a.Ws.Palette.Items); n == 0 || !strings.HasSuffix(a.Ws.Palette.Items[0].Detail, "gopls 还没启用") {
		t.Fatalf("面板里没写原因：%+v", a.Ws.Palette.Items)
	}
	a.Ws.saying = Saying{}
	a.Palette().AcceptPalette(0)
	if s := a.Ws.saying; a.Ws.Palette.Open || s.Text != "跳到类型定义要用 gopls，它还没启用" || s.Action != "启用" {
		t.Fatalf("从面板选：开着 %v，%+v", a.Ws.Palette.Open, s)
	}

	a.Ws.saying.Run()
	if !a.LSP().LSPOn(langserver.Gopls) || a.Ws.saying.Text != "已启用 gopls" {
		t.Fatalf("按了启用：%v %q", a.LSP().LSPOn(langserver.Gopls), a.Ws.saying.Text)
	}
	a.LSP().SyncLSP(d)
	readyIn(t, a, wait, sp, d, d.Abs)
	if why := a.LSP().RenameSymbolWhy(d); why != "" {
		t.Errorf("就绪了还说 %q", why)
	}
}

// 启用以后发现没装：当场说，按钮复制安装命令；复制过再按一次键就重新找。
func TestLSPKeyNotInstalled(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n")
	useFakeLSP(t, lsptest.Config{}, false, "别的程序")
	a, wait := lspTestApp(t, ws)
	var copied string
	a.W.Proc.CopyText = func(s string) { copied = s }
	d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	a.RunKey(0, ui.KeyF2)
	a.Ws.saying.Run()
	a.LSP().SyncLSP(d)
	const missing = "重命名要用 gopls，这台电脑上没有装"
	wait("说没有装", func() bool { return a.Ws.saying.Text == missing })
	if why := a.LSP().RenameSymbolWhy(d); why != "没有装 gopls" {
		t.Errorf("面板里：%q", why)
	}
	if a.Ws.saying.Action != "复制安装命令" {
		t.Fatalf("按钮：%q", a.Ws.saying.Action)
	}
	a.Ws.saying.Run()
	if !strings.Contains(copied, "gopls") || a.Ws.saying.Text != "已复制安装命令" {
		t.Errorf("复制了 %q，说 %q", copied, a.Ws.saying.Text)
	}
	a.RunKey(0, ui.KeyF2)
	if a.Ws.saying.Text != "正在重启 gopls…" {
		t.Errorf("复制过安装命令再按：%q", a.Ws.saying.Text)
	}
	wait("还是没有装", func() bool { return a.Ws.saying.Text == missing })
	a.Ws.saying = Saying{}
	a.RunKey(0, ui.KeyF2)
	if a.Ws.saying.Text != missing {
		t.Errorf("没复制就再按：%q", a.Ws.saying.Text)
	}
}

// 启用了、没就绪的：正在启动只说一句，停了的给“重启”；交不出去的文件说它自己的原因。
func TestLSPKeyNotReady(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n")
	alpha.Write("big.go", "package main\n\n"+strings.Repeat("// 很长的一行注释\n", 100_000))
	sp, _ := useFakeLSP(t, lsptest.Config{}, false)
	a, wait := lspTestApp(t, ws)
	a.W.Shared.Settings.LangServers = map[string]workspace.LangServer{langserver.Gopls: {On: true}}
	d := openSynced(t, a, wait, a.Ws.Repos[0], "main.go")
	if a.LSP().RenameSymbolWhy(d) != "" { // 还没起好（起好了就没得看，不算错）
		a.RunKey(0, ui.KeyF2)
		if s := a.Ws.saying; s.Text != "gopls 正在启动，好了再按一次" || s.Action != "" {
			t.Errorf("正在启动：%+v", s)
		}
	}
	readyIn(t, a, wait, sp, d, d.Abs)
	a.LSP().LSPStop(langserver.Gopls)
	wait("停了", func() bool { return a.LSP().LSPServers()[0].State == lsp.Stopped })
	a.RunKey(0, ui.KeyF2)
	if s := a.Ws.saying; s.Text != "重命名要用 gopls，它已经停了" || s.Action != "重启" {
		t.Errorf("停了：%+v", s)
	}
	a.Ws.saying.Run()
	wait("又起来了", func() bool { return a.LSP().RenameSymbolWhy(d) == "" })

	openSynced(t, a, wait, a.Ws.Repos[0], "big.go")
	a.RunKey(0, ui.KeyF2)
	if s := a.Ws.saying; s.Text != "文件太大，没有交给语言服务器" || s.Action != "" {
		t.Errorf("太大：%+v", s)
	}
}

// F12 时光标不在名字上：说一声；⌘-点击点在空处不说。
func TestDefinitionNowhere(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\n\nfunc main() {}\n")
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	d := a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	wait("读好", func() bool { return d.Buf != nil && !d.Loading })
	cursorAt(t, d, "\n\n\nfunc", 1)
	a.Ws.saying = Saying{}
	a.LSP().GoToDefinition(d, d.Caret())
	if a.Ws.saying.Text != "" {
		t.Errorf("⌘-点击：%q", a.Ws.saying.Text)
	}
	a.LSP().GoToDefinitionHere(d)
	if a.Ws.saying.Text != "光标不在名字上" {
		t.Errorf("F12：%q", a.Ws.saying.Text)
	}
}
