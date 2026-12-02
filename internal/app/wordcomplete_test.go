package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// labels 是补全列表里每项的字。
func labels(items []text.Completion) []string {
	out := make([]string, len(items))
	for i, c := range items {
		out[i] = c.Label
	}
	return out
}

// 按词补全（三个仓库）：这个文件里离光标近的在前、大纲里的带种类；开着的同一种语言的文件、
// 符号索引里同一仓库的也给，小字写在哪个文件；别的语言、别的仓库的不给；不给正好是前缀的；
// 打完一个整词时列表里拿掉它（回车好换行）；设置关了敲字不给、⌃Space 照样给；Markdown 只在 ⌃Space 时给。
func TestWordCompletion(t *testing.T) {
	alpha, beta, _, ws := testutil.ThreeRepos(t)
	alpha.Write("main.go", "package main\n\nfunc computeTotal() int { return 0 }\n\nfunc main() {\n\tvar counter int\n\tco\n}\n")
	alpha.Write("other.go", "package main\n\nvar colorTable = 1\n")
	alpha.Write("tool.py", "collections_py = 1\n")
	alpha.Write("lib/lib.go", "package lib\n\nfunc CopyAll() {}\n")
	alpha.Commit("go")
	beta.Write("x.go", "package beta\n\nfunc CommonBeta() {}\n")
	beta.Commit("go")
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	a.Palette().OpenPalette("#")
	wait("建索引", func() bool {
		a.Palette().UpdatePalette()
		return FilesOf(a.Ws.Repos[1]).Loaded && a.Ws.lsps.syms.files != nil && !a.LSP().defPending() && len(a.Ws.lsps.syms.files) >= 4
	})
	a.Palette().ClosePalette()
	for _, rel := range []string{"other.go", "tool.py"} {
		o := a.Ed().OpenFile(r, rel, true)
		wait("读好 "+rel, func() bool { return o.Buf != nil && !o.Loading })
	}
	d := a.Ed().OpenFile(r, "main.go", true)
	wait("读好", func() bool { return d.Buf != nil && !d.Loading })
	d.Outline() // 界面画第一帧时解析过；补全只看上次解析的，不自己解析
	off := d.Buf.Offset(text.Pos{Line: 6, Col: 3})
	d.Select(off, off)
	req := func(prefix string, explicit bool) text.CompletionRequest {
		return text.CompletionRequest{Offset: d.Caret(), Prefix: prefix, Version: d.Buf.Version(), Explicit: explicit}
	}

	items := a.LSP().wordItems(d, req("co", false))
	if got := labels(items); !slices.Equal(got, []string{"counter", "computeTotal", "colorTable", "CopyAll"}) {
		t.Fatalf("co：%q", got)
	}
	if items[1].Kind != text.CompletionFunction || items[2].Detail != "other.go" ||
		items[3].Detail != "lib/lib.go" || items[3].Kind != text.CompletionFunction {
		t.Errorf("种类、小字：%+v", items)
	}
	if got := labels(a.LSP().wordItems(d, req("counter", false))); slices.Contains(got, "counter") {
		t.Errorf("不该给正好是前缀的：%q", got)
	}
	if got := labels(a.LSP().wordItems(d, req("cT", false))); !slices.Contains(got, "computeTotal") || !slices.Contains(got, "colorTable") {
		t.Errorf("cT 按字的顺序匹配：%q", got)
	}

	// 打完 counter：列表里拿掉它
	a.LSP().Complete(d, req("co", false))
	if a.Ws.lsps.words.offer == nil || !slices.Contains(labels(a.Ws.lsps.words.offer.items), "counter") {
		t.Fatal("Complete 没记下给的词")
	}
	d.Buf.Edit(text.Edit{Start: off, End: off, Text: "unter"})
	d.Select(off+5, off+5)
	a.LSP().CompleteTick(d)
	if o := a.Ws.lsps.words.offer; o == nil || slices.Contains(labels(o.items), "counter") || len(o.items) != 3 {
		t.Fatalf("打完 counter 应拿掉它：%+v", o)
	}
	// 换了行，那批作废
	d.Buf.Edit(text.Edit{Start: off + 5, End: off + 5, Text: "\n"})
	d.Select(off+6, off+6)
	if a.LSP().CompleteTick(d); a.Ws.lsps.words.offer != nil {
		t.Error("换了行这批该作废")
	}

	// 设置关了：敲字不给，⌃Space 照样给
	a.W.Shared.Settings.NoWordComplete = true
	if got := a.LSP().wordItems(d, req("co", false)); got != nil {
		t.Errorf("关了还给：%q", labels(got))
	}
	if got := a.LSP().wordItems(d, req("co", true)); len(got) == 0 {
		t.Error("⌃Space 该照样给")
	}
	a.W.Shared.Settings.NoWordComplete = false

	// Markdown：敲字不给，⌃Space 给
	md := a.Ed().OpenFile(r, "notes.md", true)
	wait("读好 notes.md", func() bool { return md.Buf != nil && !md.Loading })
	md.Buf.Edit(text.Edit{Start: md.Buf.Len(), End: md.Buf.Len(), Text: "drafting dr"})
	end := md.Buf.Len()
	md.Select(end, end)
	mreq := text.CompletionRequest{Offset: end, Prefix: "dr", Version: md.Buf.Version()}
	if got := a.LSP().wordItems(md, mreq); got != nil {
		t.Errorf("Markdown 敲字不该给：%q", labels(got))
	}
	mreq.Explicit = true
	if got := labels(a.LSP().wordItems(md, mreq)); !slices.Equal(got, []string{"drafting"}) {
		t.Errorf("Markdown ⌃Space：%q", got)
	}
}

