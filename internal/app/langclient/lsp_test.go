package langclient

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// 悬停内容拆成声明和说明：说明留着 Markdown 的原文，声明拿走以后两头的分隔线也去掉；每家的写法不一样。
func TestHoverText(t *testing.T) {
	for _, c := range []struct{ name, in, code, lang, doc string }{
		{"gopls", "```go\nfunc Foo(x int) error\n```\n\n---\n\nFoo does **things**, see [Bar](https://x/y#Bar).\n\n\n## Notes\n\n```go\nFoo(1)\n```\n\n---\n",
			"func Foo(x int) error", "go", "Foo does **things**, see [Bar](https://x/y#Bar).\n\n\n## Notes\n\n```go\nFoo(1)\n```"},
		{"rust-analyzer 先一块模块路径", "\n```rust\nalloc::vec::Vec\n```\n\n```rust\npub fn push(&mut self, value: T)\n```\n\n---\n\nAppends an element.",
			"alloc::vec::Vec\npub fn push(&mut self, value: T)", "rust", "Appends an element."},
		{"clangd 放在最后", "### function `add`\n\n---\n→ `int`  \nParameters:\n- `int a`\n\nAdds.\n\n---\n```cpp\nint add(int a)\n```",
			"int add(int a)", "cpp", "### function `add`\n\n---\n→ `int`  \nParameters:\n- `int a`\n\nAdds."},
		{"只有声明", "```typescript\nconst x: number\n```\n", "const x: number", "typescript", ""},
		{"中间举例的代码块留在说明里", "Call it like this:\n\n```go\nf()\n```\n\nand wait.", "", "", "Call it like this:\n\n```go\nf()\n```\n\nand wait."},
		{"没有收尾的代码块", "```go\nfunc f()", "func f()", "go", ""},
		{"行内的 ```x``` 不是代码块", "```x``` is code", "", "", "```x``` is code"},
		{"回车换行", "```go\r\nfunc f()\r\n```\r\nDoc.\r\n", "func f()", "go", "Doc."},
	} {
		code, lang, doc := hoverText(lsp.MarkupContent{Kind: "markdown", Value: c.in})
		if code != c.code || lang != c.lang || doc != (DocText{c.doc, true}) {
			t.Errorf("%s：\n%q %q\n%q\n应为\n%q %q\n%q", c.name, code, lang, doc.Text, c.code, c.lang, c.doc)
		}
	}
	if code, _, doc := hoverText(lsp.MarkupContent{Kind: "plaintext", Value: "\n  plain *text*  "}); code != "" || doc != (DocText{"  plain *text*", false}) {
		t.Errorf("纯文本：%q %+v", code, doc)
	}
	_, _, doc := hoverText(lsp.MarkupContent{Kind: "markdown", Value: strings.Repeat("长", lspDocMax)})
	if len(doc.Text) > lspDocMax || !strings.HasSuffix(doc.Text, "…") || !utf8.ValidString(doc.Text) {
		t.Errorf("上限：%d", len(doc.Text))
	}
}

