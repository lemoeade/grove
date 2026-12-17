package lsp_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/testutil"
)

// 补全等请求、增量同步、文件监视、进度，对着假服务器从头到尾走一遍。

var bg = context.Background()

// ready 建 Manager、起一个服务器（r1 是它的根）并等到就绪。
func ready(t *testing.T, cfg lsptest.Config, opts ...opt) (*env, *lsp.Server, *lsptest.Server, string) {
	t.Helper()
	e := setup(t, cfg, opts...)
	r1, _, _ := roots(t)
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	e.state(s, lsp.Ready)
	return e, s, e.nth(1), r1
}

func TestFeatures(t *testing.T) {
	e := setup(t, lsptest.Config{UTF8: true})
	r1, _, _ := roots(t)
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	if f := s.Features(); f.Ready && s.State() != lsp.Ready {
		t.Fatalf("没就绪就有能力：%+v", f)
	}
	e.state(s, lsp.Ready)
	f := s.Features()
	if !f.Ready || f.Encoding != lsp.UTF8 || f.SyncKind != 2 || !f.Completion || !f.CompletionResolve || !f.SignatureHelp ||
		!f.DocumentSymbols || !f.WorkspaceSymbols || !f.References || !f.Definition || !f.Hover ||
		!slices.Equal(f.CompletionTriggers, []string{"."}) || !slices.Equal(f.SignatureTriggers, []string{"(", ","}) ||
		!slices.Equal(f.SignatureRetriggers, []string{")"}) || !f.Rename || !f.PrepareRename || !f.CodeActions || !f.CodeActionResolve ||
		!f.Formatting || !slices.Contains(f.Commands, lsptest.CmdApplyEdit) {
		t.Fatalf("%+v", f)
	}
	e.m.Stop(fakeName)
	e.state(s, lsp.Stopped)
	if f := s.Features(); f.Ready || f.Completion {
		t.Fatalf("停了还有能力：%+v", f)
	}
	// 服务器不声明的能力：Features 里是 false，请求回 ErrUnsupported、不发
	_, s2, fs2, r2 := ready(t, lsptest.Config{Without: []string{"documentSymbolProvider", "signatureHelpProvider", "completionProvider.resolveProvider"},
		Completions: []lsptest.Completion{{Label: "x"}}})
	if f := s2.Features(); f.DocumentSymbols || f.SignatureHelp || f.CompletionResolve || !f.Completion || !f.References {
		t.Fatalf("Without：%+v", f)
	}
	if _, err := s2.DocumentSymbols(bg, lsp.Doc{}); !errors.Is(err, lsp.ErrUnsupported) {
		t.Fatalf("不支持的文档符号：%v", err)
	}
	d := doc("w", "b", filepath.Join(r2, "a.go"), r2, 1, "x")
	s2.Open(d)
	if c, err := s2.Completion(bg, d, 1, lsp.CompletionTrigger{}); err != nil || len(c.Items) != 1 {
		t.Fatalf("%+v %v", c, err)
	} else if _, err := s2.Resolve(bg, c.Items[0]); !errors.Is(err, lsp.ErrUnsupported) {
		t.Fatalf("不支持的 resolve：%v", err)
	}
	if fs2.Count(lsp.MethodDocumentSymbol) != 0 || fs2.Count(lsp.MethodCompletionResolve) != 0 {
		t.Fatal("不支持的不该发")
	}
}

