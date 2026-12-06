package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// BenchmarkPaletteFileItems50k 量 3 个仓库共 50,000 个文件在 ⌘P 敲 "sub/handler" 时 fileItems 的开销。
func BenchmarkPaletteFileItems50k(b *testing.B) {
	a, err := New("", "")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(a.Close)

	dirs := []string{"pkg", "internal", "cmd", "sub", "api", "core", "web", "svc"}
	files := []string{"handler", "service", "model", "controller", "util", "router"}
	exts := []string{".go", ".ts", ".py"}
	counts := []int{16667, 16667, 16666}
	names := []string{"alpha", "beta", "gamma"}

	for ri, name := range names {
		r := repo.New(filepath.Join("/tmp/bench", name))
		r.Name = name
		paths := make([]string, counts[ri])
		for i := range counts[ri] {
			d1 := dirs[i%len(dirs)]
			d2 := "sub" + strconv.Itoa((i/len(dirs))%20)
			fn := files[(i/160)%len(files)] + "_" + strconv.Itoa(i) + exts[i%len(exts)]
			paths[i] = d1 + "/" + d2 + "/" + fn
		}
		f := FilesOf(r)
		f.Paths = paths
		f.Loaded = true
		f.Count = len(paths)
		a.Ws.Repos = append(a.Ws.Repos, r)
	}
	// 放 10 个最近打开的文件，顺带覆盖 recentBonus 路径
	for i := range 10 {
		r := a.Ws.Repos[i%3]
		a.W.Shared.Recent = append(a.W.Shared.Recent, filepath.Join(r.Root, filepath.FromSlash(FilesOf(r).Paths[i*137])))
	}

	b.ReportAllocs()
	b.ResetTimer()
	sink := 0
	for range b.N {
		items, _ := a.Palette().fileItems("sub/handler", docs.Jump{}, false)
		sink += len(items)
	}
	if sink == 0 {
		b.Fatal("应有匹配项")
	}
}

// BenchmarkWordComplete256K_5kSym 量 256 KB 当前文件 + 2,000 个已索引 symFile（40,000 个符号）在敲 "han" 时 wordItems 的开销。
func BenchmarkWordComplete256K_5kSym(b *testing.B) {
	a, err := New("", "")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(a.Close)

	r := repo.New(filepath.Join("/tmp/bench", "alpha"))
	r.Name = "alpha"
	a.Ws.Repos = append(a.Ws.Repos, r)

	// 构造 ~256 KB 的 Go 源码：包含大量普通标识符和少量 "han*" 词，确保扫满 ±128 KB 窗口后继续扫符号索引
	var src strings.Builder
	src.Grow(270 << 10)
	src.WriteString("package main\n\n")
	for i := range 2200 {
		fmt.Fprintf(&src, "func processRecord_%04d(ctx Context, payload Payload_%04d, config ServiceConfig) (Result_%04d, error) {\n", i, i%64, i%64)
		if i%40 == 0 {
			fmt.Fprintf(&src, "\tvalue := handlePacket_%02d(ctx, payload.Header, config.Timeout)\n", i/40)
		} else {
			fmt.Fprintf(&src, "\tvalue := computeMetric_%03d(ctx, payload.Header, config.Timeout)\n", i%200)
		}
		src.WriteString("\treturn Result_0000{Status: value}, nil\n}\n")
	}
	d := docs.NewFile(r.Root, "main.go")
	d.Buf = text.NewBuffer(src.String())
	d.SetLang("Go")
	d.Outline()

	// 放 2,000 个 symFile × 20 个符号 = 40,000 个符号（含 .go / .ts / .py，覆盖跨语言过滤和符号匹配）
	ix := &a.Ws.lsps.syms
	ix.files = make(map[string]*symFile, 2000)
	exts := []string{".go", ".go", ".ts", ".py"}
	for i := range 2000 {
		ext := exts[i%len(exts)]
		rel := fmt.Sprintf("pkg/mod%02d/file%04d%s", i%32, i, ext)
		abs := filepath.Join(r.Root, filepath.FromSlash(rel))
		syms := make([]symEntry, 20)
		for j := range 20 {
			var name string
			switch {
			case j == 0 && i%10 == 0:
				name = fmt.Sprintf("HandleEvent_%04d", i)
			case j == 1 && i%15 == 0:
				name = fmt.Sprintf("exchangeChannel_%04d", i) // 非前缀但子序列匹配 "han"
			default:
				name = fmt.Sprintf("serviceMethod_%04d_%02d", i, j)
			}
			syms[j] = symEntry{Name: name, Detail: "func()", Kind: uint8(outline.Func), Line: int32(j * 4)}
		}
		ix.files[abs] = &symFile{r: r, rel: rel, lang: langFamily(rel), syms: syms}
		ix.count += len(syms)
	}

	mid := d.Buf.Len() / 2
	req := text.CompletionRequest{Offset: mid, Prefix: "han", Version: d.Buf.Version()}

	b.ReportAllocs()
	b.ResetTimer()
	sink := 0
	for range b.N {
		items := a.LSP().wordItems(d, req)
		sink += len(items)
	}
	if sink == 0 {
		b.Fatal("应有补全项")
	}
}

