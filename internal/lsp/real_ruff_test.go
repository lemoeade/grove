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

// TestRealRuff 是对着真的 ruff server（Astral 的 Python 检查和格式化，Grove 里是跟着 ty 一起的附加服务器）的冒烟测试：
// WORKBENCH_LSP_REAL=1 才跑，PATH 上没有 ruff 时跳过。三个仓库都在 t.TempDir() 里，HOME、XDG_* 指到临时目录，
// VIRTUAL_ENV / CONDA_PREFIX / RUFF_CACHE_DIR 去掉；PATH 最前面是一个目录，里面的 python、python3、uv 都是只记一笔的
// 标记脚本。看：内置 Spec 经过 Manager、一个进程管三个根、位置编码（行里有中文和 emoji）、推的诊断、快速修复带编辑、
// 修复全部 / 整理导入要 resolve、没有命令、白名单外的命令不发、格式化（有语法错误时不改）、showSyntaxErrors 关掉、
// 改动后诊断跟着变、不往仓库和 HOME 里写东西（没有 .ruff_cache）、停得掉；再加信任的实验（realRuffTrust）和
// ty + ruff 一起开时语法错误报两遍（realRuffWithTy，PATH 上有 ty 才看）。编辑只在内存里核对，从不写盘。
func TestRealRuff(t *testing.T) {
	if os.Getenv("WORKBENCH_LSP_REAL") == "" {
		t.Skip("WORKBENCH_LSP_REAL=1 才对着真的 ruff 跑")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	os.MkdirAll(home, 0o755)
	base := realDrop(os.Environ(), "VIRTUAL_ENV", "CONDA_PREFIX", "PYTHONHOME", "PYTHONPATH", "UV_PROJECT_ENVIRONMENT", "RUFF_CACHE_DIR")
	env := MergeEnv(base, []string{"HOME=" + home, "XDG_CACHE_HOME=" + filepath.Join(home, "cache"),
		"XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_DATA_HOME=" + filepath.Join(home, "data")})
	ruffPath, err := LookPath("ruff", env)
	if err != nil {
		t.Skip("PATH 上没有 ruff：", err)
	}
	markers := filepath.Join(tmp, "markers")
	bin := filepath.Join(tmp, "bin")
	for _, n := range []string{"python", "python3", "uv"} {
		realMarkerScript(t, filepath.Join(bin, n), markers, "path-"+n)
	}
	env = MergeEnv(env, []string{"PATH=" + bin + string(os.PathListSeparator) + realGetenv(env, "PATH")})
	if p, err := LookPath("ruff", env); err != nil || p != ruffPath {
		t.Fatalf("改了 PATH 后找到的 ruff：%q %v", p, err)
	}

	spec := realRuffSpec(t)
	if !spec.Extra || !spec.Folders || spec.InitOptions != nil || len(spec.Settings) != 0 || len(spec.EditCommands) != 0 ||
		!slices.Equal(spec.Cmd, []string{"ruff", "server", "--untrusted-workspace"}) {
		t.Fatalf("ruff 的内置 Spec 不对：%+v", spec)
	}
	if sp, ok := SpecForPath("x.py"); ok && sp.Name == langserver.Ruff {
		t.Fatal("ruff 是附加的服务器，不该当 .py 的主服务器")
	}

	mainPy := "import sys\nimport os\n\nnote = \"中文😀\"; x = 1 ;  y=2 # noqa: E701\nl = 1\nif x == None:\n    pass\nprint(note)\n"
	badPy := "def f(:\n    return 1\n"
	appPy := "import os\n"
	rootA, rootB, rootC := filepath.Join(tmp, "repoa"), filepath.Join(tmp, "repob"), filepath.Join(tmp, "repoc")
	realWrite(t, rootA, map[string]string{"main.py": mainPy,
		"pyproject.toml": "[project]\nname = \"repoa\"\nversion = \"0.1.0\"\n\n[tool.ruff.lint]\nselect = [\"E\", \"F\", \"I\"]\n"})
	realWrite(t, rootB, map[string]string{"bad.py": badPy})
	realWrite(t, rootC, map[string]string{"app.py": appPy, "ruff.toml": "line-length = 40\n"})
	before := map[string]map[string]string{rootA: realSnap(t, rootA), rootB: realSnap(t, rootB), rootC: realSnap(t, rootC)}
	homeBefore := realTree(t, home)

	m := NewManager(Options{Env: func(context.Context) ([]string, error) { return env, nil }})
	defer m.StopAll(2 * time.Second)
	owner := new(int)
	var diags realDiags
	m.Subscribe(owner, Sub{Diagnostics: diags.put})
	m.SetSpecs([]Spec{spec})
	s := m.Ensure(owner, spec, rootA)
	if sB, sC := m.Ensure(owner, spec, rootB), m.Ensure(owner, spec, rootC); sB != s || sC != s {
		t.Fatal("三个根该共用一个 ruff")
	}
	pathM, pathB, pathC := filepath.Join(rootA, "main.py"), filepath.Join(rootB, "bad.py"), filepath.Join(rootC, "app.py")
	docM := Doc{Owner: owner, Holder: new(int), Path: pathM, Root: rootA, Version: 1, Text: TextOf(mainPy)}
	docB := Doc{Owner: owner, Holder: new(int), Path: pathB, Root: rootB, Version: 1, Text: TextOf(badPy)}
	docC := Doc{Owner: owner, Holder: new(int), Path: pathC, Root: rootC, Version: 1, Text: TextOf(appPy)}
	start := time.Now()
	s.Open(docM)
	s.Open(docB)
	s.Open(docC)
	var st Status
	realWait(t, "ruff 就绪", 30*time.Second, func() bool {
		st = s.Status()
		if st.State == Failed || st.State == Missing || st.State == Disabled {
			t.Fatalf("ruff 没起来：%v %v\n%s", st.State, st.Err, st.Stderr)
		}
		return st.State == Ready
	})
	t.Logf("就绪用了 %v，进程 %d，folders %q", time.Since(start).Round(time.Millisecond), st.Pid, st.Folders)
	if len(m.Status()) != 1 || st.Root != "" || !slices.Equal(st.Folders, []string{rootA, rootB, rootC}) {
		t.Fatalf("状态不对：%+v（共 %d 个）", st, len(m.Status()))
	}
	caps, _ := s.Capabilities()
	f := s.Features()
	t.Logf("能力：编码 %s，同步 %d（保存 %v），folders %v / 改 folder %v，悬停 %v，codeAction %v resolve %v，格式化 %v，命令 %q，"+
		"定义 %v 补全 %v 符号 %v 引用 %v 改名 %v", f.Encoding, f.SyncKind, caps.Sync.Save, caps.Folders, caps.FolderChanges, f.Hover,
		f.CodeActions, f.CodeActionResolve, f.Formatting, f.Commands, f.Definition, f.Completion, f.DocumentSymbols, f.References, f.Rename)
	if f.Encoding != UTF8 || f.SyncKind != 2 || !caps.Folders {
		t.Errorf("编码 / 同步 / folders：%s %d %v", f.Encoding, f.SyncKind, caps.Folders)
	}
	if !f.CodeActions || !f.CodeActionResolve || !f.Formatting {
		t.Fatalf("能力不全：%+v", f)
	}
	if f.Definition || f.Completion || f.DocumentSymbols || f.WorkspaceSymbols || f.References || f.Rename {
		t.Errorf("这个 ruff 多了导航类的能力（文档里“只管诊断、代码操作、格式化”要改）：%+v", f)
	}

	// 诊断：推过来的（Grove 不声明拉取），来源 Ruff；同一行前面有中文和 emoji，范围按 UTF-8 字节
	realWait(t, "诊断", 20*time.Second, func() bool {
		_, n := diags.get(pathM)
		_, n2 := diags.get(pathB)
		_, n3 := diags.get(pathC)
		return n > 0 && n2 > 0 && n3 > 0
	})
	ds, _ := diags.get(pathM)
	codes := map[string]string{}
	for _, d := range ds {
		txt := mainPy[ToOff(docM.Text, d.Range.Start, diags.enc):ToOff(docM.Text, d.Range.End, diags.enc)]
		t.Logf("main.py %d:%d-%d:%d [%s %s %d] %q：%s", d.Range.Start.Line, d.Range.Start.Character, d.Range.End.Line, d.Range.End.Character,
			d.Source, d.Code, d.Severity, txt, firstLineOf(d.Message))
		if d.Source != "Ruff" {
			t.Errorf("诊断的来源是 %q", d.Source)
		}
		if d.Code == "E702" && codes["E702"] == "" && (d.Range.Start.Line != 3 || d.Range.Start.Character != 19) {
			t.Errorf("第一个 E702 在中文和 emoji 之后，UTF-8 下该是 3:19：%+v", d.Range)
		}
		if _, ok := codes[string(d.Code)]; !ok {
			codes[string(d.Code)] = txt
		}
	}
	if diags.enc != UTF8 || codes["E702"] != ";" || codes["E711"] != "None" || codes["F401"] == "" || codes["I001"] == "" || codes["E741"] != "l" {
		t.Errorf("main.py 的诊断不对（编码 %s）：%q", diags.enc, codes)
	}
	if _, ok := codes["E701"]; ok {
		t.Error("noqa: E701 没起作用")
	}
	if dsC, _ := diags.get(pathC); len(dsC) != 1 || dsC[0].Code != "F401" {
		t.Errorf("repoc 的 app.py：%+v", dsC)
	}
	dsB, _ := diags.get(pathB)
	if len(dsB) == 0 || dsB[0].Code != "invalid-syntax" || dsB[0].Severity != 1 {
		t.Errorf("bad.py 该有语法错误（错误级别）：%+v", dsB)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 代码操作：import 那里有快速修复（直接带编辑）、修复全部和整理导入（要 resolve，resolve 后带编辑），都没有命令
	at := strings.Index(mainPy, "import sys")
	as, err := s.CodeActions(ctx, docM, at, at+3, CodeActionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, a := range as.Actions {
		out := ""
		if a.NeedsResolve {
			r, err := s.ResolveCodeAction(ctx, a)
			if err != nil || !r.HasEdit || r.EditErr != nil || r.Command != "" || len(r.Edit.Files) != 1 {
				t.Errorf("resolve %q：%+v %v", a.Title, r, err)
				continue
			}
			out = realApply(t, r.Edit.Files[0], r.Edit.Encoding)
		} else if a.HasEdit && a.EditErr == nil && len(a.Edit.Files) == 1 {
			out = realApply(t, a.Edit.Files[0], a.Edit.Encoding)
		}
		t.Logf("代码操作 %q [%s] 首选 %v 编辑 %v 要 resolve %v 命令 %q → %q", a.Title, a.Kind, a.Preferred, a.HasEdit, a.NeedsResolve, a.Command, out)
		if a.Command != "" {
			t.Errorf("代码操作 %q 带了命令 %q", a.Title, a.Command)
		}
		if _, ok := kinds[a.Kind]; !ok {
			kinds[a.Kind] = out
		}
	}
	sorted := "import os\nimport sys\n"
	if !strings.HasPrefix(kinds["quickfix"], sorted) || !strings.HasPrefix(kinds["source.organizeImports.ruff"], sorted) ||
		strings.Contains(kinds["source.fixAll.ruff"], "import") || !strings.Contains(kinds["source.fixAll.ruff"], "中文😀") {
		t.Errorf("代码操作的结果不对：%q", kinds)
	}
	// E711 在 "None" 上（"x == None" 的开头不在诊断范围里）
	at = strings.Index(mainPy, "None")
	as, err = s.CodeActions(ctx, docM, at, at+4, CodeActionOptions{})
	var titles []string
	for _, a := range as.Actions {
		titles = append(titles, a.Title+" ["+a.Kind+"]")
	}
	t.Logf("None 那里的代码操作：%q %v", titles, err)
	if err != nil || len(as.Actions) == 0 {
		t.Errorf("None 那里没有代码操作：%v", err)
	}
	for _, c := range append(slices.Clone(f.Commands), "ruff.applyAutofix") {
		if err := s.ExecuteCommand(ctx, CodeAction{Title: c, Command: c}); !errors.Is(err, ErrCommandNotAllowed) {
			t.Errorf("命令 %q：%v", c, err)
		}
	}

	// 格式化：main.py 改成一行一句；有语法错误的 bad.py 一个编辑也没有（不报错，stderr 里记一句）
	fm, err := s.Formatting(ctx, docM, FormatOptions{TabSize: 4, InsertSpaces: true})
	if err != nil {
		t.Fatal(err)
	}
	text := mainPy
	for i := len(fm.Edits) - 1; i >= 0; i-- {
		e := fm.Edits[i]
		text = text[:e.Start] + e.NewText + text[e.End:]
	}
	t.Logf("格式化 main.py：%d 个编辑 → %q", len(fm.Edits), text)
	if !strings.Contains(text, "note = \"中文😀\"\nx = 1\ny = 2  # noqa: E701\n") {
		t.Errorf("格式化的结果：%q", text)
	}
	fb, err := s.Formatting(ctx, docB, FormatOptions{TabSize: 4, InsertSpaces: true})
	t.Logf("格式化 bad.py：%d 个编辑 %v", len(fb.Edits), err)
	if err != nil || len(fb.Edits) != 0 {
		t.Errorf("有语法错误的文件：%+v %v", fb, err)
	}

	// 悬停：ruff 只在 noqa 的规则码上有（Grove 只问主服务器，不问它）
	h, err := s.Hover(ctx, docM, strings.Index(mainPy, "E701"))
	t.Logf("noqa 规则码上的悬停：%q %v", firstLineOf(h.Contents.Value), err)

	// 改动：诊断跟着变
	docM.Version, docM.Text = 2, TextOf("import sys\n")
	s.Change(docM)
	realWait(t, "改动后的诊断", 10*time.Second, func() bool { d, _ := diags.get(pathM); return len(d) == 1 && d[0].Code == "F401" })
	s.Save(docM)

	time.Sleep(time.Second)
	if ms := realMarkers(t, markers); len(ms) != 0 {
		t.Errorf("ruff 执行了：%q", ms)
	}
	st = s.Status()
	if !strings.Contains(st.Stderr, "Unable to format document") {
		t.Logf("stderr 里没有格式化失败的那句：\n%s", st.Stderr)
	}
	pid := st.Pid
	m.StopAll(2 * time.Second)
	realWait(t, "ruff 退出", 5*time.Second, func() bool { return syscall.Kill(pid, 0) != nil })
	realSame(t, before)
	if after := realTree(t, home); !maps.Equal(after, homeBefore) {
		t.Errorf("ruff 在 HOME 里写了：%q", slices.Sorted(maps.Keys(after)))
	}

	realRuffNoSyntax(t, env, spec, rootB, pathB, badPy)
	realRuffTrust(t, env, spec, markers, tmp)
	realRuffWithTy(t, env, tmp)
}

// realRuffSpec 是内置的 ruff Spec（Specs 里那个）。
func realRuffSpec(t *testing.T) Spec {
	for _, sp := range Specs() {
		if sp.Name == langserver.Ruff {
			return sp
		}
	}
	t.Fatal("Specs 里没有 ruff")
	return Spec{}
}

// firstLineOf 是 s 的第一行（ruff 的诊断信息后面跟着 "help: …"）。
func firstLineOf(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}

// realRuffNoSyntax 看 RuffNoSyntaxErrors（ty 开着时 Grove 给 ruff 的）真的让 ruff 不报语法错误。
func realRuffNoSyntax(t *testing.T, env []string, spec Spec, root, path, text string) {
	sp := RuffNoSyntaxErrors(spec)
	m := NewManager(Options{Env: func(context.Context) ([]string, error) { return env, nil }})
	defer m.StopAll(2 * time.Second)
	owner := new(int)
	var diags realDiags
	m.Subscribe(owner, Sub{Diagnostics: diags.put})
	s := m.Ensure(owner, sp, root)
	s.Open(Doc{Owner: owner, Holder: new(int), Path: path, Root: root, Version: 1, Text: TextOf(text)})
	realWait(t, "showSyntaxErrors=false：bad.py 的诊断", 20*time.Second, func() bool { _, n := diags.get(path); return n > 0 })
	time.Sleep(500 * time.Millisecond)
	ds, _ := diags.get(path)
	t.Logf("showSyntaxErrors=false：bad.py 有 %d 条诊断", len(ds))
	if len(ds) != 0 {
		t.Errorf("showSyntaxErrors=false 还报了：%+v", ds)
	}
	st := s.Status()
	if strings.Contains(st.Stderr, "unknown field") || strings.Contains(st.Stderr, "are invalid") {
		t.Errorf("ruff 没认下 initializationOptions：\n%s", st.Stderr)
	}
	pid := st.Pid
	m.StopAll(2 * time.Second)
	realWait(t, "ruff 退出", 5*time.Second, func() bool { return pid == 0 || syscall.Kill(pid, 0) != nil })
}

// realRuffTrust 是信任的实验：每种情况一个新仓库（仓库根下的 uv、.venv/bin/uv、.venv/bin/python 都是标记脚本；PATH 上的
// python、python3、uv 也是），各起一次 ruff，打开 app.py，等到诊断后格式化一次，看哪个标记被执行了。ruff 唯一会跑的
// 外部程序是 format.backend = "uv" 时的 uv（实验性的），只能从客户端设置里开，ruff.toml / pyproject 里写不了；
// --untrusted-workspace 时它不跑、用内置的格式化。正对照（信任 + backend=uv → 跑 PATH 上的 uv）证明这套办法看得出“执行了”。
func realRuffTrust(t *testing.T, env []string, spec Spec, markers, tmp string) {
	uv := map[string]any{"settings": map[string]any{"format": map[string]any{"backend": "uv"}}}
	trusted := []string{"ruff", "server"}
	cases := []struct {
		name  string
		cmd   []string
		init  any
		files map[string]string
		want  []string // 该被执行的标记
		edits bool     // 格式化成功、有编辑
	}{
		{"内置（不信任）", nil, nil, nil, nil, true},
		{"不信任 + backend=uv", nil, uv, nil, nil, true},
		{"信任 + pyproject 里写 backend", trusted, nil, map[string]string{"pyproject.toml": "[tool.ruff.format]\nbackend = \"uv\"\n"}, nil, true},
		{"信任 + ruff.toml 里写 backend", trusted, nil, map[string]string{"ruff.toml": "[format]\nbackend = \"uv\"\n"}, nil, true},
		{"信任 + backend=uv（正对照）", trusted, uv, nil, []string{"path-uv"}, false},
	}
	text := "x=1\n"
	for i, c := range cases {
		os.RemoveAll(markers)
		root := filepath.Join(tmp, "trust"+string(rune('a'+i)))
		files := map[string]string{"app.py": text}
		maps.Copy(files, c.files)
		realWrite(t, root, files)
		realMarkerScript(t, filepath.Join(root, "uv"), markers, "repo-uv")
		realMarkerScript(t, filepath.Join(root, ".venv", "bin", "uv"), markers, "venv-uv")
		realMarkerScript(t, filepath.Join(root, ".venv", "bin", "python"), markers, "venv-python")
		sp := spec
		if c.cmd != nil {
			sp.Cmd = c.cmd
		}
		sp.InitOptions = c.init
		m := NewManager(Options{Env: func(context.Context) ([]string, error) { return env, nil }})
		owner := new(int)
		var diags realDiags
		m.Subscribe(owner, Sub{Diagnostics: diags.put})
		s := m.Ensure(owner, sp, root)
		d := Doc{Owner: owner, Holder: new(int), Path: filepath.Join(root, "app.py"), Root: root, Version: 1, Text: TextOf(text)}
		s.Open(d)
		realWait(t, c.name+"：app.py 的诊断", 20*time.Second, func() bool {
			if st := s.Status(); st.State == Failed || st.State == Missing {
				t.Fatalf("%s：ruff 没起来：%v\n%s", c.name, st.Err, st.Stderr)
			}
			_, n := diags.get(d.Path)
			return n > 0
		})
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		fm, ferr := s.Formatting(ctx, d, FormatOptions{TabSize: 4, InsertSpaces: true})
		cancel()
		ms := realMarkers(t, markers)
		st := s.Status()
		pid := st.Pid
		m.StopAll(2 * time.Second)
		realWait(t, "ruff 退出", 5*time.Second, func() bool { return pid == 0 || syscall.Kill(pid, 0) != nil })
		t.Logf("信任实验 %s：格式化 %d 个编辑 %v，执行了 %q", c.name, len(fm.Edits), ferr, ms)
		if !slices.Equal(ms, c.want) {
			t.Errorf("信任实验 %s：执行了 %q，要 %q\n%s", c.name, ms, c.want, st.Stderr)
		}
		if c.edits && (ferr != nil || len(fm.Edits) == 0) {
			t.Errorf("信任实验 %s：格式化 %+v %v", c.name, fm, ferr)
		}
		if i == 1 && !strings.Contains(st.Stderr, "workspace is untrusted") {
			t.Errorf("不信任时 ruff 该说用了内置的格式化：\n%s", st.Stderr)
		}
	}
}

// realRuffWithTy 是 ty + ruff 一起开（都用内置 Spec，ruff 不关 showSyntaxErrors）：同一处语法错误两个都报——所以 ty
// 开着时 Grove 给 ruff 关掉 showSyntaxErrors。PATH 上没有 ty 时只记一笔。
func realRuffWithTy(t *testing.T, env []string, tmp string) {
	if _, err := LookPath("ty", env); err != nil {
		t.Log("PATH 上没有 ty，跳过 ty + ruff：", err)
		return
	}
	ty, _ := SpecFor("Python")
	rf := realRuffSpec(t)
	bad := "import os\ndef f(:\n    return 1\n"
	root := filepath.Join(tmp, "both")
	realWrite(t, root, map[string]string{"bad.py": bad})
	before := map[string]map[string]string{root: realSnap(t, root)}
	m := NewManager(Options{Env: func(context.Context) ([]string, error) { return env, nil }})
	defer m.StopAll(2 * time.Second)
	m.SetSpecs([]Spec{ty, rf})
	owner := new(int)
	byServer := map[string]*realDiags{langserver.TyServer: {}, langserver.Ruff: {}}
	m.Subscribe(owner, Sub{Diagnostics: func(d Diagnostics) {
		if r := byServer[d.Server]; r != nil {
			r.put(d)
		}
	}})
	path := filepath.Join(root, "bad.py")
	var srvs []*Server
	for _, sp := range []Spec{ty, rf} {
		s := m.Ensure(owner, sp, root)
		s.Open(Doc{Owner: owner, Holder: new(int), Path: path, Root: root, Version: 1, Text: TextOf(bad)})
		srvs = append(srvs, s)
	}
	syntax := func(name string) []string {
		ds, _ := byServer[name].get(path)
		var out []string
		for _, d := range ds {
			if d.Code == "invalid-syntax" {
				out = append(out, d.Message)
			}
		}
		return out
	}
	realWait(t, "ty 和 ruff 都报了语法错误", 30*time.Second, func() bool { return len(syntax(langserver.TyServer)) > 0 && len(syntax(langserver.Ruff)) > 0 })
	t.Logf("ty 的语法错误 %q；ruff 的 %q", syntax(langserver.TyServer), syntax(langserver.Ruff))
	if !slices.Equal(syntax(langserver.TyServer), syntax(langserver.Ruff)) {
		t.Log("两个报的语法错误不完全一样了（看看还要不要给 ruff 关 showSyntaxErrors）")
	}
	var pids []int
	for _, s := range srvs {
		pids = append(pids, s.Status().Pid)
	}
	m.StopAll(2 * time.Second)
	for _, pid := range pids {
		realWait(t, "退出", 5*time.Second, func() bool { return pid == 0 || syscall.Kill(pid, 0) != nil })
	}
	realSame(t, before)
}