func TestCompletionEndToEnd(t *testing.T) {
	for _, enc := range []lsp.Encoding{lsp.UTF16, lsp.UTF8} {
		t.Run(string(enc), func(t *testing.T) {
			cfg := lsptest.Config{UTF8: enc == lsp.UTF8, Completions: []lsptest.Completion{
				{Label: "Println", Detail: "func(a ...any)", Insert: "Println(${1:a})$0", Snippet: true},
				{Label: "Printf"},
				{Label: "Join", Import: "strings", Doc: "Join concatenates"},
			}}
			_, s, f, r1 := ready(t, cfg)
			p := filepath.Join(r1, "main.go")
			text := "package main\n\nfunc main() {\n\t名前 := 1 // 😀\n\tfmt.Pr\n\tPrimary := 2\n}\n"
			d := doc("w", "buf", p, r1, 3, text)
			s.Open(d)
			off := strings.Index(text, "fmt.Pr") + len("fmt.Pr")
			c, err := s.Completion(bg, d, off, lsp.CompletionTrigger{})
			if err != nil {
				t.Fatal(err)
			}
			if c.Holder != "buf" || c.Version != 3 || c.Encoding != enc || c.Incomplete {
				t.Fatalf("%+v", c)
			}
			labels := []string{}
			for _, it := range c.Items {
				labels = append(labels, it.Label)
			}
			if !slices.Equal(labels, []string{"Println", "Printf", "Primary"}) {
				t.Fatalf("labels %v", labels)
			}
			pl := c.Items[0]
			if pl.Start != off-2 || pl.End != off || pl.ReplaceEnd != off || text[pl.Start:pl.End] != "Pr" ||
				pl.InsertText != "Println(${1:a})$0" || !pl.Snippet || pl.Kind != lsp.CompletionFunction ||
				pl.SortText != "0Println" || pl.Detail != "func(a ...any)" || pl.Documentation.Value != "" {
				t.Fatalf("Println %+v", pl)
			}
			if pr := c.Items[2]; pr.Kind != lsp.CompletionVariable || pr.SortText != "1Primary" || pr.Snippet {
				t.Fatalf("Primary %+v", pr)
			}
			// resolve：补上文档，detail 保留
			r, err := s.Resolve(bg, pl)
			if err != nil {
				t.Fatal(err)
			}
			if r.Documentation != (lsp.MarkupContent{Kind: "markdown", Value: "doc for Println"}) || r.Detail != "func(a ...any)" ||
				r.Start != pl.Start || r.InsertText != pl.InsertText {
				t.Fatalf("resolve %+v", r)
			}

			// 触发字符：前缀为空，全都给；Join 带自动 import
			off2 := strings.Index(text, "fmt.") + len("fmt.")
			text2 := text[:off2] + text[off2+2:]
			d2 := doc("w", "buf", p, r1, 4, text2)
			c, err = s.Completion(bg, d2, off2, lsp.CompletionTrigger{Character: "."})
			if err != nil {
				t.Fatal(err)
			}
			if got, _, _ := f.Text(lsp.FileURI(p)); got != text2 {
				t.Fatal("请求前没同步")
			}
			var join lsp.CompletionItem
			for _, it := range c.Items {
				if it.Label == "Join" {
					join = it
				}
			}
			if join.Start != off2 || join.End != off2 || len(join.AdditionalEdits) != 1 {
				t.Fatalf("Join %+v", join)
			}
			ae := join.AdditionalEdits[0]
			if ae.Start != len("package main\n") || ae.End != ae.Start || ae.NewText != "import \"strings\"\n" {
				t.Fatalf("import %+v", ae)
			}
			r, err = s.Resolve(bg, join)
			if err != nil || r.Documentation.Value != "Join concatenates" || r.Detail != "detail for Join" {
				t.Fatalf("resolve %+v %v", r, err)
			}

			// 没登记的持有者
			if _, err := s.Completion(bg, doc("w", "other", p, r1, 1, text), 1, lsp.CompletionTrigger{}); !errors.Is(err, lsp.ErrNotOpen) {
				t.Fatalf("err %v", err)
			}
		})
	}
}

func TestCompletionIncompleteAndRestart(t *testing.T) {
	e, s, _, r1 := ready(t, lsptest.Config{Incomplete: true, DefaultData: true})
	p := filepath.Join(r1, "a.go")
	text := "package a\n\nvar alpha, alps = 1, 2\nal"
	d := doc("w", "b", p, r1, 1, text)
	s.Open(d)
	c, err := s.Completion(bg, d, len(text), lsp.CompletionTrigger{Incomplete: true})
	if err != nil || !c.Incomplete || len(c.Items) != 2 {
		t.Fatalf("%+v %v", c, err)
	}
	// itemDefaults 里的 data 要带回去（第一项），项自己写了的用自己的（第二项）：假服务器对不上就回错误
	for _, it := range c.Items {
		if r, err := s.Resolve(bg, it); err != nil || r.Documentation.Value != "doc for "+it.Label {
			t.Fatalf("resolve %s：%+v %v", it.Label, r, err)
		}
	}
	// 进程换过了：旧结果不能 resolve
	e.m.Restart(fakeName)
	e.nth(2)
	e.state(s, lsp.Ready)
	if _, err := s.Resolve(bg, c.Items[0]); !errors.Is(err, lsp.ErrNotReady) {
		t.Fatalf("err %v", err)
	}
	// 零值的项也一样
	if _, err := s.Resolve(bg, lsp.CompletionItem{Label: "x"}); !errors.Is(err, lsp.ErrNotReady) {
		t.Fatalf("err %v", err)
	}
}