// BenchmarkSymIndex500Files 量 500 个真实 Go/JS/Python 文件的全量建索引、单目录脏刷新和工作区符号查询开销。
func BenchmarkSymIndex500Files(b *testing.B) {
	dir := b.TempDir()
	const totalFiles = 500
	paths := make([]string, 0, totalFiles)
	for i := range totalFiles {
		sub := fmt.Sprintf("dir%02d", i%20)
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			b.Fatal(err)
		}
		var rel, body string
		switch i % 3 {
		case 0:
			rel = fmt.Sprintf("%s/mod_%03d.go", sub, i)
			var sb strings.Builder
			fmt.Fprintf(&sb, "package %s\n\ntype Service_%03d struct {\n\tID int\n}\n\n", sub, i)
			for j := range 18 {
				fmt.Fprintf(&sb, "func (s *Service_%03d) HandleReq_%02d(x int) int {\n\treturn x + %d\n}\n\n", i, j, j)
			}
			fmt.Fprintf(&sb, "func BuildHelper_%03d() int { return %d }\n", i, i)
			body = sb.String()
		case 1:
			rel = fmt.Sprintf("%s/comp_%03d.ts", sub, i)
			var sb strings.Builder
			fmt.Fprintf(&sb, "export class Controller_%03d {\n", i)
			for j := range 15 {
				fmt.Fprintf(&sb, "  handleAction_%02d(arg: number) {\n    return arg + %d;\n  }\n", j, j)
			}
			sb.WriteString("}\n")
			fmt.Fprintf(&sb, "export function createHandler_%03d(x: number) { return x; }\n", i)
			body = sb.String()
		default:
			rel = fmt.Sprintf("%s/worker_%03d.py", sub, i)
			var sb strings.Builder
			fmt.Fprintf(&sb, "class Worker_%03d:\n", i)
			for j := range 15 {
				fmt.Fprintf(&sb, "    def handle_task_%02d(self, val):\n        return val + %d\n\n", j, j)
			}
			fmt.Fprintf(&sb, "def run_batch_%03d(items):\n    return len(items)\n", i)
			body = sb.String()
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte(body), 0o644); err != nil {
			b.Fatal(err)
		}
		paths = append(paths, rel)
	}

	makeApp := func(b *testing.B) (*App, testutil.Queue, *Repo) {
		b.Helper()
		a, err := New("", "")
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(a.Close)
		q := testutil.NewQueue()
		a.W.Update = q.Post
		r := repo.New(dir)
		r.Name = "benchrepo"
		r.Plain = true
		f := FilesOf(r)
		f.Paths = paths
		f.Loaded = true
		f.Count = len(paths)
		a.Ws.Repos = append(a.Ws.Repos, r)
		return a, q, r
	}
	drainIndex := func(a *App, q testutil.Queue) {
		ix := &a.Ws.lsps.syms
		for ix.building {
			q.Drain()
			if ix.building {
				time.Sleep(100 * time.Microsecond)
			}
		}
	}

	b.Run("FromScratch", func(b *testing.B) {
		a, q, _ := makeApp(b)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			a.Ws.lsps.syms = symIndex{}
			a.LSP().refreshSymbols()
			drainIndex(a, q)
		}
		if len(a.Ws.lsps.syms.files) != totalFiles {
			b.Fatalf("索引了 %d 个文件，应为 %d", len(a.Ws.lsps.syms.files), totalFiles)
		}
	})

	b.Run("DirtyDir", func(b *testing.B) {
		a, q, r := makeApp(b)
		a.LSP().refreshSymbols()
		drainIndex(a, q)
		target := filepath.Join(dir, filepath.FromSlash(paths[0]))
		baseTime := time.Now().Add(time.Minute)

		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			b.StopTimer()
			ts := baseTime.Add(time.Duration(i+1) * time.Second)
			if err := os.Chtimes(target, ts, ts); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			a.LSP().symFilesChanged(r, []string{"dir00"}, false)
			a.LSP().refreshSymbols()
			drainIndex(a, q)
		}
	})

	b.Run("WorkspaceQuery", func(b *testing.B) {
		a, q, _ := makeApp(b)
		a.LSP().refreshSymbols()
		drainIndex(a, q)
		b.ReportAllocs()
		b.ResetTimer()
		sink := 0
		for range b.N {
			items, _ := a.LSP().workspaceSymbolItems("handle")
			sink += len(items)
		}
		if sink == 0 {
			b.Fatal("应有符号匹配项")
		}
	})
}

