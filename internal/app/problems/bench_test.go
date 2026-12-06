package problems

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/text"
)

// buildLSPDiagBench 构造 500 行 rope 文档（含一条 >10 KB 的混合长行）与 500 条 LSP 诊断（含空范围触发标识符尾扫描）。
func buildLSPDiagBench(enc lsp.Encoding) lsp.Diagnostics {
	var sb strings.Builder
	for line := range 500 {
		switch {
		case line == 250:
			for k := range 260 {
				fmt.Fprintf(&sb, "const v%03d = \"中文😀item_%03d\"; ", k, k)
			}
			sb.WriteByte('\n')
		case line%5 == 0:
			fmt.Fprintf(&sb, "\t// 第 %03d 行：中文变量名与 emoji 😀👍 注释说明\n", line)
		default:
			fmt.Fprintf(&sb, "\tresult%03d := computeValue(ctx, argA_%03d, argB_%03d)\n", line, line, line)
		}
	}
	buf := text.NewBuffer(sb.String())
	snap := buf.Snapshot()

	items := make([]lsp.Diagnostic, 0, 500)
	for line := range 450 {
		l := line
		if l >= 250 {
			l++
		}
		start := lsp.Position{Line: l, Character: 4}
		end := lsp.Position{Line: l, Character: 20}
		if line%5 == 0 {
			// 空范围：触发标识符尾扫描路径
			end = start
		}
		items = append(items, lsp.Diagnostic{
			Range:    lsp.Range{Start: start, End: end},
			Severity: lsp.SeverityError,
			Message:  fmt.Sprintf("undefined symbol on line %d", l),
		})
	}
	for k := range 50 {
		col := k*140 + 6
		items = append(items, lsp.Diagnostic{
			Range: lsp.Range{
				Start: lsp.Position{Line: 250, Character: col},
				End:   lsp.Position{Line: 250, Character: col + 12},
			},
			Severity: lsp.SeverityWarning,
			Message:  fmt.Sprintf("long line diag %d", k),
		})
	}
	return lsp.Diagnostics{
		Server:   "tsserver",
		Path:     "/tmp/bench-probs/repo/main.ts",
		Text:     snap,
		Encoding: enc,
		Items:    items,
	}
}

// BenchmarkFromLSP500WithDiags 测 500 条 LSP 诊断在 500 行 rope 文档（含 10 KB 长行）上换算 Problem 与 text.Diagnostic 的开销。
func BenchmarkFromLSP500WithDiags(b *testing.B) {
	for _, tc := range []struct {
		name string
		enc  lsp.Encoding
	}{
		{"UTF16", lsp.UTF16},
		{"UTF8", lsp.UTF8},
	} {
		b.Run(tc.name, func(b *testing.B) {
			ev := buildLSPDiagBench(tc.enc)
			b.ReportAllocs()
			b.ResetTimer()
			sink := 0
			for range b.N {
				ps, ds := FromLSPWithDiags(ev)
				sink += len(ps) + len(ds)
			}
			if sink == 0 {
				b.Fatal("unexpected zero sink")
			}
		})
	}
}

// BenchmarkLSPReplace500In5000 测 5,000 条问题的仓库里单文件收到 500 条新诊断时 LSPReplace + LSPAnchor + SyncProblems 的主线程开销。
func BenchmarkLSPReplace500In5000(b *testing.B) {
	root := filepath.Join("/tmp", "bench-probs", "repo")
	r := &repo.Repo{Root: root}

	var sb strings.Builder
	for i := range 600 {
		fmt.Fprintf(&sb, "\tvalue%03d := computeItem(ctx, input%03d)\n", i, i)
	}
	d := docs.NewFile(root, "f00.go")
	d.Buf = text.NewBuffer(sb.String())
	snap := d.Buf.Snapshot()

	h := &fakeHost{repo: r, uiCh: make(chan func(), 4)}
	h.st.Init()
	m := New(h)

	// 预置 20 个文件 × 250 条 = 5,000 条 LSP 诊断
	for fi := range 20 {
		rel := fmt.Sprintf("f%02d.go", fi)
		abs := filepath.Join(root, rel)
		ps := make([]Problem, 250)
		for i := range ps {
			ps[i] = Problem{
				Line:    i + 1,
				Col:     2,
				EndLine: i + 1,
				EndCol:  10,
				Sev:     text.SeverityError,
				Msg:     fmt.Sprintf("err %d in %s", i, rel),
				Source:  "gopls",
			}
		}
		m.LSPReplace("gopls", abs, root, rel, ps)
	}

	makeWave := func(tag int) ([]Problem, []text.Diagnostic) {
		ps := make([]Problem, 500)
		for i := range ps {
			ps[i] = Problem{
				Line:    i + 1,
				Col:     2,
				EndLine: i + 1,
				EndCol:  10,
				Sev:     text.SeverityWarning,
				Msg:     fmt.Sprintf("wave %d diag %d", tag, i),
				Source:  "gopls",
			}
		}
		ds := diagnosticsAt(snap, ps)
		return ps, ds
	}
	psA, dsA := makeWave(0)
	psB, dsB := makeWave(1)

	// 预热一次
	m.LSPReplace("gopls", d.Abs, root, d.Rel, psA)
	m.LSPAnchor(d.Buf, "gopls", root, d.Rel, snap, dsA)
	m.SyncProblems(d)

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		ps, ds := psA, dsA
		if i&1 == 1 {
			ps, ds = psB, dsB
		}
		m.LSPReplace("gopls", d.Abs, root, d.Rel, ps)
		m.LSPAnchor(d.Buf, "gopls", root, d.Rel, snap, ds)
		m.SyncProblems(d)
	}
}
