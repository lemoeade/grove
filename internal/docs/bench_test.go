package docs

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/text"
)

// makeBenchText 生成 n 行约 2 MB 的代码文本。
func makeBenchText(n int) string {
	var sb strings.Builder
	sb.Grow(n * 44)
	for i := range n {
		fmt.Fprintf(&sb, "func line_%05d(x int) int { return x + %d }\n", i, i)
	}
	return sb.String()
}

// BenchmarkDiffRevs2MB 测试 2 MB 快照中间改 1 个字符时 diffRevs 的耗时与分配。
func BenchmarkDiffRevs2MB(b *testing.B) {
	src := makeBenchText(50000) // 约 2.3 MB
	buf := text.NewBuffer(src)
	old := buf.Snapshot()
	mid := len(src) / 2
	buf.Edit(text.Edit{Start: mid, End: mid + 1, Text: "Z"})
	now := buf.Snapshot()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = diffRevs(old, now)
	}
}

// BenchmarkHunkTrackerKeystroke 测试 50k 行文件在已有若干改动块的情况下，单字符敲击触发 HunkTracker.Hunks 的耗时与分配。
func BenchmarkHunkTrackerKeystroke(b *testing.B) {
	src := makeBenchText(50000)
	old := text.NewBuffer(src)
	nw := text.NewBuffer(src)
	// 先制造 50 处分散改动块，覆盖 merge / 偏移挪动路径
	for k := 0; k < 50; k++ {
		line := k*1000 + 10
		at := nw.Offset(text.Pos{Line: line, Col: 5})
		nw.Edit(text.Edit{Start: at, End: at + 1, Text: "Q"})
	}
	var tr HunkTracker
	_ = tr.Hunks(old, nw)

	mid := nw.Offset(text.Pos{Line: 25000, Col: 10})
	flip := false
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		b.StopTimer()
		ch := "X"
		if flip {
			ch = "Y"
		}
		flip = !flip
		nw.Edit(text.Edit{Start: mid, End: mid + 1, Text: ch})
		b.StartTimer()
		_ = tr.Hunks(old, nw)
	}
}

// BenchmarkBufIs2MB 测试 2 MB 未改动缓冲区上 bufIs 的耗时与分配。
func BenchmarkBufIs2MB(b *testing.B) {
	src := makeBenchText(50000)
	buf := text.NewBuffer(src)
	b.Run("LF", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if !bufIs(buf, src) {
				b.Fatal("应相等")
			}
		}
	})
	crlf := strings.ReplaceAll(src, "\n", "\r\n")
	bufCRLF := text.NewBuffer(crlf)
	b.Run("CRLF", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if !bufIs(bufCRLF, crlf) {
				b.Fatal("CRLF 应相等")
			}
		}
	})
}

// BenchmarkCursorInfoSteady 测试每帧稳态调用 CursorInfo 的耗时与分配。
func BenchmarkCursorInfoSteady(b *testing.B) {
	d := &Doc{Kind: File, Document: &Document{Title: "a.go", Buf: text.NewBuffer(makeBenchText(2000))}}
	d.Select(100, 120)
	_, _, _, _ = d.CursorInfo()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _, _, _ = d.CursorInfo()
	}
}

// BenchmarkConflictScan2MB 测试无冲突 2 MB 快照的 hasConflictMarker 与带冲突文件的 ParseConflicts。
func BenchmarkConflictScan2MB(b *testing.B) {
	src := makeBenchText(50000)
	buf := text.NewBuffer(src)
	// 编辑多次使绳子分出多个叶节点，覆盖跨块拼接路径
	for k := 0; k < 200; k++ {
		at := k * 5000
		if at+1 < buf.Len() {
			buf.Edit(text.Edit{Start: at, End: at + 1, Text: "a"})
		}
	}
	sn := buf.Snapshot()
	b.Run("HasMarker2MB", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if hasConflictMarker(sn) {
				b.Fatal("不应有冲突")
			}
		}
	})
	withConflict := src[:len(src)/2] + "\n<<<<<<< HEAD\na\n=======\nb\n>>>>>>> feat\n" + src[len(src)/2:]
	b.Run("ParseConflicts2MB", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if len(ParseConflicts(withConflict)) != 1 {
				b.Fatal("应找到 1 处冲突")
			}
		}
	})
}