// 每个根一个进程的服务器（clangd、自定义的）为仓库外的文件起了个根为 "" 的进程：它的状态变了只清仓库外文件的问题，
// 不清各仓库的（以前 "" 当成“全部”）；共用一个进程的服务器状态变了照旧全清。
func TestLSPClearRootless(t *testing.T) {
	alpha, beta, _, _ := testutil.ThreeRepos(t)
	h, lm := newHost(t, alpha.Root, beta.Root)
	outside := filepath.Join(t.TempDir(), "stdio.h")
	put := func() {
		for _, f := range []struct{ abs, root, rel string }{
			{filepath.Join(alpha.Root, "a.c"), alpha.Root, "a.c"},
			{filepath.Join(beta.Root, "b.c"), beta.Root, "b.c"},
			{outside, "", filepath.ToSlash(outside)},
		} {
			h.problems().LSPReplace("clangd", f.abs, f.root, f.rel, []problems.Problem{{Line: 1, Col: 1, Msg: "bad", Source: "clangd"}})
		}
	}
	roots := func() []string {
		var out []string
		list, _, _ := h.problems().ProblemList()
		for _, p := range list {
			out = append(out, p.Root)
		}
		slices.Sort(out)
		return out
	}
	put()
	if got := roots(); len(got) != 3 {
		t.Fatalf("放进去的：%q", got)
	}
	lm.lspChanged(lsp.Status{Name: "clangd", State: lsp.Starting})
	if got, want := roots(), []string{alpha.Root, beta.Root}; !slices.Equal(got, want) {
		t.Errorf("仓库外的进程重启后剩 %q，应是 %q", got, want)
	}
	lm.lspChanged(lsp.Status{Name: "clangd", Root: beta.Root, State: lsp.Stopped})
	if got, want := roots(), []string{alpha.Root}; !slices.Equal(got, want) {
		t.Errorf("beta 的进程停了后剩 %q，应是 %q", got, want)
	}
	put()
	lm.lspChanged(lsp.Status{Name: "clangd", Shared: true, State: lsp.Failed})
	if got := roots(); len(got) != 0 {
		t.Errorf("共用进程崩了应全清：%q", got)
	}
}

// 仓库移出列表之后才到的诊断（移除前已经排在主线程队列里）不写回来：以前按“不在仓库里的文件”存成 Root 为空的行，
// 之后没有谁再清它。
func TestLSPDiagnosticsAfterRepoRemoved(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "beta") // 已经不在列表里的仓库
	h, lm := newHost(t, t.TempDir())
	h.set.LangServers = map[string]workspace.LangServer{langserver.Gopls: {On: true}, langserver.Clangd: {On: true}}
	bad := []problems.Problem{{Line: 1, Col: 1, Msg: "bad", Source: "x"}}
	// 所有根共用一个进程的（gopls）
	lm.lspDiagnostics(lsp.Diagnostics{Server: langserver.Gopls, Path: filepath.Join(gone, "beta.go"), Shared: true}, bad, nil)
	// 每个根一个进程的（clangd）：报它的进程的根已经不在列表里
	lm.lspDiagnostics(lsp.Diagnostics{Server: langserver.Clangd, Path: filepath.Join(gone, "b.c"), Root: gone}, bad, nil)
	if list, _, _ := h.problems().ProblemList(); len(list) != 0 {
		t.Errorf("移除的仓库的诊断不该写回来：%+v", list)
	}
	// 对照：在列表里的照收
	lm.lspDiagnostics(lsp.Diagnostics{Server: langserver.Gopls, Path: filepath.Join(h.repos[0].Root, "a.go"), Shared: true}, bad, nil)
	if list, _, _ := h.problems().ProblemList(); len(list) != 1 {
		t.Errorf("在列表里的仓库的诊断该收下：%+v", list)
	}
}

