//go:build unix

package lsp

import (
	"github.com/lemoeade/grove/internal/langserver"

	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestRealClangd 是对着真的 clangd 的冒烟测试：WORKBENCH_LSP_REAL=1 才跑，PATH 上没有 clangd 时跳过。
// 仓库是 t.TempDir() 里现写的两个 C 项目（一个有 compile_flags.txt，一个没有），HOME 指到临时目录。
// 看：内置 Spec 的设置、位置编码（行里有中文）、诊断、跳到定义、悬停、补全、文档符号、引用、改名、格式化、
// 修复和重构怎么到（修复带 edit；重构是 clangd.applyTweak 命令，走 workspace/applyEdit）、白名单之外的命令不发、
// 每个根一个进程、不往仓库里写东西（尤其没有 .cache）。编辑只在内存里核对，从不写盘。
func TestRealClangd(t *testing.T) {
	if os.Getenv("WORKBENCH_LSP_REAL") == "" {
		t.Skip("WORKBENCH_LSP_REAL=1 才对着真的 clangd 跑")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	os.MkdirAll(home, 0o755)
	env := MergeEnv(os.Environ(), []string{"HOME=" + home, "XDG_CACHE_HOME=" + filepath.Join(home, "cache"),
		"XDG_CONFIG_HOME=" + filepath.Join(home, "config")})
	if _, err := LookPath("clangd", env); err != nil {
		t.Skip("PATH 上没有 clangd：", err)
	}

	spec, ok := SpecFor("C")
	if !ok || spec.Name != langserver.Clangd || spec.Folders || !slices.Equal(spec.EditCommands, []string{"clangd.applyTweak"}) ||
		!slices.Contains(spec.Cmd, "--background-index=false") || slices.ContainsFunc(spec.Cmd, func(a string) bool { return strings.HasPrefix(a, "--query-driver") }) {
		t.Fatalf("clangd 的内置 Spec 不对：%+v", spec)
	}
	if sp, _ := SpecForPath("x.mm"); sp.Name != langserver.Clangd || sp.LanguageID("x.mm") != "objective-cpp" {
		t.Errorf(".mm 归 %q（%q）", sp.Name, sp.LanguageID("x.mm"))
	}

	mainC := "#include \"util.h\"\n\nint main(void) {\n\t/* 中文注释😀 */ int bad = undefined_thing;\n\tint n = helpr(2);\n\treturn n + helper(3) + bad;\n}\n"
	utilH := "#ifndef UTIL_H\n#define UTIL_H\n\n// helper 返回两倍。\nint helper(int x);\n\n#endif\n"
	utilC := "#include \"util.h\"\n\nint helper(int x) { return x * 2; }\n"
	otherC := "static int twice(int v) { return v + v; }\n\nint run(void) { return twice(1); }\n"
	rootA := filepath.Join(tmp, "repoa")
	rootB := filepath.Join(tmp, "repob")
	write := func(root string, files map[string]string) {
		os.MkdirAll(root, 0o755)
		for name, text := range files {
			if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(rootA, map[string]string{"main.c": mainC, "util.h": utilH, "util.c": utilC, "compile_flags.txt": "-std=c11\n-Wall\n"})
	write(rootB, map[string]string{"other.c": otherC})
	before := [2]map[string]string{realTree(t, rootA), realTree(t, rootB)}

	m := NewManager(Options{Env: func(context.Context) ([]string, error) { return env, nil }})
	defer m.StopAll(2 * time.Second)
	owner := new(int)
	var diags realDiags
	var applyMu sync.Mutex
	var applies []*ApplyEditRequest
	m.Subscribe(owner, Sub{Diagnostics: diags.put, ApplyEdit: func(req *ApplyEditRequest) {
		applyMu.Lock()
		applies = append(applies, req)
		applyMu.Unlock()
		req.Reply(false, "测试只看不改")
	}})

	// 每个根一个进程
	s := m.Ensure(owner, spec, rootA)
	sB := m.Ensure(owner, spec, rootB)
	if s == sB {
		t.Fatal("两个根共用了一个 clangd")
	}
	pathM, pathU, pathH, pathO := filepath.Join(rootA, "main.c"), filepath.Join(rootA, "util.c"), filepath.Join(rootA, "util.h"), filepath.Join(rootB, "other.c")
	docM := Doc{Owner: owner, Holder: new(int), Path: pathM, Root: rootA, Version: 1, Text: TextOf(mainC)}
	docU := Doc{Owner: owner, Holder: new(int), Path: pathU, Root: rootA, Version: 1, Text: TextOf(utilC)}
	docO := Doc{Owner: owner, Holder: new(int), Path: pathO, Root: rootB, Version: 1, Text: TextOf(otherC)}
	start := time.Now()
	s.Open(docM)
	s.Open(docU)
	sB.Open(docO)
	ready := func(srv *Server) Status {
		var st Status
		realWait(t, "clangd 就绪", 60*time.Second, func() bool {
			st = srv.Status()
			if st.State == Failed || st.State == Missing || st.State == Disabled {
				t.Fatalf("clangd 没起来：%v %v\n%s", st.State, st.Err, st.Stderr)
			}
			return st.State == Ready
		})
		return st
	}
	st, stB := ready(s), ready(sB)
	t.Logf("就绪用了 %v，进程 %d / %d，根 %q / %q", time.Since(start).Round(time.Millisecond), st.Pid, stB.Pid, st.Root, stB.Root)
	if st.Pid == stB.Pid || st.Root != rootA || stB.Root != rootB || len(m.Status()) != 2 {
		t.Fatalf("状态不对：%+v / %+v", st, stB)
	}
	caps, _ := s.Capabilities()
	f := s.Features()
	t.Logf("能力：编码 %s，同步 %d，folders %v / 改 folder %v，补全触发 %q，resolve %v，签名 %v，符号 %v / %v，引用 %v，"+
		"rename %v prepare %v，codeAction %v resolve %v，格式化 %v，命令 %q", f.Encoding, f.SyncKind, caps.Folders, caps.FolderChanges,
		f.CompletionTriggers, f.CompletionResolve, f.SignatureHelp, f.DocumentSymbols, f.WorkspaceSymbols, f.References, f.Rename,
		f.PrepareRename, f.CodeActions, f.CodeActionResolve, f.Formatting, f.Commands)
	if f.Encoding != UTF8 {
		t.Errorf("clangd 该协商成 utf-8，得到 %s", f.Encoding)
	}
	if !f.Definition || !f.Hover || !f.Completion || !f.DocumentSymbols || !f.References || !f.Rename || !f.CodeActions || !f.Formatting {
		t.Fatalf("能力不全：%+v", f)
	}
	if caps.FolderChanges {
		t.Logf("这个 clangd 接受 didChangeWorkspaceFolders（Folders=false 仍然是每个根一个进程）")
	}

	// 诊断：未声明的标识符，在一行中文和 emoji 之后；换算回字节落在那个名字上
	realWait(t, "main.c 的诊断", 60*time.Second, func() bool { d, _ := diags.get(pathM); return len(d) >= 2 })
	ds, _ := diags.get(pathM)
	var undecl, typo *Diagnostic
	for i, d := range ds {
		t.Logf("诊断 %d:%d-%d:%d [%s] %s", d.Range.Start.Line, d.Range.Start.Character, d.Range.End.Line, d.Range.End.Character, d.Source, d.Message)
		switch {
		case strings.Contains(d.Message, "undefined_thing"):
			undecl = &ds[i]
		case strings.Contains(d.Message, "helpr"):
			typo = &ds[i]
		}
	}
	if diags.enc != UTF8 {
		t.Errorf("诊断的编码是 %s", diags.enc)
	}
	if undecl == nil || typo == nil {
		t.Fatalf("少了诊断：%+v", ds)
	}
	if got := mainC[ToOff(docM.Text, undecl.Range.Start, diags.enc):ToOff(docM.Text, undecl.Range.End, diags.enc)]; got != "undefined_thing" {
		t.Errorf("诊断的范围换算成字节后是 %q", got)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 跳到定义：helper 的调用（光标在中文之后的行里不要紧，这行没有中文）→ util.c 或 util.h
	off := strings.Index(mainC, "helper(3)") + 2
	def, err := s.Definition(ctx, docM, off)
	if err != nil || len(def.Locations) == 0 {
		t.Fatalf("helper 的定义：%+v %v", def, err)
	}
	for _, l := range def.Locations {
		p, _ := l.URI.Path()
		t.Logf("helper 的定义：%s:%d", p, l.Range.Start.Line+1)
		if p != pathU && p != pathH {
			t.Errorf("helper 的定义在 %s", p)
		}
	}
	// 悬停：带注释
	h, err := s.Hover(ctx, docM, off)
	t.Logf("helper 的悬停（%s）：%q %v", h.Contents.Kind, h.Contents.Value, err)
	if err != nil || !strings.Contains(h.Contents.Value, "helper") || !strings.Contains(h.Contents.Value, "返回两倍") {
		t.Errorf("helper 的悬停：%+v %v", h, err)
	}
	if h.Start >= 0 && mainC[h.Start:h.End] != "helper" {
		t.Errorf("悬停的范围是 %q", mainC[h.Start:h.End])
	}

	// 补全：在中文之后的同一行里打 "hel"
	withHel := strings.Replace(mainC, "int bad = undefined_thing;", "int bad = undefined_thing; hel", 1)
	docM.Version, docM.Text = 2, TextOf(withHel)
	s.Change(docM)
	co, err := s.Completion(ctx, docM, strings.Index(withHel, " hel")+4, CompletionTrigger{})
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, it := range co.Items {
		labels = append(labels, strings.TrimSpace(it.Label))
	}
	t.Logf("补全 %d 项（不全 %v），前几项 %q", len(co.Items), co.Incomplete, labels[:min(5, len(labels))])
	if !slices.ContainsFunc(labels, func(l string) bool { return strings.HasPrefix(l, "helper") }) {
		t.Errorf("补全里没有 helper：%q", labels)
	}
	docM.Version, docM.Text = 3, TextOf(mainC)
	s.Change(docM)

	// 文档符号
	sy, err := s.DocumentSymbols(ctx, docU)
	if err != nil || len(sy.Symbols) != 1 || sy.Symbols[0].Name != "helper" || utilC[sy.Symbols[0].SelStart:sy.Symbols[0].SelEnd] != "helper" {
		t.Errorf("util.c 的符号：%+v %v", sy, err)
	}

	// 引用：没有后台索引时只看打开的文件和它们 include 的头文件
	refs, err := s.References(ctx, docM, off, true)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]int{}
	for _, l := range refs.Locations {
		p, _ := l.URI.Path()
		files[filepath.Base(p)]++
	}
	t.Logf("helper 的引用：%v", files)
	if files["main.c"] != 1 || files["util.c"] != 1 {
		t.Errorf("helper 的引用：%v", files)
	}

	// 改名：跨打开的文件和头文件
	if f.PrepareRename {
		pr, err := s.PrepareRename(ctx, docM, off)
		t.Logf("prepareRename：%+v %v", pr, err)
		if err != nil || !pr.OK || mainC[pr.Start:pr.End] != "helper" {
			t.Errorf("prepareRename：%+v %v", pr, err)
		}
	}
	we, err := s.Rename(ctx, docM, off, "helper2")
	if err != nil {
		t.Fatal(err)
	}
	realLogEdit(t, "rename helper", we)
	renamed := map[string]string{}
	for _, fe := range we.Files {
		renamed[filepath.Base(fe.Path)] = realApply(t, fe, we.Encoding)
	}
	if !strings.Contains(renamed["main.c"], "helper2(3)") || !strings.Contains(renamed["util.c"], "int helper2(int x)") {
		t.Errorf("改名的结果：%q", renamed)
	}
	// 没有后台索引时，没打开的头文件里的声明不在改名的编辑里（clangd 的动态索引只记打开的文件里的引用）；
	// 把 util.h 也打开后再改一次，三个文件都在
	t.Logf("util.h 没打开时改名改到头文件：%v", renamed["util.h"] != "")
	docH := Doc{Owner: owner, Holder: new(int), Path: pathH, Root: rootA, Version: 1, Text: TextOf(utilH)}
	s.Open(docH)
	realWait(t, "util.h 打开后改名改到头文件", 30*time.Second, func() bool {
		we, err := s.Rename(ctx, docM, off, "helper2")
		if err != nil {
			t.Fatal(err)
		}
		for _, fe := range we.Files {
			if fe.Path == pathH {
				return strings.Contains(realApply(t, fe, we.Encoding), "int helper2(int x);")
			}
		}
		return false
	})
	s.Close(docH.Holder, pathH)

	// 修复：拼错的 helpr 有 "did you mean" 的修复，代码操作里直接带 edit
	from := strings.Index(mainC, "helpr")
	as, err := s.CodeActions(ctx, docM, from, from+len("helpr"), CodeActionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var fix *CodeAction
	for i, a := range as.Actions {
		t.Logf("代码操作 %q [%s] 编辑 %v 要 resolve %v 命令 %q（可执行 %v）禁用 %q", a.Title, a.Kind, a.HasEdit, a.NeedsResolve,
			a.Command, a.Allowed, a.Disabled)
		if a.Kind == "quickfix" && a.HasEdit {
			fix = &as.Actions[i]
		}
	}
	if fix == nil || fix.EditErr != nil || len(fix.Edit.Files) != 1 {
		t.Fatalf("没有带编辑的修复：%+v", as.Actions)
	}
	if out := realApply(t, fix.Edit.Files[0], fix.Edit.Encoding); !strings.Contains(out, "int n = helper(2);") {
		t.Errorf("修复后：%q", out)
	}

	// 重构：选中 helper(3) 这个表达式，clangd 给 tweak（只带 clangd.applyTweak 命令，在白名单里）；执行后它用
	// workspace/applyEdit 把编辑发回来（这里一律回 applied=false，什么都不写）。白名单之外的命令一个都不发
	from = strings.Index(mainC, "helper(3)")
	as, err = s.CodeActions(ctx, docM, from, from+len("helper(3)"), CodeActionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var extract *CodeAction
	for i, a := range as.Actions {
		t.Logf("重构 %q [%s] 编辑 %v 命令 %q（可执行 %v）", a.Title, a.Kind, a.HasEdit, a.Command, a.Allowed)
		if a.Command == "" || a.HasEdit {
			continue
		}
		if a.Command != "clangd.applyTweak" || !a.Allowed {
			t.Errorf("%q 的命令 %q（可执行 %v）", a.Title, a.Command, a.Allowed)
			continue
		}
		if strings.HasPrefix(a.Title, "Extract subexpression") {
			extract = &as.Actions[i]
		}
		applyMu.Lock()
		n := len(applies)
		applyMu.Unlock()
		if err := s.ExecuteCommand(ctx, a); err != nil {
			t.Logf("tweak %q 执行：%v", a.Title, err)
		}
		var got []*ApplyEditRequest
		realWait(t, "tweak 的 workspace/applyEdit", 5*time.Second, func() bool {
			applyMu.Lock()
			defer applyMu.Unlock()
			got = slices.Clone(applies[n:])
			return len(got) > 0
		})
		for _, req := range got {
			t.Logf("  → workspace/applyEdit %q（命令 %s）：%d 个文件", req.Label, req.Command, len(req.Edit.Files))
			if req.Command != "clangd.applyTweak" || req.Title != a.Title || len(req.Edit.Files) != 1 || req.Edit.Files[0].Path != pathM {
				t.Errorf("tweak %q 的编辑：%+v", a.Title, req)
			}
			if strings.HasPrefix(req.Title, "Extract subexpression") {
				t.Logf("  用上后：%q", realApply(t, req.Edit.Files[0], req.Edit.Encoding))
			}
		}
	}
	if extract == nil {
		t.Errorf("选中表达式没有“提取成变量”的 tweak")
	}
	for _, c := range []string{"clangd.applyFix", "clangd.applyRename"} {
		if err := s.ExecuteCommand(ctx, CodeAction{Title: c, Command: c}); !errors.Is(err, ErrCommandNotAllowed) {
			t.Errorf("命令 %q：%v", c, err)
		}
	}

	// 格式化：clang-format 的默认风格（LLVM）把挤在一起的代码排开
	messy := "int  helper( int x ){return x*2;}\n"
	docU.Version, docU.Text = 2, TextOf(messy)
	s.Change(docU)
	fm, err := s.Formatting(ctx, docU, FormatOptions{TabSize: 4, InsertSpaces: true})
	if err != nil {
		t.Fatal(err)
	}
	formatted := messy
	for i := len(fm.Edits) - 1; i >= 0; i-- {
		e := fm.Edits[i]
		formatted = formatted[:e.Start] + e.NewText + formatted[e.End:]
	}
	t.Logf("格式化：%d 处改动 → %q", len(fm.Edits), formatted)
	if fm.Version != docU.Version || !strings.Contains(formatted, "int helper(int x) { return x * 2; }") {
		t.Errorf("格式化的结果：%q", formatted)
	}
	docU.Version, docU.Text = 3, TextOf(utilC)
	s.Change(docU)

	// 第二个根（没有 compile_flags.txt）照样能用
	def, err = sB.Definition(ctx, docO, strings.Index(otherC, "twice(1)")+1)
	if err != nil || len(def.Locations) != 1 || def.Locations[0].Range.Start.Line != 0 {
		t.Errorf("repob 里 twice 的定义：%+v %v", def, err)
	}

	// 停：进程在时限里退出
	pids := []int{st.Pid, stB.Pid}
	for _, x := range m.Status() {
		if x.Pid != 0 && !slices.Contains(pids, x.Pid) {
			pids = append(pids, x.Pid)
		}
	}
	m.StopAll(2 * time.Second)
	for _, pid := range pids {
		realWait(t, "clangd 退出", 5*time.Second, func() bool { return syscall.Kill(pid, 0) != nil })
	}

	// 没往仓库里写东西：文件一样，也没有 .cache 之类的目录
	for i, root := range []string{rootA, rootB} {
		after := realTree(t, root)
		if len(after) != len(before[i]) {
			t.Errorf("%s 里的文件变了：%v", root, after)
		}
		for p, text := range before[i] {
			if after[p] != text {
				t.Errorf("%s 被改了", p)
			}
		}
		ents, _ := os.ReadDir(root)
		for _, e := range ents {
			if e.IsDir() {
				t.Errorf("%s 里多了目录 %s", root, e.Name())
			}
		}
		if _, err := os.Stat(filepath.Join(root, ".cache")); err == nil {
			t.Errorf("%s 里有 .cache", root)
		}
	}
	if _, err := os.Stat(filepath.Join(tmp, ".cache")); err == nil {
		t.Errorf("%s 里有 .cache", tmp)
	}
}
