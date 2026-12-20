//go:build unix

package lsp

import (
	"github.com/lemoeade/grove/internal/langserver"

	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestRealTy 是对着真的 ty（Astral 的 Python 语言服务器）的冒烟测试：WORKBENCH_LSP_REAL=1 才跑，PATH 上没有 ty 时跳过。
// 三个仓库都在 t.TempDir() 里，HOME、XDG_* 指到临时目录，VIRTUAL_ENV / CONDA_PREFIX 去掉；PATH 最前面是一个目录，
// 里面的 python、python3、uv 都是只记一笔的标记脚本。看：内置 Spec（initializationOptions 整个被 ty 认下）、
// 位置编码（行里有中文）、诊断、悬停、跨文件跳到定义、补全、签名帮助、文档 / 工作区符号、引用、改名（打开的和
// 没打开的文件）、快速修复、命令不发、没有格式化、一个进程管三个根、不往仓库里写东西、停得掉；
// 再加信任的实验（见 realTyTrust）。编辑只在内存里核对，从不写盘。
func TestRealTy(t *testing.T) {
	if os.Getenv("WORKBENCH_LSP_REAL") == "" {
		t.Skip("WORKBENCH_LSP_REAL=1 才对着真的 ty 跑")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	os.MkdirAll(home, 0o755)
	base := realDrop(os.Environ(), "VIRTUAL_ENV", "CONDA_PREFIX", "PYTHONHOME", "PYTHONPATH", "UV_PROJECT_ENVIRONMENT")
	env := MergeEnv(base, []string{"HOME=" + home, "XDG_CACHE_HOME=" + filepath.Join(home, "cache"),
		"XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_DATA_HOME=" + filepath.Join(home, "data")})
	tyPath, err := LookPath("ty", env)
	if err != nil {
		t.Skip("PATH 上没有 ty：", err)
	}
	markers := filepath.Join(tmp, "markers")
	bin := filepath.Join(tmp, "bin")
	for _, n := range []string{"python", "python3", "uv"} {
		realMarkerScript(t, filepath.Join(bin, n), markers, "path-"+n)
	}
	env = MergeEnv(env, []string{"PATH=" + bin + string(os.PathListSeparator) + realGetenv(env, "PATH")})
	if p, err := LookPath("ty", env); err != nil || p != tyPath {
		t.Fatalf("改了 PATH 后找到的 ty：%q %v", p, err)
	}

	spec, ok := SpecFor("Python")
	if !ok || spec.Name != langserver.TyServer || !spec.Folders || len(spec.Settings) != 0 || len(spec.EditCommands) != 0 {
		t.Fatalf("ty 的内置 Spec 不对：%+v", spec)
	}

	mainPy := "from util import helper\n\nnote = \"中文😀\"; n: int = \"字\"\nprint(helper(2), n, note)\n"
	utilPy := "def helper(x: int) -> int:\n    \"\"\"helper 返回两倍。\"\"\"\n    return x * 2\n\n\ndef unused() -> None:\n    helper(1)\n"
	otherPy := "def other_thing() -> int:\n    return 1\n"
	appPy := "import os\n\nprint(os.getcwd())\n"
	rootA, rootB, rootC := filepath.Join(tmp, "repoa"), filepath.Join(tmp, "repob"), filepath.Join(tmp, "repoc")
	realWrite(t, rootA, map[string]string{"main.py": mainPy, "util.py": utilPy, "pyproject.toml": "[project]\nname = \"repoa\"\nversion = \"0.1.0\"\n"})
	realWrite(t, rootB, map[string]string{"other.py": otherPy})
	// repoc：.venv 的 python / python3 是标记脚本，pyproject 还指名要它
	realWrite(t, rootC, map[string]string{"app.py": appPy,
		"pyproject.toml":                           "[project]\nname = \"repoc\"\nversion = \"0.1.0\"\n\n[tool.ty.environment]\npython = \".venv\"\n",
		".venv/pyvenv.cfg":                         "home = " + bin + "\nversion = 3.12.0\ninclude-system-site-packages = false\n",
		".venv/lib/python3.12/site-packages/.keep": ""})
	realMarkerScript(t, filepath.Join(rootC, ".venv", "bin", "python"), markers, "venv-python")
	realMarkerScript(t, filepath.Join(rootC, ".venv", "bin", "python3"), markers, "venv-python3")
	before := map[string]map[string]string{rootA: realSnap(t, rootA), rootB: realSnap(t, rootB), rootC: realSnap(t, rootC)}
	homeBefore := realTree(t, home)

	m := NewManager(Options{Env: func(context.Context) ([]string, error) { return env, nil }})
	defer m.StopAll(2 * time.Second)
	owner := new(int)
	var diags realDiags
	m.Subscribe(owner, Sub{Diagnostics: diags.put})

	s := m.Ensure(owner, spec, rootA)
	if sB, sC := m.Ensure(owner, spec, rootB), m.Ensure(owner, spec, rootC); sB != s || sC != s {
		t.Fatal("三个根该共用一个 ty")
	}
	pathM, pathU, pathO, pathApp := filepath.Join(rootA, "main.py"), filepath.Join(rootA, "util.py"), filepath.Join(rootB, "other.py"), filepath.Join(rootC, "app.py")
	docM := Doc{Owner: owner, Holder: new(int), Path: pathM, Root: rootA, Version: 1, Text: TextOf(mainPy)}
	docO := Doc{Owner: owner, Holder: new(int), Path: pathO, Root: rootB, Version: 1, Text: TextOf(otherPy)}
	docApp := Doc{Owner: owner, Holder: new(int), Path: pathApp, Root: rootC, Version: 1, Text: TextOf(appPy)}
	start := time.Now()
	s.Open(docM)
	s.Open(docO)
	s.Open(docApp)
	var st Status
	realWait(t, "ty 就绪", 60*time.Second, func() bool {
		st = s.Status()
		if st.State == Failed || st.State == Missing || st.State == Disabled {
			t.Fatalf("ty 没起来：%v %v\n%s", st.State, st.Err, st.Stderr)
		}
		return st.State == Ready
	})
	t.Logf("就绪用了 %v，进程 %d，folders %q", time.Since(start).Round(time.Millisecond), st.Pid, st.Folders)
	if len(m.Status()) != 1 || st.Root != "" || !slices.Equal(st.Folders, []string{rootA, rootB, rootC}) {
		t.Fatalf("状态不对：%+v（共 %d 个）", st, len(m.Status()))
	}
	caps, _ := s.Capabilities()
	f := s.Features()
	t.Logf("能力：编码 %s，同步 %d，folders %v / 改 folder %v，补全触发 %q，resolve %v，签名 %v（%q / %q），符号 %v / %v，引用 %v，"+
		"rename %v prepare %v，codeAction %v resolve %v，格式化 %v，命令 %q", f.Encoding, f.SyncKind, caps.Folders, caps.FolderChanges,
		f.CompletionTriggers, f.CompletionResolve, f.SignatureHelp, f.SignatureTriggers, f.SignatureRetriggers, f.DocumentSymbols,
		f.WorkspaceSymbols, f.References, f.Rename, f.PrepareRename, f.CodeActions, f.CodeActionResolve, f.Formatting, f.Commands)
	if f.Encoding != UTF8 {
		t.Errorf("ty 该协商成 utf-8，得到 %s", f.Encoding)
	}
	if !f.Definition || !f.Hover || !f.Completion || !f.SignatureHelp || !f.DocumentSymbols || !f.WorkspaceSymbols || !f.References ||
		!f.Rename || !f.PrepareRename || !f.CodeActions {
		t.Fatalf("能力不全：%+v", f)
	}
	if f.Formatting {
		t.Errorf("这个 ty 会格式化了：设置页和文档里“ty 不格式化”要改")
	}

	// 诊断：同一行前面有中文和 emoji；推的诊断（Grove 不声明拉取），来源 ty
	realWait(t, "main.py 的诊断", 30*time.Second, func() bool { d, _ := diags.get(pathM); return len(d) > 0 })
	ds, _ := diags.get(pathM)
	var bad *Diagnostic
	for i, d := range ds {
		t.Logf("诊断 %d:%d-%d:%d [%s %s] %s", d.Range.Start.Line, d.Range.Start.Character, d.Range.End.Line, d.Range.End.Character,
			d.Source, d.Code, d.Message)
		if d.Code == "invalid-assignment" {
			bad = &ds[i]
		}
	}
	if bad == nil || bad.Source != "ty" || diags.enc != UTF8 {
		t.Fatalf("没有 invalid-assignment 诊断（编码 %s）：%+v", diags.enc, ds)
	}
	got := mainPy[ToOff(docM.Text, bad.Range.Start, diags.enc):ToOff(docM.Text, bad.Range.End, diags.enc)]
	t.Logf("诊断的范围换算成字节后是 %q", got)
	if !strings.Contains(got, `"字"`) && !strings.HasPrefix(got, "int") && !strings.HasPrefix(got, "n") {
		t.Errorf("诊断的范围换算成字节后是 %q", got)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 跳到定义：helper 的调用 → util.py（没打开）
	off := strings.Index(mainPy, "helper(2)") + 2
	def, err := s.Definition(ctx, docM, off)
	if err != nil || len(def.Locations) == 0 {
		t.Fatalf("helper 的定义：%+v %v", def, err)
	}
	if p, _ := def.Locations[0].URI.Path(); p != pathU || def.Locations[0].Range.Start.Line != 0 {
		t.Errorf("helper 的定义在 %s:%d", p, def.Locations[0].Range.Start.Line)
	}
	h, err := s.Hover(ctx, docM, off)
	t.Logf("helper 的悬停（%s）：%q %v", h.Contents.Kind, h.Contents.Value, err)
	if err != nil || !strings.Contains(h.Contents.Value, "def helper(x: int) -> int") || !strings.Contains(h.Contents.Value, "返回两倍") {
		t.Errorf("helper 的悬停：%+v %v", h, err)
	}
	if h.Start >= 0 && mainPy[h.Start:h.End] != "helper" {
		t.Errorf("悬停的范围是 %q", mainPy[h.Start:h.End])
	}

	// 补全：在中文之后的同一行里打 "hel"
	withHel := strings.Replace(mainPy, "n: int = \"字\"", "n: int = \"字\"; hel", 1)
	docM.Version, docM.Text = 2, TextOf(withHel)
	s.Change(docM)
	co, err := s.Completion(ctx, docM, strings.Index(withHel, "; hel")+5, CompletionTrigger{})
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, it := range co.Items {
		labels = append(labels, it.Label)
	}
	t.Logf("补全 %d 项（不全 %v），前几项 %q", len(co.Items), co.Incomplete, labels[:min(5, len(labels))])
	if !slices.Contains(labels, "helper") {
		t.Errorf("补全里没有 helper")
	}
	// 签名帮助：helper( 之后
	withCall := strings.Replace(mainPy, "print(helper(2), n, note)", "print(helper(2), n, note)\nhelper(", 1)
	docM.Version, docM.Text = 3, TextOf(withCall)
	s.Change(docM)
	sh, err := s.SignatureHelp(ctx, docM, len(strings.TrimRight(withCall, "\n")), SignatureTrigger{Character: "("})
	t.Logf("签名帮助：%+v %v", sh.Signatures, err)
	if err != nil || len(sh.Signatures) == 0 || !strings.Contains(sh.Signatures[sh.Active].Label, "x: int") {
		t.Errorf("签名帮助：%+v %v", sh, err)
	}
	docM.Version, docM.Text = 4, TextOf(mainPy)
	s.Change(docM)

	// 文档符号、工作区符号（打开的和没打开的文件）
	sy, err := s.DocumentSymbols(ctx, docO)
	if err != nil || len(sy.Symbols) != 1 || sy.Symbols[0].Name != "other_thing" || otherPy[sy.Symbols[0].SelStart:sy.Symbols[0].SelEnd] != "other_thing" {
		t.Errorf("other.py 的符号：%+v %v", sy, err)
	}
	for _, q := range []string{"other_thing", "unused"} {
		ws, err := s.WorkspaceSymbols(ctx, q)
		var where []string
		for _, x := range ws.Symbols {
			where = append(where, x.Name+"@"+filepath.Base(x.Path))
		}
		t.Logf("工作区符号 %q：%q %v", q, where, err)
		if err != nil || len(where) == 0 {
			t.Errorf("工作区符号 %q 没找到", q)
		}
	}

	// 引用：含声明，util.py 没打开也算
	refs, err := s.References(ctx, docM, off, true)
	files := map[string]int{}
	for _, l := range refs.Locations {
		p, _ := l.URI.Path()
		files[filepath.Base(p)]++
	}
	t.Logf("helper 的引用：%v %v", files, err)
	if err != nil || files["main.py"] < 2 || files["util.py"] != 2 {
		t.Errorf("helper 的引用：%v %v", files, err)
	}

	// 改名：util.py 没打开时 → 打开后，两次都改到两个文件
	pr, err := s.PrepareRename(ctx, docM, off)
	t.Logf("prepareRename：%+v %v", pr, err)
	if err != nil || !pr.OK || mainPy[pr.Start:pr.End] != "helper" {
		t.Errorf("prepareRename：%+v %v", pr, err)
	}
	checkRename := func(what string, wantOpenU bool) {
		we, err := s.Rename(ctx, docM, off, "twice")
		if err != nil {
			t.Fatal(err)
		}
		realLogEdit(t, what, we)
		out := map[string]string{}
		for _, fe := range we.Files {
			out[filepath.Base(fe.Path)] = realApply(t, fe, we.Encoding)
			if fe.Path == pathU && fe.Open != wantOpenU {
				t.Errorf("%s：util.py 的 open=%v", what, fe.Open)
			}
		}
		if !strings.Contains(out["main.py"], "from util import twice") || !strings.Contains(out["main.py"], "print(twice(2)") ||
			!strings.Contains(out["util.py"], "def twice(x: int)") || !strings.Contains(out["util.py"], "    twice(1)") {
			t.Errorf("%s 的结果：%q", what, out)
		}
	}
	checkRename("util.py 没打开时改名", false)
	docU := Doc{Owner: owner, Holder: new(int), Path: pathU, Root: rootA, Version: 1, Text: TextOf(utilPy)}
	s.Open(docU)
	checkRename("util.py 打开后改名", true)

	// 代码操作：诊断那里的快速修复直接带 edit，没有命令
	from := strings.Index(mainPy, "n: int")
	as, err := s.CodeActions(ctx, docM, from, from+len(`n: int = "字"`), CodeActionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var fix *CodeAction
	for i, a := range as.Actions {
		t.Logf("代码操作 %q [%s] 编辑 %v 要 resolve %v 命令 %q（可执行 %v）禁用 %q", a.Title, a.Kind, a.HasEdit, a.NeedsResolve,
			a.Command, a.Allowed, a.Disabled)
		if a.Command != "" {
			t.Errorf("代码操作 %q 带了命令 %q", a.Title, a.Command)
		}
		if a.HasEdit && fix == nil {
			fix = &as.Actions[i]
		}
	}
	if fix == nil || fix.EditErr != nil || len(fix.Edit.Files) != 1 {
		t.Fatalf("没有带编辑的快速修复：%+v", as.Actions)
	}
	t.Logf("用上 %q 后：%q", fix.Title, realApply(t, fix.Edit.Files[0], fix.Edit.Encoding))
	for _, c := range append(slices.Clone(f.Commands), "ty.printDebugInformation") {
		if err := s.ExecuteCommand(ctx, CodeAction{Title: c, Command: c}); !errors.Is(err, ErrCommandNotAllowed) {
			t.Errorf("命令 %q：%v", c, err)
		}
	}

	// repoc 的 app.py 也有诊断（ty 处理了这个根），之后再等一会儿，看标记
	realWait(t, "app.py 的诊断", 30*time.Second, func() bool { _, n := diags.get(pathApp); return n > 0 })
	time.Sleep(2 * time.Second)
	if ms := realMarkers(t, markers); len(ms) != 0 {
		t.Errorf("不信任仓库时 ty 执行了：%q", ms)
	}
	st = s.Status()
	if strings.Contains(st.Stderr, "Failed to deserialize initialization options") || strings.Contains(st.Stderr, "unknown options during initialization") {
		t.Errorf("ty 没认下 initializationOptions：\n%s", st.Stderr)
	}

	// 停：进程在时限里退出
	pid := st.Pid
	m.StopAll(2 * time.Second)
	realWait(t, "ty 退出", 5*time.Second, func() bool { return syscall.Kill(pid, 0) != nil })

	realSame(t, before)
	if after := realTree(t, home); !maps.Equal(after, homeBefore) {
		t.Logf("ty 在 HOME 里写了：%q", slices.Sorted(maps.Keys(after)))
	}

	realTyTrust(t, env, spec, markers, rootC, pathApp, appPy)
}

// realTyTrust 是信任的实验：同一个 repoc（.venv 里的 python 是标记脚本，pyproject 指名用它；PATH 上的 python、
// python3、uv 也是标记脚本），换几种 initializationOptions 各起一次 ty，打开 app.py，等到诊断再等两秒，看哪个标记被
// 执行了。正对照（信任 + experimental.useUv="on" → 跑 PATH 上的 uv）证明这套办法看得出“执行了”。
func realTyTrust(t *testing.T, env []string, spec Spec, markers, rootC, pathApp, appPy string) {
	cases := []struct {
		name string
		init map[string]any
		want []string // 该被执行的标记
	}{
		{"内置（不信任）", nil, nil},
		{"信任", map[string]any{"untrustedWorkspace": false}, nil},
		{"不信任 + useUv=on", map[string]any{"untrustedWorkspace": true, "experimental": map[string]any{"useUv": "on"}}, nil},
		{"信任 + useUv=scripts", map[string]any{"untrustedWorkspace": false, "experimental": map[string]any{"useUv": "scripts"}}, nil},
		{"信任 + useUv=on（正对照）", map[string]any{"untrustedWorkspace": false, "experimental": map[string]any{"useUv": "on"}}, []string{"path-uv"}},
	}
	for _, c := range cases {
		os.RemoveAll(markers)
		sp := spec
		if c.init != nil {
			sp.InitOptions = c.init
		}
		m := NewManager(Options{Env: func(context.Context) ([]string, error) { return env, nil }})
		owner := new(int)
		var diags realDiags
		m.Subscribe(owner, Sub{Diagnostics: diags.put})
		s := m.Ensure(owner, sp, rootC)
		s.Open(Doc{Owner: owner, Holder: new(int), Path: pathApp, Root: rootC, Version: 1, Text: TextOf(appPy)})
		realWait(t, c.name+"：app.py 的诊断", 30*time.Second, func() bool {
			if st := s.Status(); st.State == Failed || st.State == Missing {
				t.Fatalf("%s：ty 没起来：%v\n%s", c.name, st.Err, st.Stderr)
			}
			_, n := diags.get(pathApp)
			return n > 0
		})
		var ms []string
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ms = realMarkers(t, markers); len(c.want) > 0 && len(ms) > 0 {
				break
			}
		}
		st := s.Status()
		pid := st.Pid
		m.StopAll(2 * time.Second)
		realWait(t, "ty 退出", 5*time.Second, func() bool { return syscall.Kill(pid, 0) != nil })
		t.Logf("信任实验 %s：执行了 %q", c.name, ms)
		if !slices.Equal(ms, c.want) {
			t.Errorf("信任实验 %s：执行了 %q，要 %q\n%s", c.name, ms, c.want, st.Stderr)
		}
		if strings.Contains(st.Stderr, "Failed to deserialize initialization options") {
			t.Errorf("信任实验 %s：ty 没认下 initializationOptions", c.name)
		}
	}
}