// 服务器每次改动后都把诊断重报一遍（gopls、tsc），多数时候和上次一样：面板的列表不重排（千级问题时每次按键都重新去重、
// 排序整个列表）。编辑器里那个文件照样按这一版的位置画：锚点换成新的一版。
func TestLSPSameDiagnosticsKeepList(t *testing.T) {
	src := "package main\n\nvar x = 1 // BAD\n"
	h, lm := newHost(t, t.TempDir())
	h.set.LangServers = map[string]workspace.LangServer{langserver.Gopls: {On: true}}
	d := h.add(h.repos[0], "main.go", src)
	lm.SyncLSP(d)
	probs := h.problems()
	at := strings.Index(src, "BAD")
	publish := func() {
		t.Helper()
		ev := lsp.Diagnostics{Server: langserver.Gopls, Path: d.Abs, Shared: true, Holder: d.Buf, Text: d.Buf.Snapshot(),
			Encoding: lsp.UTF8, Items: []lsp.Diagnostic{{Severity: 1, Message: "bad word",
				Range: lsp.Range{Start: lsp.Position{Line: 2, Character: at - 14}, End: lsp.Position{Line: 2, Character: at - 11}}}}}
		ps, ds := problems.FromLSP(ev)
		lm.lspDiagnostics(ev, ps, ds)
		probs.SyncProblems(d)
	}
	publish()
	list, _, _ := probs.ProblemList()
	ver := h.probs.Ver
	if len(list) != 1 || list[0].Msg != "bad word" {
		t.Fatalf("问题：%+v", list)
	}

	// 一字不差地又报了一遍：列表还是那一份
	publish()
	if again, _, _ := probs.ProblemList(); h.probs.Ver != ver || &again[0] != &list[0] {
		t.Errorf("一样的诊断又报一遍，面板的列表重排了（Ver %d → %d）", ver, h.probs.Ver)
	}

	// 在 BAD 前面插一个字：上一版的锚点跟着挪是 QBAD 或 BAD；服务器按这一版报的还是同样的行列（第 14–17 列，QBA），
	// 编辑器要画在这一版的那几列上
	d.Buf.Edit(text.Edit{Start: at, End: at, Text: "Q"})
	probs.SyncProblems(d)
	publish()
	if ds := d.Diagnostics(); len(ds) != 1 || ds[0].Start != at || ds[0].End != at+3 {
		t.Errorf("编辑器里的诊断该按这一版的位置画：%+v（要 %d–%d）", ds, at, at+3)
	}
}

// 设置里换了 Shell，下次用 Manager 时就套上（"重启"按新 shell 的 PATH 找服务器），不用重开 Grove。
func TestLSPShellSetting(t *testing.T) {
	h, lm := newHost(t)
	lm.LSPManager()
	h.set.Shell = "/opt/fish"
	lm.LSPManager()
	if got := lm.lspHub().shell; got != "/opt/fish" {
		t.Errorf("Shell 没套到语言服务器上：%q", got)
	}
}

