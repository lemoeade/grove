package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// declText：参数折行的声明连着取、去掉末尾的 {、去掉共同缩进；上面紧挨着的行注释、块注释、跳过注解；
// 隔了空行的注释不算；Python 取声明后面的文档字符串。
func TestDeclText(t *testing.T) {
	for _, c := range []struct {
		name, src, ext string
		line           int
		code, doc      string
	}{
		{"行注释", "package x\n\n// Sum 加起来。\n// 第二行。\nfunc Sum(a int) int {\n", ".go", 4,
			"func Sum(a int) int", "Sum 加起来。\n第二行。"},
		{"参数折行", "\t// Join 拼。\n\tfunc Join(a string,\n\t\tb string) string {\n\t\treturn a\n", ".go", 1,
			"func Join(a string,\n\tb string) string", "Join 拼。"},
		{"块注释和注解", "/**\n * 这是文档。\n * 第二行\n */\n@Override\npublic void run() {\n", ".java", 5,
			"public void run()", "这是文档。\n第二行"},
		{"单行块注释", "/* 简短 */\nint f(void);\n", ".c", 1, "int f(void);", "简短"},
		{"一行写完的函数体", "func A() int { return 1 }\n", ".go", 0, "func A() int", ""},
		{"参数里的大括号", "func F(x struct{ a int }) {\n", ".go", 0, "func F(x struct{ a int })", ""},
		{"隔空行", "// 别的注释\n\nfunc g() {}\n", ".go", 2, "func g()", ""},
		{"Python 文档字符串", "def area(w,\n         h):\n    \"\"\"算面积。\n\n    w、h 是边长。\n    \"\"\"\n", ".py", 0,
			"def area(w,\n         h):", "算面积。\n\nw、h 是边长。"},
		{"Python 单行文档字符串", "# 不是这个\ndef f():\n    '''一行。'''\n", ".py", 1, "def f():", "一行。"},
		{"Python 没有文档字符串用注释", "# 上面的注释\ndef f():\n    pass\n", ".py", 1, "def f():", "上面的注释"},
		{"Rust 属性", "/// 文档\n#[inline]\npub fn f() {\n", ".rs", 2, "pub fn f()", "文档"},
	} {
		code, doc := declText(strings.Split(c.src, "\n"), c.line, c.ext)
		if code != c.code || doc != c.doc {
			t.Errorf("%s：\n%q %q\n应为\n%q %q", c.name, code, doc, c.code, c.doc)
		}
	}
}

