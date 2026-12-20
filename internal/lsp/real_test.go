//go:build unix

package lsp

import (
	"github.com/lemoeade/grove/internal/langserver"

	"context"
	"errors"
	"go/format"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// 这个文件是对着真的 gopls 的冒烟测试：平时跳过，WORKBENCH_LSP_REAL=1 才跑（要本机 PATH 上有 gopls 和 go）。
// 仓库是 t.TempDir() 里现写的两个模块；HOME 也指到临时目录，gopls 的缓存、GOPATH、构建缓存都落在那里，
// 不碰开发机上真的 ~/Library/Caches。假服务器测不到的东西在这里看：真的 initialize / 能力 / 设置、
// 位置换算（行里有中文）、一个进程管两个根、诊断来了又清、跳到标准库、停得掉、不往仓库里写东西；
// 编辑器里用的：增量改动后的诊断范围、补全（含自动 import）、resolve、签名帮助、符号、引用、文件监视、进度（realEditor）。
// 写操作（realEdits）：prepareRename / rename（跨文件、跨模块）、代码操作和 resolve、整理 import、格式化（和 gofmt 比），
// 命令一个都不执行；编辑只在内存里拿来核对，从不写盘。
// TestRealLoginEnv 真的跑一次用户的登录 shell（只读环境，不改任何东西），看取不取得到 PATH。

// realRepo 在 dir 下写一个模块，返回解掉符号链接的根。
func realRepo(t *testing.T, dir, mod string, files map[string]string) string {
	t.Helper()
	root := filepath.Join(dir, mod)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	files["go.mod"] = "module " + mod + "\n\ngo 1.21\n"
	for name, text := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// realTree 是 root 下所有文件的名字和内容（看服务器有没有往仓库里写东西）。
func realTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		out[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// realDiags 攒着每个文件最近一次的诊断。
type realDiags struct {
	mu  sync.Mutex
	by  map[string][]Diagnostic
	n   map[string]int // 收到过几次
	enc Encoding       // 最近一次的位置数法
}

func (r *realDiags) put(d Diagnostics) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.by == nil {
		r.by, r.n = map[string][]Diagnostic{}, map[string]int{}
	}
	r.by[d.Path], r.enc = d.Items, d.Encoding
	r.n[d.Path]++
}

func (r *realDiags) get(path string) ([]Diagnostic, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.by[path], r.n[path]
}

// realWait 等 ok 为真，最多 d。
func realWait(t *testing.T, what string, d time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("等不到：%s", what)
}

func TestRealGopls(t *testing.T) {
	if os.Getenv("WORKBENCH_LSP_REAL") == "" {
		t.Skip("WORKBENCH_LSP_REAL=1 才对着真的 gopls 跑")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	os.MkdirAll(home, 0o755)
	env := MergeEnv(os.Environ(), []string{"HOME=" + home, "GOPATH=" + filepath.Join(home, "go"), "GOCACHE=" + filepath.Join(home, "gocache"),
		"GOMODCACHE=" + filepath.Join(home, "go", "pkg", "mod"), "GOFLAGS=", "GOWORK=off"})
	if _, err := LookPath("gopls", env); err != nil {
		t.Skip("PATH 上没有 gopls：", err)
	}

	mainA := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tvar n int = \"字\"\n\t/* 中文注释 */ fmt.Println(helper(), n)\n}\n"
	utilA := "package main\n\n// helper 返回一句话。\nfunc helper() string { return \"好\" }\n"
	mainB := "package main\n\nfunc main() { println(other()) }\n\n// other 在第二个仓库里。\nfunc other() int { return 1 }\n"
	rootA := realRepo(t, tmp, "repoa", map[string]string{"main.go": mainA, "util.go": utilA, "lib/lib.go": realLib})
	rootB := realRepo(t, tmp, "repob", map[string]string{"main.go": mainB})
	// 第三个模块用 replace 依赖 repoa/lib（看跨模块改名）；本地 replace 不要 go.sum、不联网
	rootC := realRepo(t, tmp, "repoc", map[string]string{"main.go": realMainC})
	if err := os.WriteFile(filepath.Join(rootC, "go.mod"), []byte(realModC), 0o644); err != nil {
		t.Fatal(err)
	}
	before := [3]map[string]string{realTree(t, rootA), realTree(t, rootB), realTree(t, rootC)}

	m := NewManager(Options{Env: func(context.Context) ([]string, error) { return env, nil }})
	defer m.StopAll(2 * time.Second)
	owner := new(int)
	var diags realDiags
	var progMu sync.Mutex
	var progress []string // Status.Progress 出现过的文本（去重、按顺序）
	m.Subscribe(owner, Sub{Diagnostics: diags.put, Changed: func(st Status) {
		progMu.Lock()
		defer progMu.Unlock()
		if st.Progress != "" && !slices.Contains(progress, st.Progress) {
			progress = append(progress, st.Progress)
		}
	}})
	spec, ok := SpecFor("Go")
	if !ok {
		t.Fatal("没有 Go 的内置 Spec")
	}

	// 一个进程管两个根
	s := m.Ensure(owner, spec, rootA)
	if s2 := m.Ensure(owner, spec, rootB); s2 != s {
		t.Fatal("两个根没有共用一个 Server")
	}
	pathA, pathB := filepath.Join(rootA, "main.go"), filepath.Join(rootB, "main.go")
	holdA, holdB := new(int), new(int)
	docA := Doc{Owner: owner, Holder: holdA, Path: pathA, Root: rootA, Version: 1, Text: TextOf(mainA)}
	docB := Doc{Owner: owner, Holder: holdB, Path: pathB, Root: rootB, Version: 1, Text: TextOf(mainB)}
	start := time.Now()
	s.Open(docA)
	s.Open(docB)
	var st Status
	realWait(t, "gopls 就绪", 60*time.Second, func() bool {
		for _, x := range m.Status() {
			if x.Name == langserver.Gopls {
				st = x
			}
		}
		if st.State == Failed || st.State == Missing || st.State == Disabled {
			t.Fatalf("gopls 没起来：%v %v\n%s", st.State, st.Err, st.Stderr)
		}
		return st.State == Ready
	})
	t.Logf("就绪用了 %v，进程 %d，文件夹 %v", time.Since(start).Round(time.Millisecond), st.Pid, st.Folders)
	if st.Pid == 0 || !slices.Equal(st.Folders, []string{rootA, rootB}) || len(m.Status()) != 1 {
		t.Fatalf("状态不对：%+v（共 %d 个）", st, len(m.Status()))
	}

	// 诊断：类型错误，在行里中文之前；位置换算回字节后落在 "字" 那个字面量上
	realWait(t, "main.go 的诊断", 60*time.Second, func() bool { d, _ := diags.get(pathA); return len(d) > 0 })
	ds, _ := diags.get(pathA)
	found := false
	for _, d := range ds {
		t.Logf("诊断 %d:%d-%d:%d [%s] %s", d.Range.Start.Line, d.Range.Start.Character, d.Range.End.Line, d.Range.End.Character, d.Source, d.Message)
		if strings.Contains(d.Message, "cannot use") {
			found = true
			from, to := ToOff(docA.Text, d.Range.Start, diags.enc), ToOff(docA.Text, d.Range.End, diags.enc)
			if got := mainA[from:to]; got != "\"字\"" {
				t.Errorf("诊断的范围换算成字节后是 %q，要 %q（编码 %v）", got, "\"字\"", diags.enc)
			}
		}
	}
	if !found {
		t.Errorf("没有类型错误的诊断：%+v", ds)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 跳到定义：同仓库的另一个文件；光标前面有中文（UTF-16 / UTF-8 数法不一样）
	off := strings.Index(mainA, "helper()")
	def, err := s.Definition(ctx, docA, off+2)
	if err != nil || len(def.Locations) != 1 {
		t.Fatalf("helper 的定义：%+v %v", def, err)
	}
	if p, _ := def.Locations[0].URI.Path(); p != filepath.Join(rootA, "util.go") || def.Locations[0].Range.Start.Line != 3 {
		t.Errorf("helper 的定义在 %v", def.Locations[0])
	}
	// 跳到标准库：仓库外的文件
	def, err = s.Definition(ctx, docA, strings.Index(mainA, "Println")+2)
	if err != nil || len(def.Locations) != 1 {
		t.Fatalf("Println 的定义：%+v %v", def, err)
	}
	if p, _ := def.Locations[0].URI.Path(); !strings.HasSuffix(p, "/fmt/print.go") {
		t.Errorf("Println 的定义在 %v", def.Locations[0])
	} else {
		t.Logf("Println 在 %s:%d", p, def.Locations[0].Range.Start.Line+1)
	}

	// 悬停：声明和注释；范围换算回来是那个名字；不带 pkg.go.dev 链接（linksInHover 关了）
	h, err := s.Hover(ctx, docA, off+2)
	if err != nil || !strings.Contains(h.Contents.Value, "func helper() string") || !strings.Contains(h.Contents.Value, "返回一句话") {
		t.Errorf("helper 的悬停：%+v %v", h, err)
	}
	if h.Start != off || h.End != off+len("helper") {
		t.Errorf("悬停的范围 %d–%d，要 %d–%d", h.Start, h.End, off, off+len("helper"))
	}
	h, err = s.Hover(ctx, docA, strings.Index(mainA, "Println")+2)
	if err != nil || !strings.Contains(h.Contents.Value, "func fmt.Println") {
		t.Errorf("Println 的悬停：%+v %v", h, err)
	}
	if strings.Contains(h.Contents.Value, "pkg.go.dev") {
		t.Errorf("悬停里还有 pkg.go.dev 链接：%s", h.Contents.Value)
	}
	t.Logf("Println 的悬停（%s）：%q", h.Contents.Kind, h.Contents.Value)

	// 第二个仓库：同一个进程答
	def, err = s.Definition(ctx, docB, strings.Index(mainB, "other()")+1)
	if err != nil || len(def.Locations) != 1 {
		t.Fatalf("other 的定义：%+v %v", def, err)
	}
	if p, _ := def.Locations[0].URI.Path(); p != pathB || def.Locations[0].Range.Start.Line != 5 {
		t.Errorf("other 的定义在 %v", def.Locations[0])
	}

	// 改掉错误（只在内存里，不写盘）：诊断清掉
	_, n0 := diags.get(pathA)
	fixed := strings.Replace(mainA, "var n int = \"字\"", "var n string = \"字\"", 1)
	docA.Version, docA.Text = 2, TextOf(fixed)
	s.Change(docA)
	realWait(t, "改好以后诊断清掉", 60*time.Second, func() bool {
		d, n := diags.get(pathA)
		return n > n0 && len(d) == 0
	})
	// 改过以后的定义按新文本算
	def, err = s.Definition(ctx, docA, strings.Index(fixed, "helper()")+2)
	if err != nil || len(def.Locations) != 1 || def.Version != 2 {
		t.Errorf("改过以后 helper 的定义：%+v %v", def, err)
	}

	docA = realEditor(t, ctx, m, s, owner, &diags, rootA, docA, fixed)
	realEdits(t, ctx, m, s, owner, spec, rootA, rootC, docA)
	progMu.Lock()
	t.Logf("进度文本：%q", progress)
	progMu.Unlock()
	before[0][filepath.Join(rootA, "extra.go")] = realExtra // 测试自己在磁盘上建的

	// 停：进程在时限里退出
	pid := st.Pid
	t0 := time.Now()
	m.StopAll(2 * time.Second)
	realWait(t, "gopls 退出", 5*time.Second, func() bool { return syscall.Kill(pid, 0) != nil })
	t.Logf("停掉用了 %v", time.Since(t0).Round(time.Millisecond))

	// 没往仓库里写东西（go.sum、改过的 go.mod、别的文件都不该有）
	for i, root := range []string{rootA, rootB, rootC} {
		after := realTree(t, root)
		if len(after) != len(before[i]) {
			t.Errorf("%s 里的文件变了：%v", root, after)
		}
		for p, text := range before[i] {
			if after[p] != text {
				t.Errorf("%s 被改了", p)
			}
		}
	}
	// 缓存落在临时的 HOME 里
	if c, _ := filepath.Glob(filepath.Join(home, "Library", "Caches", "gopls*")); len(c) > 0 {
		t.Logf("gopls 的缓存在 %v", c)
	}
}

// realExtra 是 realEditor 在磁盘上新建的文件（看文件监视）。
const realExtra = "package main\n\n// extraThing 是后来在磁盘上建的。\nfunc extraThing() int { return 2 }\n"

// realEditor 是编辑器里用的部分：增量改动后的诊断、补全（含自动 import）、resolve、签名帮助、文档符号、
// 工作区符号、跨文件引用、文件监视。docA 现在是 text（没有错误）。返回最后的 docA。
func realEditor(t *testing.T, ctx context.Context, m *Manager, s *Server, owner any, diags *realDiags, rootA string, docA Doc, text string) Doc {
	pathA := docA.Path
	f := s.Features()
	t.Logf("能力：同步 %d，编码 %s，补全触发 %q，resolve %v，签名触发 %q / %q", f.SyncKind, f.Encoding, f.CompletionTriggers,
		f.CompletionResolve, f.SignatureTriggers, f.SignatureRetriggers)
	if !f.Ready || !f.Completion || !f.SignatureHelp || !f.DocumentSymbols || !f.WorkspaceSymbols || !f.References {
		t.Fatalf("能力不全：%+v", f)
	}
	change := func(next string) {
		docA.Version++
		docA.Text = TextOf(next)
		text = next
		s.Change(docA)
	}
	byteRange := func(tx Text, r Range, enc Encoding) string {
		return tx.Slice(ToOff(tx, r.Start, enc), ToOff(tx, r.End, enc))
	}

	// 增量改动：先在前面加一行中文和 emoji，再改字面量（还是字符串，没错），最后把类型改错。
	// 诊断的范围要落在最新文本里的字面量上（每一步都是一个带范围的改动，算错一点范围就偏了）
	if f.SyncKind != 2 {
		t.Errorf("gopls 该是增量同步，得到 %d", f.SyncKind)
	}
	change(strings.Replace(text, "func main() {\n", "func main() {\n\t// 再加一行中文 😀\n", 1))
	change(strings.Replace(text, "= \"字\"", "= \"字😀字\"", 1))
	_, n0 := diags.get(pathA)
	change(strings.Replace(text, "var n string", "var n int", 1))
	base := text
	realWait(t, "增量改动后的诊断", 60*time.Second, func() bool {
		d, n := diags.get(pathA)
		return n > n0 && slices.ContainsFunc(d, func(x Diagnostic) bool { return strings.Contains(x.Message, "cannot use") })
	})
	ds, _ := diags.get(pathA)
	for _, d := range ds {
		if strings.Contains(d.Message, "cannot use") {
			if got := byteRange(docA.Text, d.Range, diags.enc); got != "\"字😀字\"" {
				t.Errorf("增量改动后诊断的范围是 %q（%v）", got, d.Range)
			}
		}
	}

	// 补全：fmt. 之后
	change(strings.Replace(base, "\n}\n", "\n\tfmt.\n}\n", 1))
	off := strings.LastIndex(text, "\tfmt.\n") + len("\tfmt.")
	c, err := s.Completion(ctx, docA, off, CompletionTrigger{Character: "."})
	if err != nil {
		t.Fatal(err)
	}
	var println CompletionItem
	for _, it := range c.Items {
		if it.Label == "Println" {
			println = it
		}
	}
	t.Logf("fmt. 的补全 %d 项（incomplete %v），Println：%q 片段 %v 范围 %d–%d（替换到 %d） sortText %q", len(c.Items), c.Incomplete,
		println.InsertText, println.Snippet, println.Start, println.End, println.ReplaceEnd, println.SortText)
	if println.Label == "" {
		t.Fatalf("fmt. 的补全里没有 Println")
	}
	if println.Start < 0 || println.Start > off || println.End < off || !strings.HasPrefix(println.InsertText, "Println") ||
		!strings.HasPrefix("Println", text[println.Start:off]) {
		t.Errorf("Println 的范围不能用：%d–%d（光标 %d）%q", println.Start, println.End, off, println.InsertText)
	}
	// resolve：gopls 声明了就要能用；没声明就该是 ErrUnsupported
	r, err := s.Resolve(ctx, println)
	switch {
	case f.CompletionResolve && err != nil:
		t.Errorf("resolve：%v", err)
	case f.CompletionResolve:
		t.Logf("resolve 后：detail %q，文档 %q", r.Detail, r.Documentation.Value)
	case !errors.Is(err, ErrUnsupported):
		t.Errorf("没声明 resolve 却得到 %v", err)
	default:
		t.Logf("gopls 没声明 completionItem/resolve")
	}

	// 自动 import：strings 没 import，补全 Join 时带上 import 的改动
	change(strings.Replace(base, "\n}\n", "\n\tstrings.Jo\n}\n", 1))
	off = strings.LastIndex(text, "strings.Jo") + len("strings.Jo")
	var join CompletionItem
	realWait(t, "带 import 的补全", 30*time.Second, func() bool {
		c, err := s.Completion(ctx, docA, off, CompletionTrigger{})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range c.Items {
			if it.Label == "Join" && len(it.AdditionalEdits) > 0 {
				join = it
				return true
			}
		}
		return false
	})
	// 按偏移从后往前用上所有改动，结果要 import 了 strings
	edits := append([]Edit{{Start: join.Start, End: join.End, NewText: join.InsertText}}, join.AdditionalEdits...)
	slices.SortFunc(edits, func(a, b Edit) int { return b.Start - a.Start })
	out := text
	for _, e := range edits {
		out = out[:e.Start] + e.NewText + out[e.End:]
	}
	t.Logf("Join 的附加改动 %+v", join.AdditionalEdits)
	if !strings.Contains(out, "\"strings\"") || !strings.Contains(out, "strings.Join") {
		t.Errorf("用上 Join 的改动后：\n%s", out)
	}

	// 签名帮助：helper( 里，和 fmt.Println(helper(), ⸱ 里
	change(base)
	off = strings.Index(text, "helper(") + len("helper(")
	h, err := s.SignatureHelp(ctx, docA, off, SignatureTrigger{Character: "("})
	if err != nil || len(h.Signatures) == 0 || !strings.Contains(h.Signatures[h.Active].Label, "helper()") {
		t.Errorf("helper( 的签名帮助：%+v %v", h, err)
	} else {
		t.Logf("helper( 的签名：%q，当前参数 %d", h.Signatures[h.Active].Label, h.ActiveParam)
	}
	off = strings.Index(text, "helper(), ") + len("helper(), ")
	h, err = s.SignatureHelp(ctx, docA, off, SignatureTrigger{Character: ","})
	if err != nil || len(h.Signatures) == 0 {
		t.Errorf("Println( 的签名帮助：%+v %v", h, err)
	} else {
		sig := h.Signatures[h.Active]
		t.Logf("Println 的签名：%q，参数 %+v，当前 %d", sig.Label, sig.Params, h.ActiveParam)
		if !strings.Contains(sig.Label, "Println") || len(sig.Params) == 0 || h.ActiveParam != 0 {
			t.Errorf("Println 的签名不对：%+v", h)
		}
		for _, p := range sig.Params {
			if p.Start < 0 || sig.Label[p.Start:p.End] != p.Label {
				t.Errorf("参数 %+v 的偏移对不上 %q", p, sig.Label)
			}
		}
	}

	// 文档符号
	syms, err := s.DocumentSymbols(ctx, docA)
	if err != nil || len(syms.Symbols) == 0 {
		t.Fatalf("文档符号：%+v %v", syms, err)
	}
	for _, sy := range syms.Symbols {
		t.Logf("符号 %s（%d）%q", sy.Name, sy.Kind, sy.Detail)
		if text[sy.SelStart:sy.SelEnd] != sy.Name || sy.Start > sy.SelStart || sy.End < sy.SelEnd {
			t.Errorf("符号 %s 的范围不对 %+v", sy.Name, sy)
		}
	}
	if syms.Symbols[0].Name != "main" || syms.Symbols[0].Kind != SymbolFunction || syms.Version != docA.Version {
		t.Errorf("文档符号 %+v", syms)
	}

	// 跨文件引用：util.go 也打开
	pathU := filepath.Join(rootA, "util.go")
	utilText, _ := os.ReadFile(pathU)
	docU := Doc{Owner: owner, Holder: new(int), Path: pathU, Root: rootA, Version: 1, Text: TextOf(string(utilText))}
	s.Open(docU)
	off = strings.Index(text, "helper()") + 1
	for _, decl := range []bool{true, false} {
		refs, err := s.References(ctx, docA, off, decl)
		if err != nil {
			t.Fatal(err)
		}
		files := map[string]int{}
		for _, l := range refs.Locations {
			p, _ := l.URI.Path()
			files[filepath.Base(p)]++
			tx := map[string]Text{pathA: docA.Text, pathU: docU.Text}[p]
			if tx == nil || byteRange(tx, l.Range, refs.Encoding) != "helper" {
				t.Errorf("引用 %v 不在 helper 上", l)
			}
		}
		t.Logf("includeDeclaration=%v：%v", decl, files)
		if files["main.go"] != 1 || (decl && files["util.go"] != 1) || (!decl && files["util.go"] != 0) {
			t.Errorf("includeDeclaration=%v 的引用 %v", decl, files)
		}
	}

	// 工作区符号
	ws, err := s.WorkspaceSymbols(ctx, "helper")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, sy := range ws.Symbols {
		if sy.Name == "helper" && sy.Path == pathU {
			found = true
			t.Logf("工作区符号 helper：容器 %q，种类 %d，%v", sy.Container, sy.Kind, sy.Range)
			if !sy.HasRange || byteRange(docU.Text, sy.Range, ws.Encoding) != "helper" {
				t.Errorf("工作区符号的范围 %+v", sy)
			}
		}
	}
	if !found {
		t.Errorf("工作区符号里没有 helper：%+v", ws.Symbols)
	}

	// 文件监视：gopls 注册了 glob；在磁盘上建一个新文件、通知以后它的符号查得到
	realWait(t, "文件监视的注册", 30*time.Second, func() bool { return s.Status().Watching > 0 })
	t.Logf("注册了 %d 个 glob", s.Status().Watching)
	extra := filepath.Join(rootA, "extra.go")
	if err := os.WriteFile(extra, []byte(realExtra), 0o644); err != nil {
		t.Fatal(err)
	}
	ignored := filepath.Join(rootA, "notes.txt") // 不匹配：不发
	if sent, reloaded := s.FilesChanged(rootA, []FileChange{{Path: extra, Type: FileCreated}, {Path: ignored, Type: FileCreated}}); sent != 1 || reloaded {
		t.Errorf("FilesChanged 发了 %d 项（reloaded %v）", sent, reloaded)
	}
	realWait(t, "新文件的符号", 30*time.Second, func() bool {
		ws, err := s.WorkspaceSymbols(ctx, "extraThing")
		return err == nil && slices.ContainsFunc(ws.Symbols, func(x WorkspaceSymbol) bool { return x.Name == "extraThing" && x.Path == extra })
	})
	m.FilesChanged(rootA, []FileChange{{Path: extra, Type: FileChanged}}) // 走 Manager 的路也不出错
	s.Close(docU.Holder, pathU)
	return docA
}

// 跨模块改名：repoa/lib 被 repoc 用 replace 依赖。
const (
	realLib   = "package lib\n\n// Shared 给别的模块用。\nfunc Shared() int { return 3 }\n"
	realMainC = "package main\n\nimport \"repoa/lib\"\n\nfunc main() { println(lib.Shared()) }\n"
	realModC  = "module repoc\n\ngo 1.21\n\nrequire repoa v0.0.0\n\nreplace repoa => ../repoa\n"
)

// realApply 把一个文件的编辑用到它对着的文本上（打开的用 Edits，没打开的按磁盘内容换算 Positions）。只在内存里。
func realApply(t *testing.T, fe FileEdit, enc Encoding) string {
	t.Helper()
	var text string
	es := fe.Edits
	if fe.Open {
		text = fe.Text.Slice(0, fe.Text.Len())
	} else {
		b, err := os.ReadFile(fe.Path)
		if err != nil {
			t.Fatal(err)
		}
		text = string(b)
		if es, err = ResolveEdits(text, fe.Positions, enc); err != nil {
			t.Fatalf("%s：%v", fe.Path, err)
		}
	}
	for i := len(es) - 1; i >= 0; i-- {
		text = text[:es[i].Start] + es[i].NewText + text[es[i].End:]
	}
	return text
}

func realLogEdit(t *testing.T, what string, we WorkspaceEdit) {
	t.Helper()
	t.Logf("%s：%d 个文件，资源操作 %q，编码 %s", what, len(we.Files), we.ResourceOps, we.Encoding)
	for _, fe := range we.Files {
		t.Logf("  %s open=%v 带版本=%v(%d) 版本 %d：%d 处字节改动、%d 处行列改动", fe.Path, fe.Open, fe.HasVersion, fe.WireVersion,
			fe.Version, len(fe.Edits), len(fe.Positions))
	}
}

// realEdits 是写操作的部分：改名、代码操作、整理 import、格式化、命令不执行。所有编辑只在内存里核对。
// docA 是 repoa/main.go 现在的样子（打开着，没有 util.go）。
func realEdits(t *testing.T, ctx context.Context, m *Manager, s *Server, owner any, spec Spec, rootA, rootC string, docA Doc) {
	f := s.Features()
	t.Logf("写操作的能力：rename %v prepare %v codeAction %v resolve %v formatting %v，命令 %d 个 %q", f.Rename, f.PrepareRename,
		f.CodeActions, f.CodeActionResolve, f.Formatting, len(f.Commands), f.Commands)
	if !f.Rename || !f.PrepareRename || !f.CodeActions || !f.Formatting {
		t.Fatalf("写操作的能力不全：%+v", f)
	}
	if len(spec.EditCommands) != 0 {
		t.Fatalf("gopls 不该有可执行的命令：%q", spec.EditCommands)
	}
	change := func(next string) {
		docA.Version++
		docA.Text = TextOf(next)
		s.Change(docA)
	}
	text := docA.Text.Slice(0, docA.Text.Len())
	pathU := filepath.Join(rootA, "util.go")
	utilText, _ := os.ReadFile(pathU)
	docU := Doc{Owner: owner, Holder: new(int), Path: pathU, Root: rootA, Version: 1, Text: TextOf(string(utilText))}
	s.Open(docU)
	defer s.Close(docU.Holder, pathU)

	// prepareRename：光标在 helper 中间，范围是整个名字
	off := strings.Index(text, "helper()") + 2
	pr, err := s.PrepareRename(ctx, docA, off)
	t.Logf("prepareRename：%+v %v", pr, err)
	if err != nil || !pr.OK || text[pr.Start:pr.End] != "helper" || pr.Placeholder != "helper" {
		t.Errorf("prepareRename：%+v %v", pr, err)
	}
	// 关键字上不能改名
	if pr, err := s.PrepareRename(ctx, docA, strings.Index(text, "func")+1); err == nil && pr.OK {
		t.Logf("关键字 func 上 prepareRename 也给了范围：%+v", pr)
	} else {
		t.Logf("关键字 func 上 prepareRename：%+v %v", pr, err)
	}

	// rename：跨两个文件（都打开着）
	we, err := s.Rename(ctx, docA, off, "helperRenamed")
	if err != nil {
		t.Fatal(err)
	}
	realLogEdit(t, "rename helper", we)
	got := map[string]string{}
	for _, fe := range we.Files {
		got[filepath.Base(fe.Path)] = realApply(t, fe, we.Encoding)
	}
	if len(we.Files) != 2 || !strings.Contains(got["main.go"], "helperRenamed()") || strings.Contains(got["main.go"], "helper()") ||
		!strings.Contains(got["util.go"], "func helperRenamed() string") || strings.Contains(got["util.go"], "func helper(") {
		t.Errorf("改名的结果：%q", got)
	}
	for _, fe := range we.Files {
		if !fe.Open {
			t.Errorf("%s 打开着却没当打开的处理：%+v", fe.Path, fe)
		}
	}

	// 跨模块：repoc 用 replace 依赖 repoa/lib；加进来、等它能跳到 repoa 里的定义
	if s2 := m.Ensure(owner, spec, rootC); s2 != s {
		t.Fatal("第三个根没有共用一个 Server")
	}
	pathC := filepath.Join(rootC, "main.go")
	docC := Doc{Owner: owner, Holder: new(int), Path: pathC, Root: rootC, Version: 1, Text: TextOf(realMainC)}
	s.Open(docC)
	defer s.Close(docC.Holder, pathC)
	pathL := filepath.Join(rootA, "lib", "lib.go")
	offC := strings.Index(realMainC, "Shared") + 2
	realWait(t, "repoc 里跳到 repoa/lib 的定义", 60*time.Second, func() bool {
		def, err := s.Definition(ctx, docC, offC)
		if err != nil || len(def.Locations) != 1 {
			return false
		}
		p, _ := def.Locations[0].URI.Path()
		return p == pathL
	})
	for _, from := range []string{"repoc（使用方）", "repoa/lib（声明处）"} {
		d, o := docC, offC
		if strings.HasPrefix(from, "repoa") {
			d = Doc{Owner: owner, Holder: new(int), Path: pathL, Root: rootA, Version: 1, Text: TextOf(realLib)}
			s.Open(d)
			o = strings.Index(realLib, "func Shared") + len("func S")
		}
		we, err := s.Rename(ctx, d, o, "SharedRenamed")
		if d.Path == pathL {
			s.Close(d.Holder, pathL)
		}
		if err != nil {
			t.Logf("从 %s 跨模块改名：%v", from, err)
			continue
		}
		realLogEdit(t, "从 "+from+" 改 Shared", we)
		files := map[string]bool{}
		for _, fe := range we.Files {
			out := realApply(t, fe, we.Encoding)
			files[fe.Path] = true
			if !strings.Contains(out, "SharedRenamed") || strings.Contains(out, "Shared(") {
				t.Errorf("%s 改完是 %q", fe.Path, out)
			}
		}
		t.Logf("从 %s 改名跨模块：%v（repoc %v，repoa/lib %v）", from, files[pathC] && files[pathL], files[pathC], files[pathL])
		if !files[d.Path] {
			t.Errorf("改名的编辑里没有发请求的文件 %s", d.Path)
		}
	}

	// 代码操作：选中 helper() 这个调用（gopls 给 extract / inline 之类，声明了 resolve 时不带编辑）
	from := strings.Index(text, "helper()")
	as, err := s.CodeActions(ctx, docA, from, from+len("helper()"), CodeActionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var lazy []CodeAction
	for _, a := range as.Actions {
		t.Logf("代码操作 %q [%s] 编辑 %v 要 resolve %v 命令 %q（可执行 %v）禁用 %q", a.Title, a.Kind, a.HasEdit, a.NeedsResolve,
			a.Command, a.Allowed, a.Disabled)
		if a.NeedsResolve {
			lazy = append(lazy, a)
		}
		if a.Command != "" {
			if err := s.ExecuteCommand(ctx, a); !errors.Is(err, ErrCommandNotAllowed) {
				t.Errorf("gopls 的命令 %q 没被拦下：%v", a.Command, err)
			}
		}
	}
	if len(lazy) == 0 {
		t.Errorf("没有要 resolve 的代码操作")
	}
	for _, a := range lazy {
		r, err := s.ResolveCodeAction(ctx, a)
		if err != nil {
			t.Errorf("resolve %q：%v", a.Title, err)
			continue
		}
		if !r.HasEdit || r.EditErr != nil || len(r.Edit.Files) == 0 {
			t.Errorf("resolve %q 后没有能用的编辑：%+v", a.Title, r)
			continue
		}
		realLogEdit(t, "resolve "+a.Title, r.Edit)
		for _, fe := range r.Edit.Files {
			if fe.Path == docA.Path {
				t.Logf("  用上后 main.go：%q", realApply(t, fe, r.Edit.Encoding))
			}
		}
		if r.Command != "" {
			t.Logf("  resolve 后还带命令 %q（可执行 %v）", r.Command, r.Allowed)
		}
	}

	// 整理 import：多 import 一个没用的 os
	unorganized := strings.Replace(text, "import \"fmt\"", "import (\n\t\"os\"\n\t\"fmt\"\n)", 1)
	change(unorganized)
	as, err = s.CodeActions(ctx, docA, 0, 0, CodeActionOptions{Only: []string{KindSourceOrganizeImports}})
	if err != nil {
		t.Fatal(err)
	}
	var org *CodeAction
	for i, a := range as.Actions {
		t.Logf("整理 import 的代码操作 %q [%s] 编辑 %v 要 resolve %v", a.Title, a.Kind, a.HasEdit, a.NeedsResolve)
		if a.Kind == KindSourceOrganizeImports {
			org = &as.Actions[i]
		}
	}
	if org == nil {
		t.Fatalf("没有整理 import 的代码操作：%+v", as.Actions)
	}
	a := *org
	if a.NeedsResolve {
		if a, err = s.ResolveCodeAction(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	if !a.HasEdit || a.EditErr != nil || len(a.Edit.Files) != 1 {
		t.Fatalf("整理 import 的编辑：%+v", a)
	}
	out := realApply(t, a.Edit.Files[0], a.Edit.Encoding)
	t.Logf("整理 import 后：%q", out)
	if strings.Contains(out, "\"os\"") || !strings.Contains(out, "\"fmt\"") {
		t.Errorf("整理 import 后：%q", out)
	}

	// 格式化：和 gofmt（go/format）的结果一样
	messy := strings.Replace(text, "fmt.Println(helper(), n)", "fmt.Println( helper(),n )", 1) + "\nfunc  messy( a int,b  string )  {\n  if a>1 {return}\n}\n"
	change(messy)
	want, err := format.Source([]byte(messy))
	if err != nil {
		t.Fatal(err)
	}
	fm, err := s.Formatting(ctx, docA, FormatOptions{TabSize: 4, InsertSpaces: false})
	if err != nil {
		t.Fatal(err)
	}
	formatted := messy
	for i := len(fm.Edits) - 1; i >= 0; i-- {
		e := fm.Edits[i]
		formatted = formatted[:e.Start] + e.NewText + formatted[e.End:]
	}
	t.Logf("格式化：%d 处改动，版本 %d", len(fm.Edits), fm.Version)
	if formatted != string(want) || fm.Version != docA.Version {
		t.Errorf("格式化的结果和 gofmt 不一样：\n%q\n%q", formatted, want)
	}

	// 命令一个都不执行：gopls 声明的命令都不在白名单里
	for _, c := range append([]string{"gopls.tidy", "gopls.apply_fix"}, f.Commands...) {
		if err := s.ExecuteCommand(ctx, CodeAction{Title: c, Command: c}); !errors.Is(err, ErrCommandNotAllowed) {
			t.Errorf("命令 %q：%v", c, err)
		}
	}
	change(text)
}

func TestRealLoginEnv(t *testing.T) {
	if os.Getenv("WORKBENCH_LSP_REAL") == "" {
		t.Skip("WORKBENCH_LSP_REAL=1 才真的跑登录 shell")
	}
	e := &LoginEnv{}
	ctx, cancel := context.WithTimeout(context.Background(), EnvTimeout)
	defer cancel()
	start := time.Now()
	env, err := e.Get(ctx)
	if err != nil {
		t.Fatalf("%s 的登录环境没取到：%v", e.shell(), err)
	}
	t.Logf("%s：%d 个变量，用了 %v", e.shell(), len(env), time.Since(start).Round(time.Millisecond))
	if Getenv(env, "PATH") == "" || Getenv(env, "HOME") == "" {
		t.Errorf("登录环境里没有 PATH / HOME")
	}
	for _, name := range []string{"gopls", "typescript-language-server"} {
		p, err := LookPath(name, env)
		t.Logf("%s：%s %v", name, p, err)
	}
}