// lsp.go & wordcomplete.go：LSPRelease / lspSweep 在 lsps.docs 为空时仍彻底释放 ticks / outline / hovers / words / anchors，
// 且 docWords 使用紧凑独立字符串不钉住整篇 d.Buf.String()。
func TestLSPReleaseAndSweep(t *testing.T) {
	alpha := testutil.NewRepo(t, "alpha")
	alpha.Write("big.go", "package p\n\nfunc AlphaSymbol() {}\n"+strings.Repeat("// filler comment line\n", 500))

	h, lm := newHost(t, alpha.Root)
	r := h.repos[0]
	d := h.open(r, "big.go")

	// 12a. docWords 提取的词应来自独立的紧凑 backing string，不指向原始大字符串
	raw := d.Buf.String()
	words := lm.docWords(d)
	if !slices.Contains(words, "AlphaSymbol") {
		t.Fatalf("docWords 未提取 AlphaSymbol：%v", words)
	}
	rawStart := uintptr(unsafe.Pointer(unsafe.StringData(raw)))
	rawEnd := rawStart + uintptr(len(raw))
	for _, w := range words {
		p := uintptr(unsafe.Pointer(unsafe.StringData(w)))
		if p >= rawStart && p < rawEnd {
			t.Fatalf("词 %q 仍指向原始缓冲字符串", w)
		}
	}

	// 12b. 在 lsps.docs 为空的情况下填满各项缓存，关闭标签经 LSPRelease 必须全部释放
	ls := &h.st
	populate := func(doc *docs.Doc) {
		ls.ticks = map[*docs.Doc]*lspTick{doc: {buf: doc.Buf}}
		ls.outline = map[*text.Buffer]*lspOutline{doc.Buf: {}}
		ls.hovers = []lspHoverHit{{key: lspHoverKey{buf: doc.Buf}}}
		ls.hoverWait = map[lspHoverKey]bool{{buf: doc.Buf}: true}
		ls.hoverWant = lspHoverKey{buf: doc.Buf}
		ls.words.docs = map[*docs.Doc]wordList{doc: {ver: doc.Buf.Version(), words: []string{"AlphaSymbol"}}}
		ls.words.offer = &wordOffer{d: doc}
		ls.compl.d, ls.compl.buf = doc, doc.Buf
		ls.sig.d, ls.sig.buf = doc, doc.Buf
		h.problems().SetLint(r.Root, "Go", []problems.Problem{{Root: r.Root, Rel: "big.go", Line: 1, Col: 1, Sev: text.SeverityError, Msg: "x"}})
		h.problems().SyncProblems(doc)
	}
	populate(d)
	h.RemoveDoc(d)
	lm.LSPRelease(d)
	if len(ls.ticks) != 0 || len(ls.outline) != 0 || len(ls.hovers) != 0 || len(ls.hoverWait) != 0 ||
		ls.hoverWant.buf != nil || len(ls.words.docs) != 0 || ls.words.offer != nil ||
		ls.compl.buf != nil || ls.sig.buf != nil {
		t.Fatalf("LSPRelease 未清净缓存：ticks=%d outline=%d hovers=%d words=%d offer=%v compl=%v sig=%v",
			len(ls.ticks), len(ls.outline), len(ls.hovers), len(ls.words.docs), ls.words.offer, ls.compl.buf, ls.sig.buf)
	}

	// 12c. lspSweep 在 len(ls.docs) == 0 时也必须扫掉已关闭标签的 ticks / outline / hovers / words.docs
	orphan := docs.NewFile(r.Root, "big.go")
	orphan.Buf = text.NewBuffer("package p\n")
	ls.docs = nil
	ls.ticks = map[*docs.Doc]*lspTick{orphan: {buf: orphan.Buf}}
	ls.outline = map[*text.Buffer]*lspOutline{orphan.Buf: {}}
	ls.hovers = []lspHoverHit{{key: lspHoverKey{buf: orphan.Buf}}}
	ls.words.docs = map[*docs.Doc]wordList{orphan: {words: []string{"foo"}}}
	ls.words.offer = &wordOffer{d: orphan}
	ls.swept = time.Time{}
	lm.lspSweep()
	if len(ls.ticks) != 0 || len(ls.outline) != 0 || len(ls.hovers) != 0 || len(ls.words.docs) != 0 || ls.words.offer != nil {
		t.Fatalf("lspSweep 在 docs 为空时未清净缓存：ticks=%d outline=%d hovers=%d words=%d offer=%v",
			len(ls.ticks), len(ls.outline), len(ls.hovers), len(ls.words.docs), ls.words.offer)
	}
}

// 压成一行的文件开着时查引用：一行上的上万处只列一条（同一行的合并），不能每一处都把那一行整个拷出来再丢掉。
// 1 MB 的一行上 2 万处是 20 GB，好几秒；该是几毫秒。
func TestLSPTargetsOneLineFile(t *testing.T) {
	const refs = 20000
	line := strings.Repeat("e=e+1;", 170000) // 1 MB
	open := map[string]lsp.Text{"/x/min.js": text.NewBuffer("  " + line + "\nlet tail = e\n").Snapshot()}
	uri := lsp.FileURI("/x/min.js")
	var locs []lsp.Location
	for i := range refs {
		c := 2 + 48*i // 每 8 个语句里的第一个 e
		locs = append(locs, lsp.Location{URI: uri, Range: lsp.Range{Start: lsp.Position{Character: c}, End: lsp.Position{Character: c + 1}}})
	}
	locs = append(locs, lsp.Location{URI: uri, Range: lsp.Range{Start: lsp.Position{Line: 1, Character: 11}, End: lsp.Position{Line: 1, Character: 12}}})
	for _, enc := range []lsp.Encoding{lsp.UTF8, lsp.UTF16} {
		start := testutil.CPUTime(t) // 不用墙上时间：机器忙时等核的那段会算进来
		ts := resolveLSPLocations("tsserver", locs, enc, open, lspMaxRefs)
		el := testutil.CPUTime(t) - start
		if len(ts) != 2 {
			t.Fatalf("%s：列出 %d 处，该是两处（一行一处）", enc, len(ts))
		}
		// 一行里留的是第一处；那一行的预览去掉首尾空白、截到 160 字节
		if ts[0].line != 0 || ts[0].col != 2 || len(ts[0].text) > 160 || !strings.HasPrefix(ts[0].text, "e=e+1;e=e+1;") || !strings.HasSuffix(ts[0].text, "…") {
			t.Fatalf("%s：第一处 %d:%d %q", enc, ts[0].line, ts[0].col, ts[0].text)
		}
		if ts[1].line != 1 || ts[1].col != 11 || ts[1].text != "let tail = e" {
			t.Fatalf("%s：第二处 %d:%d %q", enc, ts[1].line, ts[1].col, ts[1].text)
		}
		t.Logf("%s：1 MB 的一行上 %d 处引用 %v", enc, refs, el)
		if budget := testutil.Budget(300 * time.Millisecond); el > budget {
			t.Fatalf("%s：1 MB 的一行上 %d 处引用花了 %v，超过预算 %v", enc, refs, el, budget)
		}
	}
}