// 悬停提示（三个仓库）：同文件的、别的仓库的都给声明、注释和位置；`util.Parse` 按限定词挑；
// 同名的有几处写"还有几处"；停在声明本身、找不到的不给；没存的改动也算；设置关了不给。
func TestHoverAt(t *testing.T) {
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\thelper()\n\tutil.Parse()\n\tCombine(1, \"x\")\n\tShared()\n\tnowhere()\n}\n\n"+
		"/* helper 帮忙。 */\nfunc helper() {}\n")
	alpha.Write("util/parse.go", "package util\n\n// Parse 解析 util 的。\nfunc Parse() {}\n")
	alpha.Commit("go")
	beta.Write("other/parse.go", "package other\n\n// Parse 是 other 的。\nfunc Parse() {}\n")
	beta.Write("combine.go", "package beta\n\n// Combine 把两样合起来。\n// 第二行。\nfunc Combine(a int,\n\tb string) error {\n\treturn nil\n}\n")
	beta.Write("shared.go", "package beta\n\nfunc Shared() {}\n")
	beta.Commit("go")
	gamma.Write("shared.go", "package gamma\n\nfunc Shared() {}\n")
	gamma.Commit("go")
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	d := a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	wait("读好", func() bool { return d.Buf != nil && !d.Loading })
	at := func(line, col int) int { return d.Buf.Offset(text.Pos{Line: line, Col: col}) }

	// 第一次悬停时索引还没建：先不给，建好了再停就有
	var h *Hover
	wait("建索引", func() bool { h = a.LSP().HoverAt(d, at(5, 3)); return h != nil && !a.LSP().defPending() })

	if h.Code != "func Combine(a int,\n\tb string) error" || h.Doc != "Combine 把两样合起来。\n第二行。" ||
		h.Loc != "beta/combine.go:5" || h.More != 0 {
		t.Errorf("Combine：%+v", h)
	}
	if s, e := h.Start, h.End; d.Buf.Slice(s, e) != "Combine" {
		t.Errorf("范围：%q", d.Buf.Slice(s, e))
	}
	if h := a.LSP().HoverAt(d, at(3, 1)); h == nil || h.Code != "func helper()" || h.Doc != "helper 帮忙。" || h.Loc != "alpha/main.go:12" {
		t.Errorf("helper：%+v", h)
	}
	if h := a.LSP().HoverAt(d, at(4, 8)); h == nil || h.Loc != "alpha/util/parse.go:4" || h.Doc != "Parse 解析 util 的。" {
		t.Errorf("util.Parse：%+v", h)
	}
	if h := a.LSP().HoverAt(d, at(6, 2)); h == nil || h.More != 1 || !slices.Contains([]string{"beta/shared.go:3", "gamma/shared.go:3"}, h.Loc) {
		t.Errorf("Shared：%+v", h)
	}
	if h := a.LSP().HoverAt(d, at(11, 7)); h != nil {
		t.Errorf("在声明上不该给：%+v", h)
	}
	if h := a.LSP().HoverAt(d, at(7, 3)); h != nil {
		t.Errorf("找不到的不该给：%+v", h)
	}
	if h := a.LSP().HoverAt(d, at(2, 0)); h != nil {
		t.Errorf("关键字 func 不该给：%+v", h)
	}

	// 点位置打开那一处
	h = a.LSP().HoverAt(d, at(5, 3))
	a.LSP().OpenHoverSite(h)
	if c := a.Ed().CurrentDoc(); c.Root != beta.Root || c.Rel != "combine.go" {
		t.Fatalf("打开了 %s/%s", c.Root, c.Rel)
	}
	if a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true) != d {
		t.Fatal("回 main.go 开了新标签")
	}

	// 没存的改动也算（开着的文件读缓冲区）
	d.Buf.Edit(text.Edit{Start: d.Buf.Len(), End: d.Buf.Len(), Text: "\n// nowhere 新加的。\nfunc nowhere(x int) {\n}\n"})
	if h := a.LSP().HoverAt(d, at(7, 3)); h == nil || h.Code != "func nowhere(x int)" || h.Doc != "nowhere 新加的。" {
		t.Errorf("没存的 nowhere：%+v", h)
	}

	a.W.Shared.Settings.NoHoverDef = true
	if h := a.LSP().HoverAt(d, at(5, 3)); h != nil {
		t.Errorf("设置关了还给：%+v", h)
	}
}

// 索引很大、声明在一个快 1 MiB 的文件末尾：悬停按名字查、只读声明附近那段、同一版文件不再读盘，
// 一千次也很快；文件改了重读。
func TestHoverBigIndex(t *testing.T) {
	alpha, beta, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\tDeep()\n}\n")
	alpha.Commit("go")
	var big strings.Builder
	big.WriteString("package beta\n\n")
	for i := 0; big.Len() < 900<<10; i++ {
		fmt.Fprintf(&big, "// 填充 %d：只是注释，没有符号。\n", i)
	}
	big.WriteString("\n// Deep 在文件最后。\nfunc Deep() {}\n")
	beta.Write("big.go", big.String())
	beta.Commit("go")
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	d := a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	wait("读好", func() bool { return d.Buf != nil && !d.Loading })
	off := d.Buf.Offset(text.Pos{Line: 3, Col: 2})
	wait("建索引", func() bool { h := a.LSP().HoverAt(d, off); return h != nil && !a.LSP().defPending() })

	// 再塞进 4000 个文件 × 50 个符号
	ix := &a.Ws.lsps.syms
	r := a.Ws.Repos[2]
	for i := range 4000 {
		syms := make([]symEntry, 50)
		for j := range syms {
			syms[j] = symEntry{Name: fmt.Sprintf("sym%d_%d", i, j), Kind: uint8(outline.Func), Line: int32(j)}
		}
		abs := filepath.Join(r.Root, fmt.Sprintf("fake/f%d.go", i))
		ix.files[abs] = &symFile{r: r, rel: fmt.Sprintf("fake/f%d.go", i), syms: syms}
		ix.count += len(syms)
	}
	ix.byName = nil

	// 第一次重建按名字的表（二十万个符号），不算在下面一千次里
	if h := a.LSP().HoverAt(d, off); h == nil || h.Code != "func Deep()" {
		t.Fatalf("Deep：%+v", h)
	}
	// 量进程用掉的 CPU 时间（testutil.CPUTime）：CI 的机器忙时墙上时间慢三倍多，量不出新旧之分
	start, cpu := time.Now(), testutil.CPUTime(t)
	for range 1000 {
		h := a.LSP().HoverAt(d, off)
		if h == nil || h.Code != "func Deep()" || h.Doc != "Deep 在文件最后。" || !strings.HasPrefix(h.Loc, "beta/big.go:") {
			t.Fatalf("Deep：%+v", h)
		}
	}
	if el := testutil.CPUTime(t) - cpu; el > testutil.Budget(300*time.Millisecond) { // 按名字查、读盘有缓存是几十毫秒，比一遍整个索引、每次读整个文件要一秒多
		t.Errorf("悬停 1000 次用了 %v CPU（墙上 %v）", el, time.Since(start))
	}

	// 文件改了（大小变了）：重读，给新的注释
	beta.Write("big.go", strings.Replace(big.String(), "// Deep 在文件最后。", "// Deep 改过了，还在最后。", 1))
	if h := a.LSP().HoverAt(d, off); h == nil || h.Doc != "Deep 改过了，还在最后。" {
		t.Errorf("改了以后：%+v", h)
	}
}