func TestSignatureHelpEndToEnd(t *testing.T) {
	for _, enc := range []lsp.Encoding{lsp.UTF16, lsp.UTF8} {
		t.Run(string(enc), func(t *testing.T) {
			_, s, _, r1 := ready(t, lsptest.Config{UTF8: enc == lsp.UTF8})
			p := filepath.Join(r1, "main.go")
			text := "package main\n\nfunc helper(名前 string, 😀 int, n int) {}\n\nfunc main() {\n\thelper(\"中\", f(1), \n}\n"
			d := doc("w", "b", p, r1, 7, text)
			s.Open(d)
			off := strings.Index(text, "f(1), ") + len("f(1), ")
			h, err := s.SignatureHelp(bg, d, off, lsp.SignatureTrigger{Character: ","})
			if err != nil {
				t.Fatal(err)
			}
			if h.Holder != "b" || h.Version != 7 || len(h.Signatures) != 1 || h.Active != 0 || h.ActiveParam != 2 {
				t.Fatalf("%+v", h)
			}
			sig := h.Signatures[0]
			want := []string{"名前 string", "😀 int", "n int"}
			if sig.Label != "func helper(名前 string, 😀 int, n int)" || len(sig.Params) != 3 || sig.Documentation.Value != "doc for helper" {
				t.Fatalf("%+v", sig)
			}
			for i, w := range want {
				if pm := sig.Params[i]; pm.Label != w || sig.Label[pm.Start:pm.End] != w || pm.Documentation.Value != "param "+w {
					t.Fatalf("参数 %d %+v", i, pm)
				}
			}
			// 刚打 (：第 0 个
			off = strings.Index(text, "helper(\"") + len("helper(")
			if h, err := s.SignatureHelp(bg, d, off, lsp.SignatureTrigger{Character: "("}); err != nil || h.ActiveParam != 0 {
				t.Fatalf("%+v %v", h, err)
			}
			// 括号外：没有
			if h, err := s.SignatureHelp(bg, d, strings.Index(text, "func main"), lsp.SignatureTrigger{Retrigger: true}); err != nil || h.Signatures != nil || h.ActiveParam != -1 {
				t.Fatalf("%+v %v", h, err)
			}
		})
	}
}

const symSrc = "// 中文注释 😀\npackage p\n\ntype T struct {\n\tA int\n}\n\nfunc (t *T) M() {\n\tprintln(1)\n}\n\nfunc F() {}\n"

func TestDocumentSymbolsEndToEnd(t *testing.T) {
	for _, flat := range []bool{false, true} {
		t.Run(fmt.Sprint("flat=", flat), func(t *testing.T) {
			_, s, _, r1 := ready(t, lsptest.Config{FlatSymbols: flat})
			p := filepath.Join(r1, "p.go")
			d := doc("w", "b", p, r1, 2, symSrc)
			s.Open(d)
			ds, err := s.DocumentSymbols(bg, d)
			if err != nil {
				t.Fatal(err)
			}
			if ds.Holder != "b" || ds.Version != 2 {
				t.Fatalf("%+v", ds)
			}
			var names []string
			var walk func(list []lsp.Symbol, depth int)
			walk = func(list []lsp.Symbol, depth int) {
				for _, sy := range list {
					names = append(names, strings.Repeat(">", depth)+sy.Name)
					if symSrc[sy.SelStart:sy.SelEnd] != sy.Name || sy.Start > sy.SelStart || sy.End < sy.SelEnd {
						t.Fatalf("%s 的范围 %+v", sy.Name, sy)
					}
					walk(sy.Children, depth+1)
				}
			}
			walk(ds.Symbols, 0)
			want := []string{"T", ">M", "F"}
			if flat {
				want = []string{"T", "M", "F"} // 扁平的只按范围嵌套：方法在类型的块外面
			}
			if !slices.Equal(names, want) {
				t.Fatalf("%v", names)
			}
			ty := ds.Symbols[0]
			if ty.Kind != lsp.SymbolStruct || ty.Start != strings.Index(symSrc, "type T") || ty.End != strings.Index(symSrc, "}\n\nfunc (t")+1 {
				t.Fatalf("%+v", ty)
			}
		})
	}
}

func TestWorkspaceSymbolsEndToEnd(t *testing.T) {
	clock := lsptest.NewClock()
	_, s, f, r1 := ready(t, lsptest.Config{}, withClock(clock), withDebounce(200*time.Millisecond))
	pa, pb := filepath.Join(r1, "a.go"), filepath.Join(r1, "b.go")
	s.Open(doc("w", "a", pa, r1, 1, "package main\n\n// 中文 😀\nfunc helperOne() {}\n"))
	s.Open(doc("w", "b", pb, r1, 1, "package main\n"))
	lib := filepath.Join(r1, "lib", "x.go")
	f.Index(lsp.FileURI(lib), "package lib\n\nfunc HelperLib() {}\n")
	// 还在防抖里的改动：请求前先发
	textB := "package main\n\nfunc 中() {}\nfunc helperTwo() {}\n"
	s.Change(doc("w", "b", pb, r1, 2, textB))
	ws, err := s.WorkspaceSymbols(bg, "helper")
	if err != nil {
		t.Fatal(err)
	}
	if ws.Encoding != lsp.UTF16 || len(ws.Symbols) != 3 {
		t.Fatalf("%+v", ws)
	}
	texts := map[string]string{pa: "package main\n\n// 中文 😀\nfunc helperOne() {}\n", pb: textB, lib: "package lib\n\nfunc HelperLib() {}\n"}
	got := map[string]string{}
	for _, sy := range ws.Symbols {
		if !sy.HasRange || sy.URI != lsp.FileURI(sy.Path) || sy.Kind != lsp.SymbolFunction {
			t.Fatalf("%+v", sy)
		}
		tx := lsp.TextOf(texts[sy.Path])
		a, b := lsp.ToOff(tx, sy.Range.Start, ws.Encoding), lsp.ToOff(tx, sy.Range.End, ws.Encoding)
		if tx.Slice(a, b) != sy.Name {
			t.Fatalf("%s 的范围对不上 %q", sy.Name, tx.Slice(a, b))
		}
		got[sy.Name] = sy.Container
	}
	if got["helperOne"] != "main" || got["helperTwo"] != "main" || got["HelperLib"] != "lib" {
		t.Fatalf("%v", got)
	}
}