// lsp.go & format.go：resolveLSPLocations UTF-8 截断、lspDiagHome 放行 ..env、fish shell 引号转义。
func TestLSPTargetsDiagHomeAndShellQuote(t *testing.T) {
	r0 := testutil.NewRepo(t, "misc")
	longLine := strings.Repeat("中文", 100) + "\n" // 600 字节多字节 UTF-8
	r0.Write("utf8.go", longLine)
	r0.Write("..env", "SECRET=1\n")

	ts := resolveLSPLocations("gopls", []lsp.Location{{
		URI:   lsp.FileURI(filepath.Join(r0.Root, "utf8.go")),
		Range: lsp.Range{Start: lsp.Position{Line: 0, Character: 0}},
	}}, lsp.UTF8, nil, lspMaxTargets)
	if len(ts) != 1 || !utf8.ValidString(ts[0].text) || len(ts[0].text) > 160 || !strings.HasSuffix(ts[0].text, "…") {
		t.Fatalf("resolveLSPLocations UTF-8 截断异常：%q (valid=%v len=%d)", ts[0].text, utf8.ValidString(ts[0].text), len(ts[0].text))
	}

	h, lm := newHost(t, r0.Root)
	r := h.repos[0]
	envAbs := filepath.Join(r.Root, "..env")
	root, rel, ok := lm.lspDiagHome(lsp.Diagnostics{Root: r.Root, Path: envAbs}, envAbs)
	if !ok || root != r.Root || rel != "..env" {
		t.Fatalf("lspDiagHome 误拒 ..env：root=%q rel=%q ok=%v", root, rel, ok)
	}

	// fish shell 格式化命令应对 \ 和 ' 做 fish 风格转义
	h.set.Shell = "/opt/homebrew/bin/fish"
	d := docs.NewFile(r.Root, `evil\';echo pwned;'.go`)
	d.Buf = text.NewBuffer("package a\n")
	h.set.Formatters = map[string]string{"纯文本": "fmt-tool {file}"}
	cmd, why := lm.formatCommand(d)
	if why != "" {
		t.Fatalf("formatCommand 失败：%q", why)
	}
	if !strings.Contains(cmd, `\\\'`) {
		t.Fatalf("fish shell 未转义反斜杠与单引号：%s", cmd)
	}
}

