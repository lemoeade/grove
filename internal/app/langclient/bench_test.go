package langclient

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/workspace"
)

// BenchmarkLSPComplEntries2000 测从 2,000 条 lsp.CompletionItem 里挑出前 200 条并展开片段的开销。
func BenchmarkLSPComplEntries2000(b *testing.B) {
	const total = 2000
	items := make([]lsp.CompletionItem, total)
	for i := range total {
		// 伪打乱 sortText 顺序，覆盖真实排序/堆选择
		order := (i*73 + 19) % total
		it := lsp.CompletionItem{
			Label:      fmt.Sprintf("SymbolName_%04d", i),
			Detail:     "func(ctx context.Context, v int) error",
			SortText:   fmt.Sprintf("%04d_SymbolName_%04d", order, i),
			InsertText: fmt.Sprintf("SymbolName_%04d", i),
			Kind:       lsp.CompletionFunction,
		}
		if i%10 == 0 {
			it.Snippet = true
			it.InsertText = fmt.Sprintf("SymbolName_%04d(${1:ctx}, ${2:v})", i)
		}
		if i%5 == 0 {
			it.Documentation = lsp.MarkupContent{
				Kind:  "markdown",
				Value: "Simple plain description without fences or links.",
			}
		}
		items[i] = it
	}

	b.ReportAllocs()
	b.ResetTimer()
	sink := 0
	for range b.N {
		ents := lspComplEntries(items, nil, "\t", "\t")
		sink += len(ents)
	}
	if sink == 0 {
		b.Fatal("unexpected zero sink")
	}
}

// BenchmarkSyncLSPEditKeystroke 测已登记文档在版本递增按键时 SyncLSP 的开销。
func BenchmarkSyncLSPEditKeystroke(b *testing.B) {
	h, lm := newHost(b, b.TempDir())
	sp, env := lsptest.NewSpawner(lsptest.Config{}), lsptest.Env(b, langserver.Gopls)
	h.env.LSPOptions = func() lsp.Options {
		return lsp.Options{Spawner: sp, Env: env, Clock: lsptest.NewClock(), Debounce: 150 * time.Millisecond,
			StopTimeout: 200 * time.Millisecond, InitTimeout: 2 * time.Second}
	}
	h.set.LangServers = map[string]workspace.LangServer{langserver.Gopls: {On: true}}
	d := h.add(h.repos[0], "main.go", "package main\n\nfunc main() {\n\tprintln(1)\n}\n")
	lm.SyncLSP(d)
	// 等假服务器就绪，确保已进入稳态登记
	h.wait("假服务器就绪", func() bool { ss := lm.ServersOf(d); return len(ss) == 1 && ss[0].State() == lsp.Ready })
	h.st.swept = time.Now().Add(time.Hour) // 防止后台 sweep 触发

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		h.st.docs[d.Buf].ver = d.Buf.Version() - 1
		lm.SyncLSP(d)
	}
}

// BenchmarkWordComplete256K_5kSym 量 256 KB 当前文件 + 2,000 个已索引 symFile（40,000 个符号）在敲 "han" 时 wordItems 的开销。
func BenchmarkWordComplete256K_5kSym(b *testing.B) {
	h, lm := newHost(b, filepath.Join("/tmp/bench", "alpha"))
	r := h.repos[0]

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
	ix := &h.st.syms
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
			syms[j] = symEntry{Name: name, Detail: "func()", Kind: outline.Func, Line: int32(j * 4)}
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
		items := lm.wordItems(d, req)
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

	bench := func(b *testing.B) (*fakeHost, Mod) {
		b.Helper()
		h, lm := newHost(b, dir)
		h.setPaths(h.repos[0], paths)
		return h, lm
	}
	drainIndex := func(h *fakeHost) {
		for h.st.syms.building {
			h.q.Drain()
			if h.st.syms.building {
				time.Sleep(100 * time.Microsecond)
			}
		}
	}

	b.Run("FromScratch", func(b *testing.B) {
		h, lm := bench(b)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			h.st.syms = symIndex{}
			lm.refreshSymbols()
			drainIndex(h)
		}
		if len(h.st.syms.files) != totalFiles {
			b.Fatalf("索引了 %d 个文件，应为 %d", len(h.st.syms.files), totalFiles)
		}
	})

	b.Run("DirtyDir", func(b *testing.B) {
		h, lm := bench(b)
		lm.refreshSymbols()
		drainIndex(h)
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
			lm.SymbolFilesChanged(h.repos[0], []string{"dir00"}, false)
			lm.refreshSymbols()
			drainIndex(h)
		}
	})

	b.Run("WorkspaceQuery", func(b *testing.B) {
		h, lm := bench(b)
		lm.refreshSymbols()
		drainIndex(h)
		b.ReportAllocs()
		b.ResetTimer()
		sink := 0
		for range b.N {
			items, _ := lm.WorkspaceSymbolItems("handle")
			sink += len(items)
		}
		if sink == 0 {
			b.Fatal("应有符号匹配项")
		}
	})
}