func TestReferencesEndToEnd(t *testing.T) {
	_, s, _, r1 := ready(t, lsptest.Config{UTF8: true})
	pa, pb := filepath.Join(r1, "a.go"), filepath.Join(r1, "b.go")
	textA := "package main\n\n// 中文\nfunc helper() {}\n"
	textB := "package main\n\nfunc main() {\n\t😀 := helper()\n\thelper2()\n\thelper()\n}\n"
	s.Open(doc("w", "a", pa, r1, 1, textA))
	db := doc("w", "b", pb, r1, 5, textB)
	s.Open(db)
	off := strings.Index(textB, "helper()") + 2
	for _, decl := range []bool{false, true} {
		refs, err := s.References(bg, db, off, decl)
		if err != nil {
			t.Fatal(err)
		}
		if refs.Holder != "b" || refs.Version != 5 || refs.Encoding != lsp.UTF8 {
			t.Fatalf("%+v", refs)
		}
		n := map[string]int{}
		for _, l := range refs.Locations {
			path, _ := l.URI.Path()
			n[filepath.Base(path)]++
			tx := lsp.TextOf(map[string]string{pa: textA, pb: textB}[path])
			if a, b := lsp.ToOff(tx, l.Range.Start, refs.Encoding), lsp.ToOff(tx, l.Range.End, refs.Encoding); tx.Slice(a, b) != "helper" {
				t.Fatalf("%v → %q", l, tx.Slice(a, b))
			}
		}
		wantA := 0
		if decl {
			wantA = 1
		}
		if n["b.go"] != 2 || n["a.go"] != wantA {
			t.Fatalf("includeDeclaration=%v：%v", decl, n)
		}
	}
}