// 服务器状态里的错误：不带 lsp 包的 "lsp: " 前缀和中文原文，按种类过 i18n；一起来就退出的那行 stderr 原样接在后面。
func TestLSPStatusErrText(t *testing.T) {
	exit := errors.New("exit status 1")
	cases := []struct {
		err    error
		zh, en string
	}{
		{&lsp.EarlyExitError{Line: "zzls: bad flag", Err: exit}, "一启动就退出了（exit status 1）：zzls: bad flag", "Exited right after starting (exit status 1): zzls: bad flag"},
		{&lsp.EarlyExitError{Err: exit}, "一启动就退出了（exit status 1）", "Exited right after starting (exit status 1)"},
		{fmt.Errorf("%w：%v", lsp.ErrCrashed, exit), "意外退出：exit status 1", "Quit unexpectedly: exit status 1"},
		{fmt.Errorf("%w：%v", lsp.ErrInitFailed, errors.New("timeout")), "初始化失败：timeout", "Initialization failed: timeout"},
		{errors.New("exec: not found"), "exec: not found", "exec: not found"},
	}
	t.Cleanup(func() { i18n.Set("") })
	for _, c := range cases {
		i18n.Set("")
		if got := lspStatusErr(c.err); got != c.zh {
			t.Errorf("%v：%q，要 %q", c.err, got, c.zh)
		}
		i18n.Set("en")
		if got := lspStatusErr(c.err); got != c.en {
			t.Errorf("英文 %v：%q，要 %q", c.err, got, c.en)
		}
	}
}

// 请求出错时提示里写什么：英文界面里不出现 lsp 包的中文原文和 "lsp: " 前缀，服务器说的那句原样留着。
func TestLSPErrText(t *testing.T) {
	t.Cleanup(func() { i18n.Set("") })
	i18n.Set("en")
	for _, c := range []struct {
		err  error
		want string
	}{
		{context.DeadlineExceeded, "the language server didn’t reply in time"},
		{lsp.ErrNotReady, "the language server stopped or is restarting"},
		{lsp.ErrClosed, "the language server stopped or is restarting"},
		{fmt.Errorf("%w：%s", lsp.ErrEditVersion, "/r/a.go"), "the file changed while waiting for the language server"},
		{&lsp.Error{Code: lsp.CodeInternalError, Message: "no identifier found"}, "no identifier found"},
	} {
		if got := lspErrText(c.err); got != c.want {
			t.Errorf("%v：%q，要 %q", c.err, got, c.want)
		}
	}
}

// 找不到过的服务器后来起来了：之后空闲关掉写“空闲”，不再写“找不到”和安装命令（以前标记一直留着）。
func TestLSPMissingForgotten(t *testing.T) {
	_, lm := newHost(t)
	state := func() lsp.State {
		for _, in := range lm.LSPServers() {
			if in.Name == langserver.Gopls {
				return in.State
			}
		}
		return -1
	}
	lm.lspChanged(lsp.Status{Name: langserver.Gopls, State: lsp.Missing})
	if got := state(); got != lsp.Missing {
		t.Fatalf("找不到时是 %v", got)
	}
	lm.lspChanged(lsp.Status{Name: langserver.Gopls, State: lsp.Ready})
	if got := state(); got != lsp.Idle {
		t.Errorf("起来过、关掉以后是 %v，该是空闲", got)
	}
}