// TestPaletteCmpRepoPath 验证 cmpRepoPath 与直接拼接 "r/p" 比较完全一致（含前缀仓库名如 "a" vs "a-b" vs "ab"）。
func TestPaletteCmpRepoPath(t *testing.T) {
	pairs := [][2]string{
		{"a", "z.go"},
		{"a-b", "a.go"},
		{"ab", "a.go"},
		{"alpha", "pkg/a.go"},
		{"alpha", "pkg/b.go"},
		{"a", "a/b.go"},
		{"a/b", "c.go"},
	}
	for _, x := range pairs {
		for _, y := range pairs {
			got := cmpRepoPath(x[0], x[1], y[0], y[1])
			want := strings.Compare(x[0]+"/"+x[1], y[0]+"/"+y[1])
			if (got < 0) != (want < 0) || (got > 0) != (want > 0) || (got == 0) != (want == 0) {
				t.Fatalf("cmpRepoPath(%q,%q vs %q,%q) = %d，应同号于 %d", x[0], x[1], y[0], y[1], got, want)
			}
		}
	}
}

// TestWordCompleteFoldAndScanEquivalence 验证 ASCII 快路径的 hasPrefixFold、subseqFold 与 scanWords 同参考实现完全等价。
func TestWordCompleteFoldAndScanEquivalence(t *testing.T) {
	words := []string{"", "han", "Handler", "exchangeChannel", "$jqueryVar", "_private_1", "İstanbul", "变量Handler", "ÜberCode", "foo123"}
	prefixes := []string{"", "h", "han", "HAN", "cH", "$jq", "_p", "i", "is", "变量", "über", "z"}
	refSubseq := func(w, q string) bool {
		w, q = strings.ToLower(w), strings.ToLower(q)
		for _, c := range q {
			i := strings.IndexRune(w, c)
			if i < 0 {
				return false
			}
			w = w[i+utf8.RuneLen(c):]
		}
		return true
	}
	for _, p := range prefixes {
		low := strings.ToLower(p)
		ascii := isASCIIString(low)
		for _, w := range words {
			wantPref := strings.HasPrefix(strings.ToLower(w), low)
			if got := hasPrefixFold(w, low, ascii); got != wantPref {
				t.Errorf("hasPrefixFold(%q, %q) = %v, want %v", w, p, got, wantPref)
			}
			wantSub := refSubseq(w, p)
			if got := subseqFold(w, low, ascii); got != wantSub {
				t.Errorf("subseqFold(%q, %q) = %v, want %v", w, p, got, wantSub)
			}
		}
	}

	// scanWords 核对：含 $、Unicode 标识符、数字开头、过短/过长词、cutHead/cutTail
	sample := "cut0 $varName 123num foo变量_1 ab _ok " + strings.Repeat("x", wordMaxBytes+1) + " tailCut"
	var got []string
	scanWords(sample, true, true, func(w string, at int) {
		if sample[at:at+len(w)] != w {
			t.Errorf("偏移不对：%q != %q", sample[at:at+len(w)], w)
		}
		got = append(got, w)
	})
	var want []string
	for i := 0; i < len(sample); {
		r, sz := utf8.DecodeRuneInString(sample[i:])
		if !isIdentRune(r) {
			i += sz
			continue
		}
		j, runes := i, 0
		for j < len(sample) {
			rr, s := utf8.DecodeRuneInString(sample[j:])
			if !isIdentRune(rr) {
				break
			}
			j += s
			runes++
		}
		if !(i == 0 || j == len(sample) || runes < wordMinRunes || j-i > wordMaxBytes || unicode.IsDigit(r)) {
			want = append(want, sample[i:j])
		}
		i = j
	}
	if !slices.Equal(got, want) {
		t.Fatalf("scanWords got %q, want %q", got, want)
	}
}

