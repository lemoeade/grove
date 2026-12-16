package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/repo"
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