// 查找引用（三个仓库）：整词、区分大小写、只搜同一种语言的文件，所有仓库的都在结果里；搜索页打开。
func TestFindReferences(t *testing.T) {
	alpha, beta, gamma, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc main() {\n\thelper()\n}\n\nfunc helper() {}\n")
	alpha.Commit("go")
	beta.Write("use.go", "package beta\n\nvar _ = helper\nvar _ = helperX\nvar _ = Helper\n")
	beta.Write("notes.md", "helper 在文档里\n")
	beta.Commit("go")
	gamma.Write("web/app.ts", "helper()\n")
	gamma.Write("web/lib.tsx", "export const helper = 1\n")
	gamma.Commit("ts")
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	d := a.Ed().OpenFile(a.Ws.Repos[0], "main.go", true)
	wait("读好", func() bool { return d.Buf != nil && !d.Loading })

	a.LSP().FindReferences(d, d.Buf.Offset(text.Pos{Line: 3, Col: 2}))
	q := a.Ws.Search.Query
	if q.Text != "helper" || !q.WholeWord || !q.CaseSensitive || q.Include != "*.go" || a.W.Lay.SidebarMode != "search" {
		t.Fatalf("查询：%+v，侧栏 %q", q, a.W.Lay.SidebarMode)
	}
	wait("搜索", func() bool { return a.Ws.Search.Done && !a.Ws.Search.Running })
	var got []string
	for _, m := range a.Ws.Search.Res.Matches {
		got = append(got, m.Repo+"/"+m.Path)
	}
	if !slices.Equal(got, []string{"alpha/main.go", "alpha/main.go", "beta/use.go"}) {
		t.Errorf("结果：%q", got)
	}

	// TypeScript：js 那一家的扩展名都搜
	ts := a.Ed().OpenFile(a.RepoFor(gamma.Root), "web/app.ts", true)
	wait("读好 app.ts", func() bool { return ts.Buf != nil && !ts.Loading })
	a.Exec("editor.findReferences")
	if !strings.Contains(a.Ws.Search.Query.Include, "*.tsx") {
		t.Errorf("ts 的包含：%q", a.Ws.Search.Query.Include)
	}
	wait("搜索", func() bool { return a.Ws.Search.Done && !a.Ws.Search.Running })
	if n := len(a.Ws.Search.Res.Matches); n != 2 {
		t.Errorf("ts 应找到 2 处，%d", n)
	}

	// 不在名字上
	ts.Select(ts.Buf.Len(), ts.Buf.Len())
	a.LSP().FindReferences(ts, ts.Buf.Len())
	if a.Ws.Toast == "" {
		t.Error("不在名字上该提示")
	}
	if referenceGlobs("Makefile") != "" || referenceGlobs("a.rs") != "*.rs" {
		t.Errorf("包含：%q %q", referenceGlobs("Makefile"), referenceGlobs("a.rs"))
	}
	// 点文件（.zshrc、.env）也算没有扩展名：不限，不是只搜 *.zshrc；.eslintrc.js 是 JS
	for name, want := range map[string]string{".zshrc": "", "dir/.env": "", ".eslintrc.js": "*.js,*.jsx"} {
		if got := referenceGlobs(name); !strings.HasPrefix(got, want) || want == "" && got != "" {
			t.Errorf("%s 的包含：%q", name, got)
		}
	}
}