// TestSymIndexBypassBuildAndArenaIsolation 验证 symEntriesFromSyms 与 outline.Build 完全一致，且复用读盘缓冲不串改已索引字符串。
func TestSymIndexBypassBuildAndArenaIsolation(t *testing.T) {
	longSig := strings.Repeat("a", maxSymDetail+40)
	dir := t.TempDir()
	filesData := map[string]string{
		"bom.go": "\xef\xbb\xbfpackage p\n\ntype S struct{}\nfunc (s *S) M(" + longSig + ") {}\nconst (\n\tC1 = 1\n\tC2 = 2\n)\n",
		"mod.py": "class Cls:\n    def meth(self):\n        pass\n\ndef top_fn():\n    pass\n",
		"doc.md": "# H1\n## H2\n### H3\n",
	}
	for rel, content := range filesData {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 另写一个二进制文件，readSymbolsBuf 必须判 gone
	binPath := filepath.Join(dir, "bin.go")
	if err := os.WriteFile(binPath, []byte("package p\x00\x01\x02"), 0o644); err != nil {
		t.Fatal(err)
	}

	var buf []byte
	results := make(map[string]symResult, len(filesData))
	for _, rel := range []string{"bom.go", "mod.py", "doc.md"} {
		abs := filepath.Join(dir, rel)
		res := readSymbolsBuf(symJob{rel: rel, abs: abs}, &buf)
		if res.gone || res.same {
			t.Fatalf("%s 不应 gone/same：%+v", rel, res)
		}
		results[rel] = res
	}
	// 故意用二进制文件内容覆盖 buf，验证之前结果里的字符串没有指向 buf
	binRes := readSymbolsBuf(symJob{rel: "bin.go", abs: binPath}, &buf)
	if !binRes.gone {
		t.Fatalf("二进制文件应判 gone：%+v", binRes)
	}

	for rel, res := range results {
		tree := parseOutline(filepath.Join(dir, rel), rel)
		if tree == nil {
			t.Fatalf("parseOutline(%s) 为 nil", rel)
		}
		if len(res.syms) != len(tree.Flat) {
			t.Fatalf("%s 符号数 %d != %d", rel, len(res.syms), len(tree.Flat))
		}
		for i, f := range tree.Flat {
			got := res.syms[i]
			wantDetail := search.Clip(f.Detail, maxSymDetail)
			if got.Name != f.Name || got.Detail != wantDetail || outline.Kind(got.Kind) != f.Kind || int(got.Line) != f.Line {
				t.Errorf("%s[%d] got %+v, want Name=%q Detail=%q Kind=%v Line=%d", rel, i, got, f.Name, wantDetail, f.Kind, f.Line)
			}
		}
	}
}

// TestSnippetCompletionsMissZeroAlloc 验证没有片段匹配时 snippetCompletions 零分配且不分配 Offer。
func TestSnippetCompletionsMissZeroAlloc(t *testing.T) {
	a, wait := newTestApp(t, "")
	t.Cleanup(a.Close)
	// 先初始化内置片段并等首次后台检查收尾，避免计时内触发后台 checkSnippets
	a.LSP().Snippets()
	wait("片段检查", func() bool { return !a.Ws.lsps.snipBusy })
	a.Ws.lsps.snipCheck = time.Now()
	d := docs.NewFile("/tmp/r", "main.go")
	d.Buf = text.NewBuffer("package main\n\nfunc main() {\n\tzzz\n}\n")
	d.SetLang("Go")
	req := text.CompletionRequest{Offset: d.Buf.Len() - 3, Prefix: "zzz", Version: d.Buf.Version()}
	// 预热一次
	items, offer := a.LSP().snippetCompletions(d, req)
	if len(items) != 0 || offer != nil {
		t.Fatalf("不应匹配片段：%v %v", items, offer)
	}
	allocs := testing.AllocsPerRun(100, func() {
		its, off := a.LSP().snippetCompletions(d, req)
		if len(its) != 0 || off != nil {
			t.Fatal("不应匹配")
		}
	})
	if allocs != 0 {
		t.Errorf("snippetCompletions 未命中时应零分配，实际 %.1f allocs/op", allocs)
	}
}

// TestSearchDocDiskLinesReuse 验证 diskLines 复用缓冲读多个文件时处理 BOM、CRLF、空行、末尾 \r 均正确无串扰。
func TestSearchDocDiskLinesReuse(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("\xef\xbb\xbfone foo\r\ntwo\r\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("alpha\nfoo\r"), 0o644)
	ms := []search.Match{
		{Repo: "r", Root: dir, Path: "a.txt", Line: 0, Col: 4, Len: 3, Span: 3},
		{Repo: "r", Root: dir, Path: "b.txt", Line: 1, Col: 0, Len: 3, Span: 3},
	}
	text, hits := SearchEditorText(search.Result{Matches: ms}, search.Query{Text: "foo"}, "", 0, 1, diskLines(search.Query{Text: "foo"}))
	want := strings.Join([]string{
		"# 2 处，2 个文件 · “foo”",
		"",
		"r/a.txt:",
		"  1: one foo",
		"  2  two",
		"",
		"r/b.txt:",
		"  1  alpha",
		"  2: foo",
	}, "\n")
	if text != want {
		t.Fatalf("输出不符：\n%s\n应为：\n%s", text, want)
	}
	for _, h := range hits {
		for _, m := range h.Marks {
			if got := text[m.Start:m.End]; got != "foo" {
				t.Errorf("标出的不是 foo：%q", got)
			}
		}
	}
}
