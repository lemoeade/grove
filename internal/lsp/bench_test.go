package lsp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/text"
)

// BenchmarkFrameReadWrite 测 1000 条 JSON-RPC 消息经 writeFrame / frameReader / parseID 往返的开销。
func BenchmarkFrameReadWrite(b *testing.B) {
	const count = 1000
	payloads := make([][]byte, count)
	rawIDs := make([]json.RawMessage, count)
	for i := range count {
		id := i + 1
		if i%5 == 0 {
			rawIDs[i] = json.RawMessage(`"` + strconv.Itoa(id) + `"`)
		} else {
			rawIDs[i] = json.RawMessage(strconv.Itoa(id))
		}
		payloads[i] = []byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"label":"Item%d","detail":"func(x int) error"}}`, rawIDs[i], id))
	}
	var buf bytes.Buffer
	buf.Grow(count * 128)
	fr := newFrameReader(nil)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		buf.Reset()
		for i := range count {
			if err := writeFrame(&buf, payloads[i]); err != nil {
				b.Fatal(err)
			}
		}
		fr.br.Reset(&buf)
		var sum int64
		for i := range count {
			body, err := fr.read()
			if err != nil {
				b.Fatal(err)
			}
			id, ok := parseID(rawIDs[i])
			if !ok {
				b.Fatalf("parseID 失败：%s", rawIDs[i])
			}
			sum += int64(len(body)) + id
		}
		if sum == 0 {
			b.Fatal("unexpected zero sum")
		}
	}
}

// buildDiagBenchDoc 构造 500 行 rope 文档，含 ASCII、中文/emoji 行和一条 >10 KB 的长行，以及 500 条诊断的 1000 个位置。
func buildDiagBenchDoc() (text.Snapshot, []Position) {
	var sb strings.Builder
	for line := range 500 {
		switch {
		case line == 250:
			// >10 KB 长行（跨越多个 4 KB rope 叶子），混排 ASCII、中文和 4 字节 emoji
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

	// 500 条诊断（1000 个 Position），按行升序排列，模拟真实 publishDiagnostics
	positions := make([]Position, 0, 1000)
	for line := range 450 {
		// 避开 250 留给长行集群
		l := line
		if l >= 250 {
			l++
		}
		positions = append(positions,
			Position{Line: l, Character: 4},
			Position{Line: l, Character: 20},
		)
	}
	// 50 条诊断落在 10 KB 长行的不同位置
	for k := range 50 {
		col := k*140 + 6
		positions = append(positions,
			Position{Line: 250, Character: col},
			Position{Line: 250, Character: col + 12},
		)
	}
	return snap, positions
}

// BenchmarkToOffUTF16Batch500 测 500 条诊断（1000 个 UTF-16 位置）在 500 行 rope 文档上的批量换算。
func BenchmarkToOffUTF16Batch500(b *testing.B) {
	snap, positions := buildDiagBenchDoc()

	b.Run("ToOff", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			sum := 0
			for _, p := range positions {
				sum += ToOff(snap, p, UTF16)
			}
			if sum == 0 {
				b.Fatal("unexpected zero sum")
			}
		}
	})

	b.Run("PosMapper", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			pm := NewPosMapper(snap, UTF16)
			sum := 0
			for _, p := range positions {
				off, line, col := pm.ToOffLineCol(p)
				sum += off + line + col
			}
			if sum == 0 {
				b.Fatal("unexpected zero sum")
			}
		}
	})
}

// BenchmarkDecodeCompletion2000 测 2000 项补全解码：gopls（无 resolve）和 tsserver（itemDefaults.data + editRange）。
func BenchmarkDecodeCompletion2000(b *testing.B) {
	src := "package main\n\nfunc main() {\n\t// 中文注释 😀\n\tfmt.Pr\n}\n"
	snap := text.NewBuffer(src).Snapshot()

	// Gopls 形状：2000 项带 TextEdit，无 CompletionResolve
	var goplsBuf bytes.Buffer
	goplsBuf.WriteString(`{"isIncomplete":true,"items":[`)
	for i := range 2000 {
		if i > 0 {
			goplsBuf.WriteByte(',')
		}
		fmt.Fprintf(&goplsBuf,
			`{"label":"PrintItem%04d","kind":3,"detail":"func(a ...any) (int, error)","sortText":"%05d","filterText":"PrintItem%04d","insertTextFormat":2,"textEdit":{"range":{"start":{"line":4,"character":5},"end":{"line":4,"character":7}},"newText":"PrintItem%04d($1)"}}`,
			i, i, i, i,
		)
	}
	goplsBuf.WriteString(`]}`)
	goplsRaw := json.RawMessage(goplsBuf.Bytes())

	// TSServer 形状：2000 项 + itemDefaults.data + itemDefaults.editRange
	var tsBuf bytes.Buffer
	tsBuf.WriteString(`{"isIncomplete":false,"itemDefaults":{"editRange":{"insert":{"start":{"line":4,"character":5},"end":{"line":4,"character":7}},"replace":{"start":{"line":4,"character":5},"end":{"line":4,"character":7}}},"insertTextFormat":1,"commitCharacters":[".",",","("],"data":{"file":"/ws/src/app.ts","line":5,"offset":8}},"items":[`)
	for i := range 2000 {
		if i > 0 {
			tsBuf.WriteByte(',')
		}
		fmt.Fprintf(&tsBuf,
			`{"label":"symbolName%04d","kind":6,"sortText":"11","textEditText":"symbolName%04d"}`,
			i, i,
		)
	}
	tsBuf.WriteString(`]}`)
	tsRaw := json.RawMessage(tsBuf.Bytes())

	b.Run("Gopls_NoResolve", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			_, items, err := decodeCompletionOpts(goplsRaw, snap, UTF8, false)
			if err != nil || len(items) != 2000 {
				b.Fatalf("len=%d err=%v", len(items), err)
			}
		}
	})

	b.Run("TSServer_ItemDefaultsData", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			_, items, err := decodeCompletionOpts(tsRaw, snap, UTF16, true)
			if err != nil || len(items) != 2000 {
				b.Fatalf("len=%d err=%v", len(items), err)
			}
		}
	})
}

// BenchmarkDecodePublish500 测 500 条带数字错误码（TS 2304）的 publishDiagnostics 解码。
func BenchmarkDecodePublish500(b *testing.B) {
	var buf bytes.Buffer
	buf.WriteString(`{"uri":"file:///Users/dev/work/grove/src/app.ts","version":42,"diagnostics":[`)
	for i := range 500 {
		if i > 0 {
			buf.WriteByte(',')
		}
		fmt.Fprintf(&buf,
			`{"range":{"start":{"line":%d,"character":4},"end":{"line":%d,"character":18}},"severity":1,"code":2304,"source":"ts","message":"Cannot find name 'identifier%03d'."}`,
			i, i, i,
		)
	}
	buf.WriteString(`]}`)
	raw := json.RawMessage(buf.Bytes())

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		p, raws, err := decodePublish(raw)
		if err != nil || len(p.Diagnostics) != 500 || len(raws) != 500 {
			b.Fatalf("len=%d/%d err=%v", len(p.Diagnostics), len(raws), err)
		}
	}
}

// BenchmarkDiffIncremental2MB 测 2 MB rope 文档改 1 个字符时的增量 Diff。
func BenchmarkDiffIncremental2MB(b *testing.B) {
	line := "\tfmt.Println(\"中文 mixed ascii 文本\", x, y) // 注释 comment\n"
	var sb strings.Builder
	sb.Grow((2 << 20) + len(line))
	for sb.Len() < 2<<20 {
		sb.WriteString(line)
	}
	buf := text.NewBuffer(sb.String())
	oldSnap := buf.Snapshot()
	mid := oldSnap.LineStart(oldSnap.LineCount() / 2)
	buf.Edit(text.Edit{Start: mid, End: mid, Text: "x"})
	curSnap := buf.Snapshot()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		ch := Diff(oldSnap, curSnap, UTF16)
		if ch.Range == nil || ch.Text != "x" {
			b.Fatalf("unexpected diff: %+v", ch)
		}
	}
}

// BenchmarkFileURIRoundTrip 测常见绝对路径的 FileURI 与 DocumentURI.Path 往返。
func BenchmarkFileURIRoundTrip(b *testing.B) {
	paths := []string{
		"/Users/dev/work/grove/internal/lsp/server.go",
		"/Users/dev/work/grove/internal/lsp/jsonrpc.go",
		"/Users/dev/work/grove/internal/app/problems/problems.go",
		"/Users/dev/work/grove/internal/ui/gedfile.go",
		"/Users/dev/work/grove/cmd/workbench/main.go",
		"/Users/dev/work/grove/internal/termd/session.go",
		"/Users/dev/work/grove/internal/text/buffer.go",
		"/Users/dev/work/grove/internal/lsp/results.go",
	}
	uris := make([]DocumentURI, len(paths))
	for i, p := range paths {
		uris[i] = FileURI(p)
	}

	b.Run("RoundTrip", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			for _, p := range paths {
				u := FileURI(p)
				got, ok := u.Path()
				if !ok || got != p {
					b.Fatalf("roundtrip %q -> %q (%v)", p, got, ok)
				}
			}
		}
	})

	b.Run("FileURI", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			for _, p := range paths {
				if u := FileURI(p); u == "" {
					b.Fatal("empty uri")
				}
			}
		}
	})

	b.Run("Path", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			for i, u := range uris {
				got, ok := u.Path()
				if !ok || got != paths[i] {
					b.Fatalf("path %q -> %q (%v)", u, got, ok)
				}
			}
		}
	})
}