func TestRequestErrors(t *testing.T) {
	e := setup(t, lsptest.Config{})
	r1, _, _ := roots(t)
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	p := filepath.Join(r1, "a.go")
	d := doc("w", "b", p, r1, 1, "package a\n")
	if s.State() != lsp.Ready {
		if _, err := s.DocumentSymbols(bg, d); !errors.Is(err, lsp.ErrNotReady) {
			t.Fatalf("没就绪：%v", err)
		}
	}
	e.state(s, lsp.Ready)
	f := e.nth(1)
	if _, err := s.References(bg, d, 0, true); !errors.Is(err, lsp.ErrNotOpen) {
		t.Fatalf("没登记：%v", err)
	}
	s.Open(d)
	// 服务器回错误
	f.SetFail(lsp.MethodReferences, true)
	var le *lsp.Error
	if _, err := s.References(bg, d, 0, true); !errors.As(err, &le) || le.Code != lsp.CodeInternalError {
		t.Fatalf("err %v", err)
	}
	f.SetFail(lsp.MethodReferences, false)
	if _, err := s.References(bg, d, 0, true); err != nil {
		t.Fatal(err)
	}

	// ctx 已经取消：什么都不发
	ctx, cancel := context.WithCancel(bg)
	cancel()
	if _, err := s.Completion(ctx, d, 1, lsp.CompletionTrigger{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	if _, err := s.WorkspaceSymbols(ctx, "x"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	if _, err := s.Resolve(ctx, lsp.CompletionItem{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	if len(f.RequestIDs(lsp.MethodCompletion)) != 0 || len(f.RequestIDs(lsp.MethodWorkspaceSymbol)) != 0 {
		t.Fatal("取消了的请求发出去了")
	}

	// 等回复时取消：发 $/cancelRequest，id 对得上
	f.SetSlow(lsp.MethodCompletion, 300*time.Millisecond)
	ctx, cancel = context.WithTimeout(bg, 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := s.Completion(ctx, d, 1, lsp.CompletionTrigger{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
	if el := time.Since(start); el > testutil.Budget(200*time.Millisecond) {
		t.Fatalf("取消后等了 %v", el)
	}
	waitFor(t, "$/cancelRequest", 2*time.Second, func() bool { return len(f.Cancelled()) == 1 })
	ids := f.RequestIDs(lsp.MethodCompletion)
	if len(ids) != 1 || f.Cancelled()[0] != ids[0] {
		t.Fatalf("取消的 id %v，请求的 id %v", f.Cancelled(), ids)
	}
}

// ---- 增量同步 ----

func TestIncrementalSync(t *testing.T) {
	alphabets := map[string][]string{
		"ascii": {"a", "b", " ", "\n", "(", ")", "x"},
		"cjk":   {"中", "文", "字", "㸭", "\n", "a", " "},
		"emoji": {"😀", "😃", "👍🏽", "🇨🇳", "\n", "a", "é"},
	}
	for _, enc := range []lsp.Encoding{lsp.UTF16, lsp.UTF8} {
		t.Run(string(enc), func(t *testing.T) {
			_, s, f, r1 := ready(t, lsptest.Config{UTF8: enc == lsp.UTF8})
			rng := rand.New(rand.NewSource(7))
			for name, alpha := range alphabets {
				p := filepath.Join(r1, name+".txt")
				uri := lsp.FileURI(p)
				gen := func(n int) string {
					var b strings.Builder
					for range n {
						b.WriteString(alpha[rng.Intn(len(alpha))])
					}
					return b.String()
				}
				text := gen(200)
				s.Open(doc("w", "h", p, r1, 1, text))
				for v := uint64(2); v < 150; v++ {
					var bounds []int
					for i := range text {
						bounds = append(bounds, i)
					}
					bounds = append(bounds, len(text))
					a := bounds[rng.Intn(len(bounds))]
					b := min(len(text), a+rng.Intn(6))
					for !utfStart(text, b) {
						b++
					}
					text = text[:a] + gen(rng.Intn(4)) + text[b:]
					s.Change(doc("w", "h", p, r1, v, text))
				}
				waitFor(t, name+" 同步完", 2*time.Second, func() bool { got, _, _ := f.Text(uri); return got == text })
			}
			if errs := f.SyncErrors(); len(errs) != 0 {
				t.Fatalf("不合法的范围：%v", errs[:min(len(errs), 5)])
			}
			if ranged, _ := f.Changes(); ranged == 0 {
				t.Fatal("没发带范围的改动")
			}
		})
	}
}

func utfStart(s string, i int) bool { return i >= len(s) || s[i]&0xC0 != 0x80 }

func TestIncrementalFallbacks(t *testing.T) {
	_, s, f, r1 := ready(t, lsptest.Config{})
	p := filepath.Join(r1, "x.go")
	uri := lsp.FileURI(p)
	base := strings.Repeat("line of text 中文\n", 20)
	s.Open(doc("w", "A", p, r1, 1, base))
	waitFor(t, "didOpen", time.Second, func() bool { _, _, ok := f.Text(uri); return ok })

	sync := func(what string, want string) {
		t.Helper()
		waitFor(t, what, time.Second, func() bool { got, _, _ := f.Text(uri); return got == want })
	}
	// 小改动：带范围
	t1 := base + "tail\n"
	s.Change(doc("w", "A", p, r1, 2, t1))
	sync("小改动", t1)
	if r, full := f.Changes(); r != 1 || full != 0 {
		t.Fatalf("ranged %d full %d", r, full)
	}
	// 改掉大半：整份
	t2 := strings.Repeat("其他内容 other\n", 20)
	s.Change(doc("w", "A", p, r1, 3, t2))
	sync("大改动", t2)
	if r, full := f.Changes(); r != 1 || full != 1 {
		t.Fatalf("ranged %d full %d", r, full)
	}
	// 换持有者：整份；换回来也是整份
	s.Open(doc("w", "B", p, r1, 1, t2+"B\n"))
	sync("换成 B", t2+"B\n")
	if _, err := s.Hover(bg, doc("w", "A", p, r1, 4, t2+"A\n"), 0); err != nil {
		t.Fatal(err)
	}
	sync("换回 A", t2+"A\n")
	if r, full := f.Changes(); r != 1 || full != 3 {
		t.Fatalf("ranged %d full %d", r, full)
	}
	if errs := f.SyncErrors(); len(errs) != 0 {
		t.Fatal(errs)
	}
}

func TestFullSyncServer(t *testing.T) {
	_, s, f, r1 := ready(t, lsptest.Config{FullSync: true})
	p := filepath.Join(r1, "x.go")
	text := strings.Repeat("abc\n", 50)
	s.Open(doc("w", "A", p, r1, 1, text))
	for v := uint64(2); v < 6; v++ {
		text += "x"
		s.Change(doc("w", "A", p, r1, v, text))
	}
	waitFor(t, "同步完", time.Second, func() bool { got, _, _ := f.Text(lsp.FileURI(p)); return got == text })
	if r, full := f.Changes(); r != 0 || full == 0 {
		t.Fatalf("全量同步的服务器收到 ranged %d full %d", r, full)
	}
}

// TestNoSyncServer：服务器说不要文档（没写 textDocumentSync，或者 0）时什么都不发；只要打开、关闭（change 是 0）时不发改动。
// 这样的服务器不知道缓冲区里现在的文字，不让它格式化。
func TestNoSyncServer(t *testing.T) {
	for _, c := range []struct {
		without string
		open    int // 收到几次 didOpen、didClose
	}{{"textDocumentSync", 0}, {"textDocumentSync.change", 1}} {
		t.Run(c.without, func(t *testing.T) {
			_, s, f, r1 := ready(t, lsptest.Config{Without: []string{c.without}})
			p := filepath.Join(r1, "x.go")
			s.Open(doc("w", "A", p, r1, 1, "abc\n"))
			s.Change(doc("w", "A", p, r1, 2, "abcd\n"))
			d := doc("w", "A", p, r1, 3, "abcde\n")
			s.Save(d)
			if _, err := s.Hover(bg, d, 0); err != nil {
				t.Fatal(err) // 别的请求照发
			}
			if _, err := s.Formatting(bg, d, lsp.FormatOptions{}); !errors.Is(err, lsp.ErrUnsupported) || s.Features().Formatting {
				t.Fatalf("格式化：%v", err)
			}
			s.Close("A", p)
			if _, err := s.WorkspaceSymbols(bg, "x"); err != nil { // 排在前面那些通知后面
				t.Fatal(err)
			}
			if o, ch, cl := f.Count(lsp.MethodDidOpen), f.Count(lsp.MethodDidChange), f.Count(lsp.MethodDidClose); o != c.open || ch != 0 || cl != c.open {
				t.Fatalf("didOpen %d didChange %d didClose %d，要 %d 0 %d", o, ch, cl, c.open, c.open)
			}
		})
	}
}

// ---- 文件监视 ----

func TestWatchedFiles(t *testing.T) {
	e, s, f, r1 := ready(t, lsptest.Config{Watch: []any{"**/*.go"}})
	_, r2, _ := roots(t)
	waitFor(t, "注册", time.Second, func() bool { return s.Status().Watching == 1 })
	goFile, txt := filepath.Join(r1, "pkg", "new.go"), filepath.Join(r1, "notes.txt")
	sent, reloaded := s.FilesChanged(r1, []lsp.FileChange{
		{Path: goFile, Type: lsp.FileCreated},
		{Path: txt, Type: lsp.FileCreated},
		{Path: filepath.Join(r2, "other.go"), Type: lsp.FileChanged}, // 不在 r1 下
		{Path: filepath.Join(r1, "bad.go"), Type: 9},                 // 不认识的种类
	})
	if sent != 1 || reloaded {
		t.Fatalf("sent %d reloaded %v", sent, reloaded)
	}
	waitFor(t, "didChangeWatchedFiles", time.Second, func() bool { return len(f.Watched()) == 1 })
	if ev := f.Watched()[0]; ev.URI != lsp.FileURI(goFile) || ev.Type != lsp.FileCreated {
		t.Fatalf("%+v", ev)
	}
	// 不是这个服务器的根
	if sent, _ := s.FilesChanged(r2, []lsp.FileChange{{Path: filepath.Join(r2, "x.go"), Type: lsp.FileCreated}}); sent != 0 {
		t.Fatal("别的根也发了")
	}

	// 磁盘上新建的文件：通知之后服务器认得它的符号
	if err := os.WriteFile(filepath.Join(r1, "fresh.go"), []byte("package main\n\nfunc FreshThing() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ws, _ := s.WorkspaceSymbols(bg, "FreshThing"); len(ws.Symbols) != 0 {
		t.Fatal("还没通知就认得")
	}
	e.m.FilesChanged(r1, []lsp.FileChange{{Path: filepath.Join(r1, "fresh.go"), Type: lsp.FileCreated}})
	waitFor(t, "第二次通知", time.Second, func() bool { return len(f.Watched()) == 2 })
	if ws, err := s.WorkspaceSymbols(bg, "FreshThing"); err != nil || len(ws.Symbols) != 1 {
		t.Fatalf("%+v %v", ws, err)
	}

	// 再注册一个 RelativePattern：只要删除不行（kind 默认 7），txt 也发
	if err := f.Register("rel", map[string]any{"baseUri": lsp.FileURI(r1), "pattern": "*.txt"}); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.Watching != 2 {
		t.Fatalf("Watching %d", st.Watching)
	}
	if sent, _ := s.FilesChanged(r1, []lsp.FileChange{{Path: txt, Type: lsp.FileDeleted}, {Path: filepath.Join(r1, "sub", "a.txt"), Type: lsp.FileChanged}}); sent != 1 {
		t.Fatalf("sent %d", sent)
	}
	// 等这第三条通知真到了服务器，后面取 before 才不会把它算成"撤掉注册之后发的"（机器忙时它还在路上）
	waitFor(t, "第三次通知", time.Second, func() bool { return f.Count(lsp.MethodDidChangeWatchedFiles) == 3 })
	// 撤掉 .go 的注册
	if err := f.Unregister("fake-watch"); err != nil {
		t.Fatal(err)
	}
	if sent, _ := s.FilesChanged(r1, []lsp.FileChange{{Path: goFile, Type: lsp.FileChanged}}); sent != 0 || s.Status().Watching != 1 {
		t.Fatal("撤掉的注册还在")
	}
	f.Unregister("rel")
	before := f.Count(lsp.MethodDidChangeWatchedFiles)
	if sent, _ := s.FilesChanged(r1, []lsp.FileChange{{Path: txt, Type: lsp.FileCreated}}); sent != 0 {
		t.Fatal("没有注册还发")
	}
	time.Sleep(20 * time.Millisecond)
	if f.Count(lsp.MethodDidChangeWatchedFiles) != before {
		t.Fatal("没有注册还发了通知")
	}
}

func TestWatchedFilesOverflowReloads(t *testing.T) {
	_, s, f, r1 := ready(t, lsptest.Config{Watch: []any{map[string]any{"baseUri": "file://" + "/nonexistent", "pattern": "**"}, "**/*.go"}})
	waitFor(t, "注册", time.Second, func() bool { return s.Status().Watching == 2 })
	many := make([]lsp.FileChange, lsp.MaxWatchedChanges+1)
	for i := range many {
		many[i] = lsp.FileChange{Path: filepath.Join(r1, fmt.Sprintf("f%d.go", i)), Type: lsp.FileChanged}
	}
	sent, reloaded := s.FilesChanged(r1, many)
	if sent != 0 || !reloaded {
		t.Fatalf("sent %d reloaded %v", sent, reloaded)
	}
	// 共用服务器：去掉再加上这个 folder，不重启
	waitFor(t, "folder 去掉再加上", time.Second, func() bool { return f.Count(lsp.MethodDidChangeFolders) == 2 })
	if !slices.Equal(f.Folders(), []string{r1}) || f.Count(lsp.MethodDidChangeWatchedFiles) != 0 {
		t.Fatalf("folders %v", f.Folders())
	}
	// 正好上限：照发
	if sent, _ := s.FilesChanged(r1, many[:lsp.MaxWatchedChanges]); sent != lsp.MaxWatchedChanges {
		t.Fatalf("sent %d", sent)
	}
}

func TestReloadRootRestartsWithoutFolderChanges(t *testing.T) {
	e, s, f, r1 := ready(t, lsptest.Config{Mode: lsptest.NoFolders})
	_, r2, _ := roots(t)
	s.ReloadRoot(r2) // 不是它的根：不动
	time.Sleep(20 * time.Millisecond)
	if len(e.sp.Servers()) != 1 {
		t.Fatal("别的根也重启了")
	}
	e.m.ReloadRoot(r1)
	f2 := e.nth(2)
	e.state(s, lsp.Ready)
	waitFor(t, "旧进程退出", time.Second, func() bool { ex, _ := f.Exited(); return ex })
	if f.Count(lsp.MethodDidChangeFolders) != 0 || f2 == f {
		t.Fatal("该重启")
	}
}

// ---- 进度 ----

func TestProgressThrottled(t *testing.T) {
	clock := lsptest.NewClock()
	e := setup(t, lsptest.Config{}, withClock(clock))
	r1, _, _ := roots(t)
	rc := &rec{}
	e.m.Subscribe("w", rc.sub())
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	e.state(s, lsp.Ready)
	f := e.nth(1)
	waitFor(t, "Changed 报 Ready", time.Second, func() bool { return rc.sawState(lsp.Ready) })
	progress := func() []string {
		rc.mu.Lock()
		defer rc.mu.Unlock()
		var out []string
		for _, st := range rc.states {
			if st.State == lsp.Ready {
				out = append(out, st.Progress)
			}
		}
		return out[1:] // 第一个是就绪本身
	}
	if err := f.CreateProgress("load"); err != nil {
		t.Fatal(err)
	}
	pct := func(n int) *int { return &n }
	f.Progress("load", lsp.WorkDoneProgress{Kind: "begin", Title: "Loading", Message: "packages", Percentage: pct(0)})
	waitFor(t, "第一条马上报", time.Second, func() bool { return len(progress()) == 1 })
	if got := progress()[0]; got != "Loading: packages (0%)" || s.Status().Progress != got {
		t.Fatalf("%q", got)
	}
	// 一连串 report：Status 马上是最新的，Changed 等到 250 ms 后只报一次
	for i := 1; i <= 20; i++ {
		f.Progress("load", lsp.WorkDoneProgress{Kind: "report", Message: fmt.Sprintf("pkg %d\nnext", i), Percentage: pct(i * 5)})
	}
	waitFor(t, "Status 跟上", time.Second, func() bool { return s.Status().Progress == "Loading: pkg 20 next (100%)" })
	time.Sleep(20 * time.Millisecond)
	if n := len(progress()); n != 1 {
		t.Fatalf("没到时间就报了 %d 次", n)
	}
	clock.Advance(249 * time.Millisecond)
	time.Sleep(10 * time.Millisecond)
	if n := len(progress()); n != 1 {
		t.Fatalf("249 ms 就报了")
	}
	clock.Advance(time.Millisecond)
	waitFor(t, "到点报一次", time.Second, func() bool { return len(progress()) == 2 })
	if got := progress()[1]; got != "Loading: pkg 20 next (100%)" {
		t.Fatalf("%q", got)
	}
	// 两个 token：显示最近更新的；end 后回到另一个，都 end 后清空
	clock.Advance(time.Second)
	f.Progress("idx", lsp.WorkDoneProgress{Kind: "begin", Title: strings.Repeat("长", 100)})
	waitFor(t, "第二个 token", time.Second, func() bool { return len(progress()) == 3 })
	if got := progress()[2]; len([]rune(got)) != 80 || !strings.HasSuffix(got, "…") {
		t.Fatalf("没截断：%q", got)
	}
	clock.Advance(time.Second)
	f.Progress("idx", lsp.WorkDoneProgress{Kind: "end"})
	waitFor(t, "回到 load", time.Second, func() bool { return s.Status().Progress == "Loading: pkg 20 next (100%)" })
	clock.Advance(time.Second)
	f.Progress("load", lsp.WorkDoneProgress{Kind: "end"})
	waitFor(t, "清空", time.Second, func() bool { p := progress(); return p[len(p)-1] == "" })
	if s.Status().Progress != "" {
		t.Fatal(s.Status().Progress)
	}
	// 进程停了：排着的那次取消，不再报
	f.Progress("x", lsp.WorkDoneProgress{Kind: "begin", Title: "a"})
	f.Progress("x", lsp.WorkDoneProgress{Kind: "report", Message: "b"})
	waitFor(t, "Status 跟上", time.Second, func() bool { return s.Status().Progress == "a: b" })
	e.m.Stop(fakeName)
	e.state(s, lsp.Stopped)
	if s.Status().Progress != "" {
		t.Fatal("停了还有进度")
	}
	rc.mu.Lock()
	n := len(rc.states)
	rc.mu.Unlock()
	clock.Advance(time.Second)
	time.Sleep(10 * time.Millisecond)
	rc.mu.Lock()
	defer rc.mu.Unlock()
	for _, st := range rc.states[n:] {
		if st.Progress != "" {
			t.Fatalf("停了还报进度 %+v", st)
		}
	}
}

// TestProgressAfterEnd：end 之后又到的 report 不能把这个进度留在状态里（没有第二个 end 来清它，状态栏会一直转圈）。
func TestProgressAfterEnd(t *testing.T) {
	_, s, f, _ := ready(t, lsptest.Config{})
	shows := func(want string) {
		t.Helper()
		waitFor(t, "进度 "+want, time.Second, func() bool { return s.Status().Progress == want })
	}
	f.Progress("load", lsp.WorkDoneProgress{Kind: "begin", Title: "Loading"})
	shows("Loading")
	f.Progress("load", lsp.WorkDoneProgress{Kind: "end"})
	f.Progress("load", lsp.WorkDoneProgress{Kind: "report", Message: "late"})
	// 另一个进度开了又完：它完了之后没有别的在跑
	f.Progress("idx", lsp.WorkDoneProgress{Kind: "begin", Title: "Indexing"})
	shows("Indexing")
	f.Progress("idx", lsp.WorkDoneProgress{Kind: "end"})
	shows("")
	// 同一个 token 再 begin 是新的进度
	f.Progress("load", lsp.WorkDoneProgress{Kind: "begin", Title: "Loading"})
	f.Progress("load", lsp.WorkDoneProgress{Kind: "report", Message: "again"})
	shows("Loading: again")
}

// TestRequestWithStaleVersion：滞后的后台请求拿着旧版本快照（d.Version < h.version）调用请求，
// 必须直接返回 ErrEditVersion，既不把旧坐标发给服务器，也不把服务器文档版本往回覆盖成旧文本。
func TestRequestWithStaleVersion(t *testing.T) {
	e := setup(t, lsptest.Config{})
	r1, _, _ := roots(t)
	s := e.m.Ensure("w", lsptest.Spec(fakeName, true), r1)
	p := filepath.Join(r1, "main.go")
	uri := lsp.FileURI(p)

	s.Open(doc("w", "h", p, r1, 1, "package p\nfunc V1() {}\n"))
	e.state(s, lsp.Ready)
	v3 := doc("w", "h", p, r1, 3, "package p\nfunc V3() {}\nvar _ = V3\n")
	s.Change(v3)

	// 用过时的版本 2 调 Hover：直接返回 ErrEditVersion，且不得覆盖服务器里的版本 3
	stale := doc("w", "h", p, r1, 2, "package p\nfunc V2() {}\n")
	if _, err := s.Hover(context.Background(), stale, 15); !errors.Is(err, lsp.ErrEditVersion) {
		t.Fatalf("旧版本请求 err=%v，要 ErrEditVersion", err)
	}
	if _, err := s.Rename(context.Background(), stale, 15, "X"); !errors.Is(err, lsp.ErrEditVersion) { // 旧坐标会改错符号
		t.Fatalf("旧版本改名 err=%v，要 ErrEditVersion", err)
	}
	// 用最新版本 3 触发同步后，服务器文本必须是 V3 而非 V2
	if _, err := s.Hover(context.Background(), v3, 15); err != nil {
		t.Fatal(err)
	}
	got, _, _ := e.nth(1).Text(uri)
	if !strings.Contains(got, "func V3()") || strings.Contains(got, "func V2()") {
		t.Fatalf("服务器文本被旧快照倒退覆盖：%q", got)
	}
}