// ⌃Space（没有前缀）时别的开着的文件里词很多：最多给 wordMaxItems 个，扫够了就停，不为用不上的词分配；
// 有前缀时以它开头的照样排在前面，哪怕它在很靠后的地方。
func TestWordCompletionBounded(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	var big strings.Builder
	big.WriteString("package main\n\nvar _ = `\n")
	for i := range 80000 {
		fmt.Fprintf(&big, "w%05d\n", i)
	}
	big.WriteString("zzTop\n`\n")
	os.WriteFile(filepath.Join(root, "big.go"), []byte(big.String()), 0o644)
	os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {\n\t\n}\n"), 0o644)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Current()
	o := a.Ed().OpenFile(r, "big.go", true)
	wait("读好 big.go", func() bool { return o.Buf != nil && !o.Loading })
	d := a.Ed().OpenFile(r, "main.go", true)
	wait("读好 main.go", func() bool { return d.Buf != nil && !d.Loading })
	off := d.Buf.Offset(text.Pos{Line: 3, Col: 1})
	d.Select(off, off)
	req := text.CompletionRequest{Offset: off, Version: d.Buf.Version(), Explicit: true}
	a.LSP().wordItems(d, req) // 先把 big.go 的词记下（docWords 按版本缓存）

	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	items := a.LSP().wordItems(d, req)
	runtime.ReadMemStats(&m1)
	if len(items) != wordMaxItems {
		t.Fatalf("给了 %d 个", len(items))
	}
	if got := m1.TotalAlloc - m0.TotalAlloc; got > 2<<20 {
		t.Errorf("⌃Space 分配了 %d 字节", got)
	}

	end := d.Buf.Offset(text.Pos{Line: 3, Col: 1})
	d.Buf.Edit(text.Edit{Start: end, End: end, Text: "zz"})
	d.Select(end+2, end+2)
	req = text.CompletionRequest{Offset: end + 2, Prefix: "zz", Version: d.Buf.Version(), Explicit: true}
	if got := labels(a.LSP().wordItems(d, req)); len(got) == 0 || got[0] != "zzTop" {
		t.Errorf("zz：%q", got[:min(len(got), 3)])
	}
}

// 在大文件里敲字（每个键都要一次补全）：光标附近的词按远近一个个拿，够了就停，不为窗口里所有不同的词（这里三万多个）
// 建表、按距离排一遍（以前每个键十几毫秒、几 MB）。顺序照旧：离光标近的在前，同一个词按它最近的那处算。
func TestWordCompletionNearBounded(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	var big strings.Builder
	big.WriteString("package main\n\nvar _ = `\n")
	for i := range 40000 {
		fmt.Fprintf(&big, "w%05d ", i)
	}
	big.WriteString("\n`\n")
	os.WriteFile(filepath.Join(root, "big.go"), []byte(big.String()), 0o644)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	d := a.Ed().OpenFile(a.Ws.Current(), "big.go", true)
	wait("读好 big.go", func() bool { return d.Buf != nil && !d.Loading })
	// 在 w20000 后面敲一个 w
	at := strings.Index(d.Buf.String(), "w20000 ") + len("w20000 ")
	d.Buf.Edit(text.Edit{Start: at, End: at, Text: "w "})
	d.Select(at+1, at+1)
	req := text.CompletionRequest{Offset: at + 1, Prefix: "w", Version: d.Buf.Version()}

	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	items := a.LSP().wordItems(d, req)
	runtime.ReadMemStats(&m1)
	if got := m1.TotalAlloc - m0.TotalAlloc; got > 3<<20 {
		t.Errorf("敲一个字的补全分配了 %d 字节", got)
	}
	if got := labels(items); len(got) != wordMaxItems || !slices.Equal(got[:4], []string{"w20001", "w20000", "w20002", "w19999"}) {
		t.Errorf("由近到远：%q…（%d 个）", got[:min(len(got), 4)], len(got))
	}
}
