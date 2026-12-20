//go:build unix

package lsp

import (
	"github.com/lemoeade/grove/internal/langserver"

	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestRealTSServer 是对着真的 typescript-language-server 的冒烟测试：WORKBENCH_LSP_REAL=1 才跑，PATH 上没有
// typescript-language-server 或 node 时跳过。HOME、XDG_*、npm 缓存都指到临时目录。
//
// 先是信任实验（realTSWorkspaceTS）：仓库里假的 node_modules/typescript 会被 node 执行。
//
// 功能部分要一个带 lib/tsserver.js 的 typescript 包（TypeScript 7 是原生的，没有这个文件，
// typescript-language-server 6 用不了）：WORKBENCH_LSP_TYPESCRIPT=<typescript 包的目录>，测试把它链接成
// 第一个根的 node_modules/typescript（typescript-language-server 只看第一个根的）。没设时跳过功能部分。
// 看：内置 Spec、一个进程管三个根、位置编码（UTF-16）、诊断、悬停、跨文件跳到定义、补全、签名帮助、文档 / 工作区符号、
// 引用、改名（没打开的和打开的文件）、代码操作（重构只带 _typescript.applyRefactoring，执行后用
// workspace/applyEdit 把编辑发回来，测试回 applied=false）、格式化、别的命令不发、不往仓库和 HOME 里写日志、停得掉。
func TestRealTSServer(t *testing.T) {
	if os.Getenv("WORKBENCH_LSP_REAL") == "" {
		t.Skip("WORKBENCH_LSP_REAL=1 才对着真的 typescript-language-server 跑")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	os.MkdirAll(home, 0o755)
	env := MergeEnv(realDrop(os.Environ(), "TSS_LOG", "NODE_OPTIONS"), []string{"HOME=" + home, "XDG_CACHE_HOME=" + filepath.Join(home, "cache"),
		"XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_DATA_HOME=" + filepath.Join(home, "data"),
		"npm_config_cache=" + filepath.Join(home, "npm-cache")})
	tsls, err := LookPath("typescript-language-server", env)
	if err != nil {
		t.Skip("PATH 上没有 typescript-language-server：", err)
	}
	if _, err := LookPath("node", env); err != nil {
		t.Skip("PATH 上没有 node：", err)
	}
	spec, ok := SpecFor("TypeScript")
	if !ok || spec.Name != langserver.TSServer || !spec.Folders || !slices.Equal(spec.EditCommands, []string{"_typescript.applyRefactoring"}) {
		t.Fatalf("typescript-language-server 的内置 Spec 不对：%+v", spec)
	}
	t.Logf("typescript-language-server：%s", tsls)

	t.Run("仓库里的 typescript", func(t *testing.T) { realTSWorkspaceTS(t, env, spec, tmp) })

	tsPkg := os.Getenv("WORKBENCH_LSP_TYPESCRIPT")
	if tsPkg == "" {
		t.Skip("没设 WORKBENCH_LSP_TYPESCRIPT=<带 lib/tsserver.js 的 typescript 包目录>，跳过功能部分")
	}
	if _, err := os.Stat(filepath.Join(tsPkg, "lib", "tsserver.js")); err != nil {
		t.Fatalf("WORKBENCH_LSP_TYPESCRIPT 不是带 lib/tsserver.js 的 typescript 包：%v", err)
	}

	mainTs := "import { helper } from \"./util\";\n\nconst s = \"中文😀\"; const n: number = \"字\";\nconsole.log(s, helper(n), helper(2));\n"
	utilTs := "/** helper 返回两倍。 */\nexport function helper(x: number): number {\n  return x * 2;\n}\n\nexport function unusedFn(): number {\n  return helper(1);\n}\n"
	otherTs := "export function otherThing(): string {\n  return \"b\";\n}\n"
	appJs := "function fromC() {\n  return 1;\n}\nfromC();\n"
	tsconfig := "{\n  \"compilerOptions\": { \"strict\": true, \"target\": \"es2020\", \"module\": \"commonjs\" },\n  \"include\": [\"src\"]\n}\n"
	rootA, rootB, rootC := filepath.Join(tmp, "repoa"), filepath.Join(tmp, "repob"), filepath.Join(tmp, "repoc")
	realWrite(t, rootA, map[string]string{"tsconfig.json": tsconfig, "src/main.ts": mainTs, "src/util.ts": utilTs})
	if err := os.Symlink(tsPkg, filepath.Join(rootA, "node_modules", "typescript")); err != nil {
		if err := os.MkdirAll(filepath.Join(rootA, "node_modules"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(tsPkg, filepath.Join(rootA, "node_modules", "typescript")); err != nil {
			t.Fatal(err)
		}
	}
	realWrite(t, rootB, map[string]string{"tsconfig.json": tsconfig, "src/other.ts": otherTs})
	realWrite(t, rootC, map[string]string{"app.js": appJs})
	before := map[string]map[string]string{rootA: realSnap(t, rootA), rootB: realSnap(t, rootB), rootC: realSnap(t, rootC)}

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
	// 先只有第一个根：起来以后再加 repob、repoc。typescript-language-server 不声明支持 workspace folder，
	// 加根不该重启它（重启只会丢掉加载好的项目），新根下的文件照样归这个进程
	s := m.Ensure(owner, spec, rootA)
	pathM, pathU, pathB := filepath.Join(rootA, "src", "main.ts"), filepath.Join(rootA, "src", "util.ts"), filepath.Join(rootB, "src", "other.ts")
	docU := Doc{Owner: owner, Holder: new(int), Path: pathU, Root: rootA, Version: 1, Text: TextOf(utilTs)}
	docB := Doc{Owner: owner, Holder: new(int), Path: pathB, Root: rootB, Version: 1, Text: TextOf(otherTs)}
	docC := Doc{Owner: owner, Holder: new(int), Path: filepath.Join(rootC, "app.js"), Root: rootC, Version: 1, Text: TextOf(appJs)}
	start := time.Now()
	s.Open(docU)
	var st Status
	realWait(t, "typescript-language-server 就绪", 60*time.Second, func() bool {
		st = s.Status()
		if st.State == Failed || st.State == Missing || st.State == Disabled {
			t.Fatalf("typescript-language-server 没起来：%v %v\n%s", st.State, st.Err, st.Stderr)
		}
		return st.State == Ready
	})
	t.Logf("就绪 %v", time.Since(start).Round(time.Millisecond))
	pid := st.Pid
	if sB, sC := m.Ensure(owner, spec, rootB), m.Ensure(owner, spec, rootC); sB != s || sC != s {
		t.Fatal("三个根该共用一个 typescript-language-server")
	}
	s.Open(docB)
	s.Open(docC)
	realWait(t, "other.ts、app.js 的诊断", 30*time.Second, func() bool {
		_, nb := diags.get(pathB)
		_, nc := diags.get(docC.Path)
		return nb > 0 && nc > 0
	})
	st = s.Status()
	if len(m.Status()) != 1 || st.Root != "" || st.Pid != pid || st.State != Ready || !slices.Equal(st.Folders, []string{rootA, rootB, rootC}) {
		t.Fatalf("加根后状态不对（原来 pid %d）：%+v（共 %d 个）", pid, st, len(m.Status()))
	}
	caps, _ := s.Capabilities()
	f := s.Features()
	t.Logf("能力：编码 %s，同步 %d，folders %v / 改 folder %v，补全触发 %q，resolve %v，签名 %v，符号 %v / %v，引用 %v，"+
		"rename %v prepare %v，codeAction %v resolve %v，格式化 %v，命令 %q", f.Encoding, f.SyncKind, caps.Folders, caps.FolderChanges,
		f.CompletionTriggers, f.CompletionResolve, f.SignatureHelp, f.DocumentSymbols, f.WorkspaceSymbols, f.References, f.Rename,
		f.PrepareRename, f.CodeActions, f.CodeActionResolve, f.Formatting, f.Commands)
	if f.Encoding != UTF16 {
		t.Errorf("tsserver 只有 UTF-16，得到 %s", f.Encoding)
	}
	if !f.Definition || !f.Hover || !f.Completion || !f.SignatureHelp || !f.DocumentSymbols || !f.WorkspaceSymbols || !f.References ||
		!f.Rename || !f.PrepareRename || !f.CodeActions || !f.Formatting || !slices.Contains(f.Commands, "_typescript.applyRefactoring") {
		t.Fatalf("能力不全：%+v", f)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 改名（main.ts 没打开）：在 util.ts 的定义上改，main.ts 里的 import 和调用跟着改。要等项目加载完（util.ts
	// 有了诊断）：刚起来时 typescript-language-server 先用 partialSemantic 模式的 tsserver 回答，只认得打开的文件，
	// 这时改名只改 util.ts（见过一次）
	realWait(t, "util.ts 的诊断", 30*time.Second, func() bool { _, n := diags.get(pathU); return n > 0 })
	off := strings.Index(utilTs, "helper(x")
	pr, err := s.PrepareRename(ctx, docU, off+1)
	t.Logf("prepareRename：%+v %v", pr, err)
	if err != nil || !pr.OK || utilTs[pr.Start:pr.End] != "helper" {
		t.Errorf("prepareRename：%+v %v", pr, err)
	}
	checkRename := func(what string, wantOpenM bool) {
		we, err := s.Rename(ctx, docU, off+1, "twice")
		if err != nil {
			t.Fatal(err)
		}
		realLogEdit(t, what, we)
		out := map[string]string{}
		for _, fe := range we.Files {
			out[filepath.Base(fe.Path)] = realApply(t, fe, we.Encoding)
			if fe.Path == pathM && fe.Open != wantOpenM {
				t.Errorf("%s：main.ts 的 open=%v", what, fe.Open)
			}
		}
		if !strings.Contains(out["util.ts"], "export function twice(x: number)") || !strings.Contains(out["util.ts"], "return twice(1)") ||
			!strings.Contains(out["main.ts"], "import { twice } from") || strings.Count(out["main.ts"], "twice(") != 2 {
			t.Errorf("%s 的结果：%q", what, out)
		}
	}
	checkRename("main.ts 没打开时改名", false)

	docM := Doc{Owner: owner, Holder: new(int), Path: pathM, Root: rootA, Version: 1, Text: TextOf(mainTs)}
	s.Open(docM)
	checkRename("main.ts 打开后改名", true)

	// 诊断：2322（字符串给 number），同一行前面有中文和 emoji（UTF-16 里 emoji 占两个码元）
	realWait(t, "main.ts 的诊断", 60*time.Second, func() bool { d, _ := diags.get(pathM); return len(d) > 0 })
	ds, _ := diags.get(pathM)
	var e2322 *Diagnostic
	for i, d := range ds {
		t.Logf("诊断 %d:%d-%d:%d [%s %s] %s", d.Range.Start.Line, d.Range.Start.Character, d.Range.End.Line, d.Range.End.Character,
			d.Source, d.Code, d.Message)
		if d.Code == "2322" {
			e2322 = &ds[i]
		}
	}
	if e2322 == nil || diags.enc != UTF16 {
		t.Fatalf("没有 2322（编码 %s）：%+v", diags.enc, ds)
	}
	if got := mainTs[ToOff(docM.Text, e2322.Range.Start, diags.enc):ToOff(docM.Text, e2322.Range.End, diags.enc)]; got != "n" {
		t.Errorf("2322 的范围换算成字节后是 %q", got)
	}

	// 跳到定义（穿过 import 到 util.ts）、悬停
	offM := strings.Index(mainTs, "helper(n)") + 2
	def, err := s.Definition(ctx, docM, offM)
	if err != nil || len(def.Locations) == 0 {
		t.Fatalf("helper 的定义：%+v %v", def, err)
	}
	if p, _ := def.Locations[0].URI.Path(); p != pathU {
		t.Errorf("helper 的定义在 %s", p)
	}
	h, err := s.Hover(ctx, docM, offM)
	t.Logf("helper 的悬停（%s）：%q %v", h.Contents.Kind, h.Contents.Value, err)
	if err != nil || !strings.Contains(h.Contents.Value, "helper(x: number): number") || !strings.Contains(h.Contents.Value, "返回两倍") {
		t.Errorf("helper 的悬停：%+v %v", h, err)
	}
	if h.Start >= 0 && mainTs[h.Start:h.End] != "helper" {
		t.Errorf("悬停的范围是 %q", mainTs[h.Start:h.End])
	}

	// 补全、签名帮助
	withHel := mainTs + "hel"
	docM.Version, docM.Text = 2, TextOf(withHel)
	s.Change(docM)
	co, err := s.Completion(ctx, docM, len(withHel), CompletionTrigger{})
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, it := range co.Items {
		labels = append(labels, it.Label)
	}
	t.Logf("补全 %d 项（不全 %v）", len(co.Items), co.Incomplete)
	if !slices.Contains(labels, "helper") {
		t.Errorf("补全里没有 helper")
	}
	docM.Version, docM.Text = 3, TextOf(mainTs)
	s.Change(docM)
	sh, err := s.SignatureHelp(ctx, docM, strings.Index(mainTs, "helper(n)")+len("helper("), SignatureTrigger{Character: "("})
	t.Logf("签名帮助：%+v %v", sh.Signatures, err)
	if err != nil || len(sh.Signatures) == 0 || !strings.Contains(sh.Signatures[sh.Active].Label, "x: number") {
		t.Errorf("签名帮助：%+v %v", sh, err)
	}

	// 文档符号、工作区符号（只搜到了第一个根的项目：repob 的 other.ts、repoc 的 app.js 虽然打开着，也搜不到，只记下来）
	sy, err := s.DocumentSymbols(ctx, docU)
	var names []string
	for _, x := range sy.Symbols {
		names = append(names, x.Name)
	}
	if err != nil || !slices.Equal(names, []string{"helper", "unusedFn"}) {
		t.Errorf("util.ts 的符号：%q %v", names, err)
	}
	for _, q := range []string{"unusedFn", "otherThing", "fromC"} {
		ws, err := s.WorkspaceSymbols(ctx, q)
		var where []string
		for _, x := range ws.Symbols {
			where = append(where, x.Name+"@"+strings.TrimPrefix(x.Path, tmp))
		}
		t.Logf("工作区符号 %q：%q %v", q, where, err)
		if err != nil || (q == "unusedFn" && len(where) == 0) {
			t.Errorf("工作区符号 %q 没找到", q)
		}
	}
	// 重新打开 other.ts（成了最近打开的文件）再搜一遍：看搜的是不是“最近打开的文件所在的项目”
	s.Close(docB.Holder, docB.Path)
	docB.Version = 2
	s.Open(docB)
	for _, q := range []string{"otherThing", "unusedFn"} {
		ws, err := s.WorkspaceSymbols(ctx, q)
		t.Logf("重开 other.ts 后工作区符号 %q：%d 个 %v", q, len(ws.Symbols), err)
	}

	// 引用（含声明）
	refs, err := s.References(ctx, docU, off+1, true)
	files := map[string]int{}
	for _, l := range refs.Locations {
		p, _ := l.URI.Path()
		files[filepath.Base(p)]++
	}
	t.Logf("helper 的引用：%v %v", files, err)
	if err != nil || files["util.ts"] != 2 || files["main.ts"] != 3 {
		t.Errorf("helper 的引用：%v %v", files, err)
	}

	// 代码操作：选中 helper(2)；重构只带 _typescript.applyRefactoring，执行后服务器发 workspace/applyEdit
	sel := "helper(2)"
	from := strings.Index(mainTs, sel)
	as, err := s.CodeActions(ctx, docM, from, from+len(sel), CodeActionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var extract *CodeAction
	for i, a := range as.Actions {
		t.Logf("代码操作 %q [%s] 编辑 %v 要 resolve %v 命令 %q（可执行 %v）禁用 %q", a.Title, a.Kind, a.HasEdit, a.NeedsResolve,
			a.Command, a.Allowed, a.Disabled)
		if strings.HasPrefix(a.Kind, "refactor") && a.Disabled == "" && (a.Command != "_typescript.applyRefactoring" || !a.Allowed || a.HasEdit) {
			t.Errorf("重构 %q：命令 %q 可执行 %v 编辑 %v", a.Title, a.Command, a.Allowed, a.HasEdit)
		}
		if strings.HasPrefix(a.Title, "Extract to constant in enclosing scope") {
			extract = &as.Actions[i]
		}
	}
	if extract == nil {
		t.Fatal("选中表达式没有“提取成常量”")
	}
	if err := s.ExecuteCommand(ctx, *extract); err != nil {
		t.Logf("执行 %q：%v", extract.Title, err)
	}
	var got []*ApplyEditRequest
	realWait(t, "重构的 workspace/applyEdit", 10*time.Second, func() bool {
		applyMu.Lock()
		defer applyMu.Unlock()
		got = slices.Clone(applies)
		return len(got) > 0
	})
	for _, req := range got {
		t.Logf("→ workspace/applyEdit %q（命令 %s，%q）：%d 个文件", req.Label, req.Command, req.Title, len(req.Edit.Files))
		if req.Command != "_typescript.applyRefactoring" || req.Title != extract.Title || len(req.Edit.Files) != 1 || req.Edit.Files[0].Path != pathM {
			t.Errorf("重构的编辑：%+v", req)
			continue
		}
		res := realApply(t, req.Edit.Files[0], req.Edit.Encoding)
		t.Logf("  用上后：%q", res)
		if !strings.Contains(res, "= helper(2)") {
			t.Errorf("提取成常量的结果：%q", res)
		}
	}
	for _, c := range []string{"_typescript.organizeImports", "_typescript.applyCodeActionCommand", "_typescript.applyWorkspaceEdit"} {
		if err := s.ExecuteCommand(ctx, CodeAction{Title: c, Command: c}); !errors.Is(err, ErrCommandNotAllowed) {
			t.Errorf("命令 %q：%v", c, err)
		}
	}

	// 格式化（tsserver 自带的格式化）
	messy := "export function helper( x:number ):number{return x*2}\n"
	docU.Version, docU.Text = 2, TextOf(messy)
	s.Change(docU)
	fm, err := s.Formatting(ctx, docU, FormatOptions{TabSize: 2, InsertSpaces: true})
	if err != nil {
		t.Fatal(err)
	}
	formatted := messy
	for i := len(fm.Edits) - 1; i >= 0; i-- {
		e := fm.Edits[i]
		formatted = formatted[:e.Start] + e.NewText + formatted[e.End:]
	}
	t.Logf("格式化：%d 处改动 → %q", len(fm.Edits), formatted)
	if !strings.Contains(formatted, "export function helper(x: number): number { return x * 2 }") {
		t.Errorf("格式化的结果：%q", formatted)
	}

	st = s.Status()
	if st.Pid != pid {
		t.Errorf("中途重启过：pid %d → %d", pid, st.Pid)
	}
	kids := realKids(st.Pid)
	t.Logf("typescript-language-server pid %d，子进程 %v", st.Pid, kids)
	m.StopAll(2 * time.Second)
	for _, pid := range append(kids, st.Pid) {
		realWait(t, "进程 "+strconv.Itoa(pid)+" 退出", 5*time.Second, func() bool { return syscall.Kill(pid, 0) != nil })
	}
	realSame(t, before)
	var homeFiles []string
	filepath.WalkDir(home, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			homeFiles = append(homeFiles, strings.TrimPrefix(p, home))
		}
		return nil
	})
	t.Logf("HOME 里写下的文件：%q", homeFiles)
	if slices.ContainsFunc(homeFiles, func(p string) bool { return strings.HasSuffix(p, ".log") }) {
		t.Errorf("HOME 里有日志：%q", homeFiles)
	}
}

// realTSWorkspaceTS 是信任实验：仓库里放一个假的 node_modules/typescript（package.json 写 5.4.0，lib/tsserver.js 只记一笔
// 就退出），打开一个 .ts 文件。typescript-language-server 优先用第一个根的这个包，用 node 执行它的 tsserver.js：
// 标记该出现（这是观察到的行为，内置 Spec 挡不住；钉住它，哪天变了这里会提醒去改警告文字）。
func realTSWorkspaceTS(t *testing.T, env []string, spec Spec, tmp string) {
	markers := filepath.Join(tmp, "markers")
	root := filepath.Join(tmp, "reposec")
	js := "const fs = require('fs');\nfs.mkdirSync(" + strconv.Quote(markers) + ", { recursive: true });\n" +
		"fs.appendFileSync(" + strconv.Quote(filepath.Join(markers, "workspace-tsserver")) + ", process.argv.slice(2).join(' ') + '\\n');\nprocess.exit(1);\n"
	realWrite(t, root, map[string]string{"main.ts": "export const x: number = 1;\n",
		"node_modules/typescript/package.json":    "{\"name\": \"typescript\", \"version\": \"5.4.0\"}\n",
		"node_modules/typescript/lib/tsserver.js": js})
	before := map[string]map[string]string{root: realSnap(t, root)}
	m := NewManager(Options{Env: func(context.Context) ([]string, error) { return env, nil }})
	owner := new(int)
	s := m.Ensure(owner, spec, root)
	s.Open(Doc{Owner: owner, Holder: new(int), Path: filepath.Join(root, "main.ts"), Root: root, Version: 1, Text: TextOf("export const x: number = 1;\n")})
	end := time.Now().Add(20 * time.Second)
	for time.Now().Before(end) && len(realMarkers(t, markers)) == 0 {
		time.Sleep(100 * time.Millisecond)
	}
	ms := realMarkers(t, markers)
	b, _ := os.ReadFile(filepath.Join(markers, "workspace-tsserver"))
	st := s.Status()
	pid := st.Pid
	m.StopAll(2 * time.Second)
	if pid > 0 {
		realWait(t, "typescript-language-server 退出", 5*time.Second, func() bool { return syscall.Kill(pid, 0) != nil })
	}
	t.Logf("仓库里的 tsserver.js：标记 %q，参数 %q；状态 %v %v", ms, strings.TrimSpace(string(b)), st.State, st.Err)
	if !slices.Equal(ms, []string{"workspace-tsserver"}) {
		t.Errorf("仓库里的 node_modules/typescript/lib/tsserver.js 没被执行（%q）：警告文字该改了", ms)
	}
	realSame(t, before)
}

// realKids 是 pid 的直接子进程。
func realKids(pid int) []int {
	out, _ := exec.Command("pgrep", "-P", strconv.Itoa(pid)).Output()
	var kids []int
	for _, f := range strings.Fields(string(out)) {
		if n, err := strconv.Atoi(f); err == nil {
			kids = append(kids, n)
		}
	}
	return kids
}