// TestLSPUnopenedFiles：没打开的文件，服务器按磁盘上的内容给位置，跳过去、改的是编辑器里的文字（没有 BOM，换行都是 \n）：
// 只有一个 \r 的也是换行；第一行的列里多数服务器算着 BOM，tsserver 不算。
func TestLSPUnopenedFiles(t *testing.T) {
	r0 := testutil.NewRepo(t, "odd")
	disk := map[string]string{
		"bom.go": "\xef\xbb\xbfpackage p; func Foo() {}\nfunc Bar() {}\n",
		"cr.go":  "package p\r\rfunc Foo() {}\rfunc Bar() {}\r",
	}
	for name, s := range disk {
		r0.Write(name, s)
	}
	_, lm := newHost(t, r0.Root)
	for _, c := range []struct {
		server  string
		enc     lsp.Encoding
		file    string
		line    int
		col     int // 服务器给的
		at      int // 编辑器里那一行的第几个字节
		preview string
	}{
		{"gopls", lsp.UTF16, "bom.go", 0, 17, 16, "package p; func Foo() {}"},
		{"ty", lsp.UTF8, "bom.go", 0, 19, 16, "package p; func Foo() {}"},
		{"typescript-language-server", lsp.UTF16, "bom.go", 0, 16, 16, "package p; func Foo() {}"},
		{"gopls", lsp.UTF16, "bom.go", 1, 5, 5, "func Bar() {}"},
		{"clangd", lsp.UTF8, "cr.go", 3, 5, 5, "func Bar() {}"},
	} {
		t.Run(fmt.Sprintf("%s/%s:%d", c.server, c.file, c.line), func(t *testing.T) {
			uri := lsp.FileURI(filepath.Join(r0.Root, c.file))
			rg := lsp.Range{Start: lsp.Position{Line: c.line, Character: c.col}, End: lsp.Position{Line: c.line, Character: c.col + 3}}
			ts := resolveLSPLocations(c.server, []lsp.Location{{URI: uri, Range: rg}}, c.enc, nil, lspMaxTargets)
			if len(ts) != 1 || ts[0].line != c.line || ts[0].col != c.at || ts[0].text != c.preview {
				t.Errorf("位置 %+v，要第 %d 行第 %d 字节 %q", ts, c.line, c.at, c.preview)
			}
			path, _ := uri.Path()
			fs, err := lm.planEdit(lsp.WorkspaceEdit{Server: c.server, Encoding: c.enc, Files: []lsp.FileEdit{{URI: uri, Path: path, Positions: []lsp.TextEdit{{Range: rg, NewText: "X"}}}}})
			if err != nil {
				t.Fatal(err)
			}
			old, nw := fs[0].texts()
			name := c.preview[c.at : c.at+3]
			if want := strings.Replace(old, name, "X", 1); nw != want || string(fs[0].output()) != strings.Replace(disk[c.file], name, "X", 1) {
				t.Errorf("改成了 %q，要 %q", nw, want)
			}
		})
	}
}

// 说明卡第一行的声明：各家服务器把名字和类型分开给，合起来照那种语言的写法。
func TestCompletionDecl(t *testing.T) {
	for _, c := range []struct {
		name, label, lang string
		in                CompletionInfo
		want              string
	}{
		{"gopls 的函数", "Serve", "Go", CompletionInfo{Detail: "func(ctx context.Context) error"}, "func Serve(ctx context.Context) error"},
		{"gopls 的字段", "Timeout", "Go", CompletionInfo{Detail: "time.Duration"}, "Timeout time.Duration"},
		{"gopls 的类型", "Server", "Go", CompletionInfo{Detail: "struct{...}", Kind: lsp.CompletionStruct}, "type Server struct{...}"},
		{"没有类型", "context", "Go", CompletionInfo{}, "context"},
		{"tsserver：类型里带着名字", "useState", "TypeScript", CompletionInfo{Detail: "(alias) function useState<S>(): S"}, "(alias) function useState<S>(): S"},
		{"tsserver 的类型", "size", "TypeScript", CompletionInfo{Detail: "number"}, "size: number"},
		{"rust-analyzer 的函数", "push(…)", "Rust", CompletionInfo{Detail: "fn(&mut self, T)"}, "fn push(&mut self, T)"},
		{"rust-analyzer：要加的 use 不是参数", "HashMap", "Rust", CompletionInfo{LabelDetail: "(use std::collections::HashMap)"}, "HashMap"},
		{"clangd：名字前有空格，参数在后面", " push_back", "C++", CompletionInfo{Detail: "void", LabelDetail: "(const T &x)"}, "void push_back(const T &x)"},
		{"别的名字的一截不算带着名字", "Dur", "Go", CompletionInfo{Detail: "time.Duration"}, "Dur time.Duration"},
	} {
		if got := c.in.Decl(c.label, c.lang); got != c.want {
			t.Errorf("%s：%q，应为 %q", c.name, got, c.want)
		}
	}
}
