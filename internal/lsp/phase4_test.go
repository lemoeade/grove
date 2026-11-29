package lsp_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
)

// 第 4 期：新的内置服务器、自定义服务器（校验、优先级、换集合时只停改了的）、进程一起来就退出的错误、孤儿记录。

func TestPhase4Builtins(t *testing.T) {
	ss := lsp.Specs()
	var names []string
	for _, s := range ss {
		names = append(names, s.Name)
		if s.Custom || s.Install == "" || len(s.Cmd) == 0 {
			t.Errorf("%s：%+v", s.Name, s)
		}
	}
	if !slices.Equal(names, []string{langserver.Gopls, langserver.TSServer, langserver.Clangd, langserver.RustAnalyzer, langserver.TyServer, langserver.Ruff}) {
		t.Fatalf("内置的服务器 %q", names)
	}
	if !slices.Equal(names, langserver.Builtins) { // workspace 按 langserver.Builtins 认内置的，两边要一致
		t.Fatalf("langserver.Builtins %q 和 Specs %q 不一致", langserver.Builtins, names)
	}
	for path, want := range map[string]string{
		"a.c": langserver.Clangd, "a.H": langserver.Clangd, "a.cpp": langserver.Clangd, "a.mm": langserver.Clangd, "a.m": langserver.Clangd,
		"a.rs": langserver.RustAnalyzer, "a.py": langserver.TyServer, "a.pyi": langserver.TyServer, "a.pyw": langserver.TyServer, "a.go": langserver.Gopls, "a.zig": "",
	} {
		sp, ok := lsp.SpecForPath(path)
		if sp.Name != want || ok != (want != "") {
			t.Errorf("%s 归 %q，要 %q", path, sp.Name, want)
		}
	}
	for lang, want := range map[string]string{"C": langserver.Clangd, "C++": langserver.Clangd, "Rust": langserver.RustAnalyzer, "Python": langserver.TyServer} {
		if sp, _ := lsp.SpecFor(lang); sp.Name != want {
			t.Errorf("%s 归 %q", lang, sp.Name)
		}
	}

	// ruff：附加的服务器，从不“管”文件（SpecFor、SpecForPath、Resolve 都跳过它），Extras 里才有；不信任仓库、不执行命令
	rf := ss[len(ss)-1]
	if !rf.Extra || !slices.Equal(rf.Cmd, []string{"ruff", "server", "--untrusted-workspace"}) || !rf.Folders ||
		len(rf.EditCommands) != 0 || rf.InitOptions != nil || rf.Install != "uv tool install ruff@latest" ||
		!slices.Equal(rf.Langs, []string{"Python"}) {
		t.Errorf("ruff 的 Spec：%+v", rf)
	}
	for _, ext := range []string{".py", ".pyi", ".pyw"} {
		if rf.LanguageID("a"+ext) != "python" {
			t.Errorf("ruff 的 %s：%q", ext, rf.LanguageID("a"+ext))
		}
	}
	if b, _ := json.Marshal(lsp.RuffNoSyntaxErrors(rf).InitOptions); string(b) != `{"settings":{"showSyntaxErrors":false}}` {
		t.Errorf("RuffNoSyntaxErrors：%s", b)
	}
	if sp, ok := lsp.Resolve([]lsp.Spec{rf}, "a.py"); ok {
		t.Errorf("只有 ruff 时 a.py 不该有主服务器：%s", sp.Name)
	}
	if sp, ok := lsp.Resolve(ss, "a.py"); !ok || sp.Name != langserver.TyServer {
		t.Errorf("a.py 的主服务器 %q", sp.Name)
	}
	pyls, err := lsp.CustomSpec(langserver.Custom{Name: "pyls", Command: "pyls", Exts: []string{".py"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		specs      []lsp.Spec
		path, lang string
		want       []string
	}{
		{ss, "a.py", "Python", []string{langserver.Ruff}},
		{[]lsp.Spec{rf}, "a.pyi", "Python", []string{langserver.Ruff}},
		{[]lsp.Spec{pyls, rf}, "a.py", "Python", []string{langserver.Ruff}},
		{ss, "a.go", "Go", nil},
		{ss, "a.txt", "Python", nil}, // 扩展名不归它
		{ss, "a.py", "纯文本", nil},     // 编辑器语言不是 Python
		{[]lsp.Spec{pyls}, "a.py", "Python", nil},
	} {
		var got []string
		for _, sp := range lsp.Extras(c.specs, c.path, c.lang) {
			got = append(got, sp.Name)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("Extras(%s, %s) = %q，要 %q", c.path, c.lang, got, c.want)
		}
	}

	// clangd：不建后台索引、不执行编译器、每个根一个进程
	c, _ := lsp.SpecFor("C")
	if c.Folders || !slices.Contains(c.Cmd, "--background-index=false") || strings.Contains(strings.Join(c.Cmd, " "), "query-driver") ||
		!slices.Equal(c.EditCommands, []string{"clangd.applyTweak"}) || c.Install != "xcode-select --install" {
		t.Errorf("clangd：%+v", c)
	}
	// rust-analyzer：不跑 build.rs / 过程宏 / 保存时的 check，cargo 不联网；只用 rust-analyzer 认的键（1.90.0 没有
	// cargo.metadataExtraArgs）；环境变量盖掉仓库 .cargo/config.toml 里的 rustc-wrapper 和 rustc
	r, _ := lsp.SpecFor("Rust")
	b, _ := json.Marshal(r.Settings)
	for _, want := range []string{`"buildScripts":{"enable":false}`, `"procMacro":{"enable":false}`, `"checkOnSave":false`, `"cachePriming":{"enable":false}`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("rust-analyzer 的设置里没有 %s：%s", want, b)
		}
	}
	if strings.Contains(string(b), "metadataExtraArgs") {
		t.Errorf("rust-analyzer 没有 cargo.metadataExtraArgs 这个键：%s", b)
	}
	for _, want := range []string{"CARGO_NET_OFFLINE=true", "RUSTUP_AUTO_INSTALL=0", "RUSTC_WRAPPER=", "RUSTC_WORKSPACE_WRAPPER=", "RUSTC=rustc"} {
		if !slices.Contains(r.Env, want) {
			t.Errorf("rust-analyzer 的环境里没有 %s：%q", want, r.Env)
		}
	}
	if !r.Folders || len(r.EditCommands) != 0 || r.Install != "rustup component add rust-analyzer" {
		t.Errorf("rust-analyzer：%+v", r)
	}
	// rust-analyzer 的环境真的盖掉登录环境里的 wrapper（空值也算设了）
	if env := lsp.MergeEnv([]string{"RUSTC_WRAPPER=sccache", "PATH=/bin"}, r.Env); !slices.Contains(env, "RUSTC_WRAPPER=") || slices.Contains(env, "RUSTC_WRAPPER=sccache") {
		t.Errorf("合并后的环境：%q", env)
	}
	// ty：不信任仓库、只给打开的文件报诊断；全局选项平铺在 initializationOptions 里，没有按节回的设置
	p, _ := lsp.SpecFor("Python")
	b, _ = json.Marshal(p.InitOptions)
	if string(b) != `{"diagnosticMode":"openFilesOnly","untrustedWorkspace":true}` || len(p.Settings) != 0 || !p.Folders ||
		!slices.Equal(p.Cmd, []string{"ty", "server"}) || len(p.EditCommands) != 0 || p.Install != "uv tool install ty@latest" {
		t.Errorf("ty：%+v %s", p, b)
	}
}

func TestCustomSpec(t *testing.T) {
	sp, err := lsp.CustomSpec(langserver.Custom{Name: "  zls ", Command: " zls   --enable-debug-log ", Exts: []string{".ZIG", " .zon", ".zig", ""}})
	if err != nil {
		t.Fatal(err)
	}
	if sp.Name != "zls" || !slices.Equal(sp.Cmd, []string{"zls", "--enable-debug-log"}) || !sp.Custom || sp.Folders ||
		sp.Env != nil || sp.InitOptions != nil || sp.Settings != nil || len(sp.EditCommands) != 0 || sp.Install != "" || len(sp.Langs) != 0 {
		t.Fatalf("%+v", sp)
	}
	if len(sp.LangIDs) != 2 || sp.LanguageID("a.zig") != "zig" || sp.LanguageID("B.ZON") != "zon" || sp.LanguageID("a.go") != "" {
		t.Fatalf("%v", sp.LangIDs)
	}
	sp, err = lsp.CustomSpec(langserver.Custom{Name: "lua", Command: "/opt/lua-ls/bin/lua-language-server", Exts: []string{".lua"}, LangID: "lua"})
	if err != nil || sp.LanguageID("x.lua") != "lua" || sp.Cmd[0] != "/opt/lua-ls/bin/lua-language-server" {
		t.Fatal(sp, err)
	}
	// 引号、$、~ 不经过 shell：原样切开
	sp, err = lsp.CustomSpec(langserver.Custom{Name: "q", Command: `ls "a b" $HOME`, Exts: []string{".q"}})
	if err != nil || !slices.Equal(sp.Cmd, []string{"ls", `"a`, `b"`, "$HOME"}) {
		t.Fatal(sp.Cmd, err)
	}

	ok := langserver.Custom{Name: "x", Command: "x-ls", Exts: []string{".x"}}
	with := func(f func(*langserver.Custom)) langserver.Custom {
		c := ok
		c.Exts = slices.Clone(ok.Exts)
		f(&c)
		return c
	}
	for _, tc := range []struct {
		c    langserver.Custom
		want error
	}{
		{with(func(c *langserver.Custom) { c.Name = " " }), langserver.ErrCustomName},
		{with(func(c *langserver.Custom) { c.Name = "GOPLS" }), langserver.ErrCustomNameBuiltin},
		{with(func(c *langserver.Custom) { c.Name = "clangd" }), langserver.ErrCustomNameBuiltin},
		{with(func(c *langserver.Custom) { c.Name = strings.Repeat("长", langserver.MaxCustomName+1) }), langserver.ErrCustomNameBad},
		{with(func(c *langserver.Custom) { c.Name = "a\tb" }), langserver.ErrCustomNameBad},
		{with(func(c *langserver.Custom) { c.Command = " \t" }), langserver.ErrCustomCommand},
		{with(func(c *langserver.Custom) { c.Command = "bin/x-ls --stdio" }), langserver.ErrCustomProgram},
		{with(func(c *langserver.Custom) { c.Command = "~/bin/x-ls" }), langserver.ErrCustomProgram},
		{with(func(c *langserver.Custom) { c.Exts = nil }), langserver.ErrCustomNoExt},
		{with(func(c *langserver.Custom) { c.Exts = []string{" ", ""} }), langserver.ErrCustomNoExt},
		{with(func(c *langserver.Custom) { c.Exts = []string{"zig"} }), langserver.ErrCustomExtDot},
		{with(func(c *langserver.Custom) { c.Exts = []string{".x", "a/.zig"} }), langserver.ErrCustomExtSep},
		{with(func(c *langserver.Custom) { c.Exts = []string{"./x"} }), langserver.ErrCustomExtSep},
		{with(func(c *langserver.Custom) { c.Exts = []string{`.a\b`} }), langserver.ErrCustomExtSep},
		{with(func(c *langserver.Custom) { c.Exts = []string{"." + strings.Repeat("a", langserver.MaxCustomExt)} }), langserver.ErrCustomExtLong},
		{with(func(c *langserver.Custom) { c.Exts = []string{"."} }), langserver.ErrCustomExtBad},
		{with(func(c *langserver.Custom) { c.Exts = []string{".d.ts"} }), langserver.ErrCustomExtBad},
		{with(func(c *langserver.Custom) { c.Exts = []string{".a b"} }), langserver.ErrCustomExtBad},
		{with(func(c *langserver.Custom) { c.Exts = make([]string, langserver.MaxCustomExts+1) }), langserver.ErrCustomTooManyExts},
		{with(func(c *langserver.Custom) { c.LangID = "objective c" }), langserver.ErrCustomLangID},
		{with(func(c *langserver.Custom) { c.LangID = "中文" }), langserver.ErrCustomLangID},
		{with(func(c *langserver.Custom) { c.LangID = strings.Repeat("a", langserver.MaxCustomLangID+1) }), langserver.ErrCustomLangID},
	} {
		err := langserver.Check(tc.c)
		var ce *langserver.CustomError
		if !errors.Is(err, tc.want) || !errors.As(err, &ce) {
			t.Errorf("%+v：%v，要 %v", tc.c, err, tc.want)
		}
		if _, err2 := lsp.CustomSpec(tc.c); err2 == nil || err2.Error() != err.Error() {
			t.Errorf("CustomSpec 和 ValidateCustom 不一致：%v / %v", err2, err)
		}
	}
	if err := langserver.Check(with(func(c *langserver.Custom) { c.LangID = "objective-c++_1.0" })); err != nil {
		t.Error(err)
	}
	if err := langserver.Check(with(func(c *langserver.Custom) { c.Exts = []string{"a/.zig"} })); !strings.Contains(err.Error(), `"a/.zig"`) {
		t.Errorf("错误里没有出问题的值：%v", err)
	}

	// CustomSpecs：按名字排序，重名（不分大小写）的后一个报错
	specs, errs := lsp.CustomSpecs([]langserver.Custom{
		{Name: "zeta", Command: "z", Exts: []string{".z"}},
		{Name: "", Command: "bad"},
		{Name: "Alpha", Command: "a", Exts: []string{".a"}},
		{Name: "alpha", Command: "a2", Exts: []string{".a2"}},
	})
	if len(specs) != 2 || specs[0].Name != "Alpha" || specs[1].Name != "zeta" || len(errs) != 4 ||
		errs[0] != nil || !errors.Is(errs[1], langserver.ErrCustomName) || errs[2] != nil || !errors.Is(errs[3], langserver.ErrCustomNameDup) {
		t.Fatalf("%+v %v", specs, errs)
	}
}

func TestResolve(t *testing.T) {
	builtins := lsp.Specs()
	mk := func(name string, exts ...string) lsp.Spec {
		sp, err := lsp.CustomSpec(langserver.Custom{Name: name, Command: name, Exts: exts})
		if err != nil {
			t.Fatal(err)
		}
		return sp
	}
	// 自定义的压过内置的；几个自定义的都管时名字小的优先（和给的顺序无关）
	set := append(slices.Clone(builtins), mk("zz-go", ".go"), mk("aa-go", ".go", ".zig"), mk("zig", ".zig"))
	for path, want := range map[string]string{"a.go": "aa-go", "a.zig": "aa-go", "a.ts": langserver.TSServer, "a.c": langserver.Clangd, "a.txt": ""} {
		if sp, ok := lsp.Resolve(set, path); sp.Name != want || ok != (want != "") {
			t.Errorf("%s 归 %q，要 %q", path, sp.Name, want)
		}
	}
	// 内置的按给的顺序
	if sp, _ := lsp.Resolve(builtins[1:], "a.go"); sp.Name != "" {
		t.Errorf("没有 gopls 时 .go 归 %q", sp.Name)
	}
	if _, ok := lsp.Resolve(nil, "a.go"); ok {
		t.Error("空集合")
	}
}

// customFake 是给假服务器用的自定义服务器：命令 name，管 .go（假服务器认 "func <词>"、对 BAD 行报诊断）。
func customFake(t *testing.T, name string, args ...string) lsp.Spec {
	t.Helper()
	sp, err := lsp.CustomSpec(langserver.Custom{Name: name, Command: strings.Join(append([]string{name}, args...), " "), Exts: []string{".go"}, LangID: "fakego"})
	if err != nil {
		t.Fatal(err)
	}
	return sp
}

// TestCustomThreeRepos：自定义服务器每个根一个进程，各报各的诊断；SetSpecs 只停删掉、改掉的，别的进程接着跑。
func TestCustomThreeRepos(t *testing.T) {
	e := lsptest.NewSpawner(lsptest.Config{})
	base := lsp.Options{Spawner: e, Env: lsptest.Env(t, fakeName, "my-ls", "my-ls-2"), Debounce: -1,
		StopTimeout: 300 * time.Millisecond, InitTimeout: testutil.Budget(5 * time.Second)}
	m := lsp.NewManager(base)
	t.Cleanup(func() {
		m.StopAll(time.Second)
		waitFor(t, "假服务器都退出", 2*time.Second, func() bool { return len(e.Live()) == 0 })
	})
	var r rec
	m.Subscribe("w", r.sub())
	builtin := lsptest.Spec(fakeName, true)
	builtin.LangIDs = map[string]string{".gox": "go"} // 和自定义的不抢文件
	custom := customFake(t, "my-ls")
	m.SetSpecs([]lsp.Spec{builtin, custom})
	if got, ok := m.SpecForPath("/x/a.go"); !ok || got.Name != "my-ls" {
		t.Fatalf("SpecForPath：%+v", got)
	}
	if got, _ := m.SpecForPath("/x/a.gox"); got.Name != fakeName {
		t.Fatalf("SpecForPath(.gox)：%+v", got)
	}

	r1, r2, r3 := roots(t)
	b := m.Ensure("w", builtin, r1)
	b.Open(doc("w", "hb", filepath.Join(r1, "x.gox"), r1, 1, "package x\n"))
	var srvs []*lsp.Server
	for i, root := range []string{r1, r2, r3} {
		s := m.Ensure("w", custom, root)
		srvs = append(srvs, s)
		s.Open(doc("w", "h"+strconv.Itoa(i), filepath.Join(root, "a.go"), root, 1, "package a\nBAD "+strconv.Itoa(i)+"\n"))
	}
	if srvs[0] == srvs[1] || srvs[1] == srvs[2] {
		t.Fatal("自定义服务器该每个根一个")
	}
	waitFor(t, "四个进程都就绪", 5*time.Second, func() bool {
		return b.State() == lsp.Ready && srvs[0].State() == lsp.Ready && srvs[1].State() == lsp.Ready && srvs[2].State() == lsp.Ready
	})
	mine := e.Named("my-ls")
	if len(mine) != 3 || len(e.Named(fakeName)) != 1 {
		t.Fatalf("进程：自定义 %d 个、内置 %d 个", len(mine), len(e.Named(fakeName)))
	}
	// 就绪以后 didOpen 才发出去，假服务器收到要一会儿：等每个都收到了再看打开了什么
	waitFor(t, "三个自定义进程都收到 didOpen", 3*time.Second, func() bool {
		for _, f := range mine {
			if len(f.Open()) == 0 {
				return false
			}
		}
		return true
	})
	var gotRoots []string
	for _, f := range mine {
		gotRoots = append(gotRoots, f.Root())
		if f.Cmd.Dir != f.Root() || len(f.Folders()) != 1 || f.Folders()[0] != f.Root() {
			t.Errorf("进程的根 %q、目录 %q、folders %q", f.Root(), f.Cmd.Dir, f.Folders())
		}
		for _, u := range f.Open() {
			if id := f.LanguageID(u); id != "fakego" {
				t.Errorf("%s 的 languageId %q", u, id)
			}
		}
		if len(f.Open()) != 1 {
			t.Errorf("%s 打开了 %v", f.Root(), f.Open())
		}
	}
	slices.Sort(gotRoots)
	want := []string{r1, r2, r3}
	slices.Sort(want)
	if !slices.Equal(gotRoots, want) {
		t.Fatalf("根 %q", gotRoots)
	}
	// 各报各的诊断：来源是 my-ls，每个文件一条
	for _, root := range []string{r1, r2, r3} {
		uri := lsp.FileURI(filepath.Join(root, "a.go"))
		waitFor(t, "诊断", 3*time.Second, func() bool { d, ok := r.lastDiag(uri); return ok && len(d.Items) == 1 })
		if d, _ := r.lastDiag(uri); d.Server != "my-ls" {
			t.Errorf("%s 的诊断来自 %q", root, d.Server)
		}
	}
	bPid := b.Status().Pid
	pid1 := srvs[1].Status().Pid
	if st := m.Status(); len(st) != 4 {
		t.Fatalf("状态 %d 个", len(st))
	}

	// 改了自定义服务器的命令：三个旧进程停掉、诊断清掉，从状态里消失；内置的不动
	custom2 := customFake(t, "my-ls", "--v2")
	m.SetSpecs([]lsp.Spec{builtin, custom2})
	waitFor(t, "旧的自定义进程都退出", 3*time.Second, func() bool { return len(e.Named("my-ls")) == 0 })
	for _, s := range srvs {
		if s.State() != lsp.Stopped {
			t.Errorf("旧的 Server 状态 %v", s.State())
		}
	}
	for _, root := range []string{r1, r2, r3} {
		if d, _ := r.lastDiag(lsp.FileURI(filepath.Join(root, "a.go"))); len(d.Items) != 0 {
			t.Errorf("%s 的诊断没清掉", root)
		}
	}
	if st := m.Status(); len(st) != 1 || st[0].Name != fakeName || st[0].Pid != bPid || st[0].State != lsp.Ready {
		t.Fatalf("改了以后的状态 %+v", st)
	}
	// 还拿着旧 spec 的调用方：Ensure 给一个不启动的 Server，不起进程、不登记
	n := len(e.Servers())
	old := m.Ensure("w", custom, r2)
	old.Open(doc("w", "h9", filepath.Join(r2, "a.go"), r2, 2, "package a\n"))
	if old.State() != lsp.Stopped || len(e.Servers()) != n || len(m.Status()) != 1 || m.Server(custom, r2) != nil {
		t.Fatalf("旧 spec：状态 %v，起了 %d 个", old.State(), len(e.Servers())-n)
	}
	m.Restart("my-ls") // 去掉的 Server 不在表里，Restart 碰不到
	time.Sleep(20 * time.Millisecond)
	if old.State() != lsp.Stopped || len(e.Servers()) != n {
		t.Fatal("Restart 把去掉的 Server 又起起来了")
	}
	// 新命令照常按根起
	s2 := m.Ensure("w", custom2, r2)
	s2.Open(doc("w", "h1", filepath.Join(r2, "a.go"), r2, 2, "package a\nBAD\n"))
	waitFor(t, "新命令的进程就绪", 5*time.Second, func() bool { return s2.State() == lsp.Ready })
	if got := e.Named("my-ls"); len(got) != 1 || !slices.Equal(got[0].Cmd.Args, []string{"--v2"}) || got[0].Pid() == pid1 {
		t.Fatalf("新进程 %+v", got)
	}
	// 一样的集合再设一次：什么都不停
	m.SetSpecs([]lsp.Spec{lsptest.Spec(fakeName, true), customFake(t, "my-ls", "--v2")}) // 内置的 LangIDs 不一样了：它也算改了
	waitFor(t, "改了扩展名表的内置服务器停掉", 3*time.Second, func() bool { return len(e.Named(fakeName)) == 0 })
	if s2.State() != lsp.Ready || len(e.Named("my-ls")) != 1 {
		t.Fatalf("没改的自定义服务器被停了：%v", s2.State())
	}
	if specs := m.Specs(); len(specs) != 2 {
		t.Fatalf("Specs %d 个", len(specs))
	}
	// 去掉所有：都停
	m.SetSpecs(nil)
	waitFor(t, "都停了", 3*time.Second, func() bool { return len(e.Live()) == 0 })
	if len(m.Status()) != 0 || s2.State() != lsp.Stopped {
		t.Fatalf("%+v", m.Status())
	}
}

// TestCustomMissingAndEarlyExit：自定义服务器找不到是 Missing；一起来就退出是 Failed，错误里带 stderr 的第一行。
func TestCustomMissingAndEarlyExit(t *testing.T) {
	e := setup(t, lsptest.Config{})
	r1, _, _ := roots(t)
	miss := customFake(t, "not-installed-ls")
	s := e.m.Ensure("w", miss, r1)
	s.Open(doc("w", "h", filepath.Join(r1, "a.go"), r1, 1, "x"))
	waitFor(t, "Missing", 2*time.Second, func() bool { return s.State() == lsp.Missing })
	var me *lsp.MissingError
	if st := s.Status(); !errors.As(st.Err, &me) || me.Name != "not-installed-ls" {
		t.Fatalf("%+v", st)
	}

	e.sp.SetConfig(lsptest.Config{Mode: lsptest.EarlyExit, ExitLine: "\n  error: no such toolchain 'nightly'  \nsecond line"})
	c := e.m.Ensure("w", customFake(t, fakeName), r1)
	c.Open(doc("w", "h2", filepath.Join(r1, "b.go"), r1, 1, "x"))
	waitFor(t, "Failed", 2*time.Second, func() bool { return c.State() == lsp.Failed })
	st := c.Status()
	var ee *lsp.EarlyExitError
	if !errors.As(st.Err, &ee) || !errors.Is(st.Err, lsp.ErrCrashed) || ee.Line != "error: no such toolchain 'nightly'" ||
		!strings.Contains(st.Err.Error(), "exit status 1") || st.Crashes != 1 || !strings.Contains(st.Stderr, "second line") {
		t.Fatalf("%+v（%v）", st, st.Err)
	}
	// 第一行就是错误信息（UI 只显示第一行）
	if first, _, _ := strings.Cut(st.Err.Error(), "\n"); !strings.Contains(first, "no such toolchain") {
		t.Errorf("错误的第一行：%q", first)
	}
}

// TestEarlyExitRustupProxy：rust-analyzer 是 rustup 的代理、没装组件时，进程在 initialize 之前就退出；
// 状态是 Failed，错误里是代理那句话。用一个假的 rust-analyzer 脚本（往 stderr 写一行、退出码 1），真的起进程。
func TestEarlyExitRustupProxy(t *testing.T) {
	if testing.Short() {
		t.Skip("起真进程")
	}
	bin := t.TempDir()
	const msg = "error: Unknown binary 'rust-analyzer' in official toolchain 'stable-aarch64-apple-darwin'."
	script := "#!/bin/sh\necho \"" + msg + "\" >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "rust-analyzer"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + t.TempDir()}
	// 要看的是“进程一退就报”，不是“等 initialize 超时才报”：超时给得很长，报出来的时间只要明显短于它就行
	// （机器很忙时起一个 sh 也要几秒，按固定几秒卡会偶尔不过）。
	initTimeout := testutil.Budget(30 * time.Second)
	m := lsp.NewManager(lsp.Options{Spawner: lsp.ExecSpawner{}, Env: func(context.Context) ([]string, error) { return slices.Clone(env), nil },
		Debounce: -1, StopTimeout: 500 * time.Millisecond, InitTimeout: initTimeout})
	t.Cleanup(func() { m.StopAll(time.Second) })
	r1, _, _ := roots(t)
	spec, _ := lsp.SpecFor("Rust")
	s := m.Ensure("w", spec, r1)
	s.Open(doc("w", "h", filepath.Join(r1, "main.rs"), r1, 1, "fn main() {}\n"))
	start := time.Now()
	waitFor(t, "Failed", 15*time.Second, func() bool { return s.State() == lsp.Failed })
	st := s.Status()
	var ee *lsp.EarlyExitError
	if !errors.As(st.Err, &ee) || ee.Line != msg || !errors.Is(st.Err, lsp.ErrCrashed) || !strings.Contains(st.Err.Error(), "exit status 1") {
		t.Fatalf("%+v（%v）", st, st.Err)
	}
	t.Logf("%v 后：%v", time.Since(start).Round(time.Millisecond), st.Err)
	if el := time.Since(start); el > initTimeout/2 {
		t.Errorf("用了 %v 才报出来（initialize 超时是 %v）", el, initTimeout)
	}
}

// TestExecPidRecord：起来的服务器在 PidDir 里有记录（pid、可执行文件），停掉、崩掉之后删掉；没给 PidDir 时什么都不写。
func TestExecPidRecord(t *testing.T) {
	if testing.Short() {
		t.Skip("起真进程")
	}
	dir := filepath.Join(t.TempDir(), "lsp")
	m := lsp.NewManager(lsp.Options{Spawner: lsp.ExecSpawner{}, Env: lsptest.Env(t), Debounce: -1, PidDir: dir,
		StopTimeout: 500 * time.Millisecond, InitTimeout: testutil.Budget(10 * time.Second)})
	t.Cleanup(func() { m.StopAll(time.Second) })
	r1, r2, _ := roots(t)
	exe, _ := os.Executable()
	s := m.Ensure("w", lsptest.ExecSpec(fakeName, true, lsptest.OK, ""), r1)
	waitFor(t, "Ready", 10*time.Second, func() bool { return s.State() == lsp.Ready })
	pid := s.Status().Pid
	file := filepath.Join(dir, strconv.Itoa(pid)+".json")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Pid   int
		Start int64
		Exes  []string
		Owner int
		Name  string
	}
	if err := json.Unmarshal(b, &r); err != nil || r.Pid != pid || r.Owner != os.Getpid() || r.Name != fakeName || r.Start == 0 ||
		!slices.Contains(r.Exes, exe) || time.Since(time.Unix(r.Start, 0)) > time.Minute {
		t.Fatalf("记录 %s %v", b, err)
	}
	// 还活着、父进程是本进程：清理不碰它
	if killed, err := lsp.CleanOrphans(dir); len(killed) != 0 || err != nil {
		t.Fatalf("杀了活着的服务器：%v %v", killed, err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("活着的服务器的记录被删了")
	}
	m.Stop(fakeName)
	waitFor(t, "停掉后记录删掉", 3*time.Second, func() bool { _, err := os.Stat(file); return errors.Is(err, os.ErrNotExist) })

	// 崩掉的也删
	c := m.Ensure("w", lsptest.ExecSpec(fakeName+"-crash", true, lsptest.Crash, ""), r2)
	c.Open(doc("w", "h", filepath.Join(r2, "a.go"), r2, 1, "x"))
	waitFor(t, "崩溃", 10*time.Second, func() bool { return c.Status().Crashes >= 1 })
	waitFor(t, "崩掉后记录删掉", 3*time.Second, func() bool {
		ents, _ := os.ReadDir(dir)
		return len(ents) == 0
	})
	m.StopAll(time.Second)

	// 没给 PidDir：不写
	m2 := lsp.NewManager(lsp.Options{Spawner: lsp.ExecSpawner{}, Env: lsptest.Env(t), Debounce: -1,
		StopTimeout: 500 * time.Millisecond, InitTimeout: testutil.Budget(10 * time.Second)})
	t.Cleanup(func() { m2.StopAll(time.Second) })
	s2 := m2.Ensure("w", lsptest.ExecSpec(fakeName, true, lsptest.OK, ""), r1)
	waitFor(t, "Ready", 10*time.Second, func() bool { return s2.State() == lsp.Ready })
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Fatalf("没给 PidDir 也写了：%v", ents)
	}
}

// TestPidDirFake：进程内的假服务器（不是真的子进程）不记。
func TestPidDirFake(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "lsp")
	e := setup(t, lsptest.Config{}, func(o *lsp.Options) { o.PidDir = dir })
	r1, _, _ := roots(t)
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	waitFor(t, "Ready", 5*time.Second, func() bool { return s.State() == lsp.Ready })
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("假服务器也记了：%v", err)
	}
}
