package text

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// TestLinesRangeMatchesLines 验证 LinesRange 在空文本、末尾换行、无末尾换行、多块绳子和任意子区间上
// 都与 Lines(b)[from:to] 完全一致。
func TestLinesRangeMatchesLines(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"空", ""},
		{"单换行", "\n"},
		{"双换行", "\n\n"},
		{"单行无换行", "hello"},
		{"单行有换行", "hello\n"},
		{"多行无末尾换行", "a\nb\nc"},
		{"多行有末尾换行", "a\nb\nc\n"},
		{"夹空行", "\na\n\nb\n\n"},
		{"中文与空白", "第一行\n\t第二行\n第三行"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := NewBuffer(tc.src)
			snap := b.Snapshot()
			all := Lines(b)
			if len(all) != snap.LineCount() {
				t.Fatalf("Lines 长 %d != LineCount %d", len(all), snap.LineCount())
			}
			for from := 0; from <= len(all); from++ {
				for to := from; to <= len(all); to++ {
					got := LinesRange(snap, from, to)
					want := all[from:to]
					if !slices.Equal(got, want) {
						t.Fatalf("LinesRange(%d, %d) = %q, want %q", from, to, got, want)
					}
				}
			}
			// 越界参数自动夹紧，不 panic
			if got := LinesRange(snap, -5, len(all)+10); !slices.Equal(got, all) {
				t.Fatalf("越界夹紧 = %q, want %q", got, all)
			}
			if got := LinesRange(snap, len(all), len(all)+3); len(got) != 0 {
				t.Fatalf("空区间应为空：%q", got)
			}
		})
	}

	// 零值 Snapshot
	if got := LinesRange(Snapshot{}, 0, 1); !slices.Equal(got, []string{""}) {
		t.Fatalf("零值 Snapshot = %q", got)
	}

	// 经过大量分散编辑的大绳子（制造跨叶节点的行与多叶节点子区间）
	var sb strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&sb, "line-%04d: %s\n", i, strings.Repeat("x", i%40))
	}
	b := NewBuffer(sb.String())
	r := rand.New(rand.NewPCG(42, 99))
	for range 200 {
		pos := r.IntN(b.Len() + 1)
		end := min(b.Len(), pos+r.IntN(5))
		ins := []string{"", "mid", "\n", "a\nb\n", "中文"}[r.IntN(5)]
		b.Edit(Edit{Start: pos, End: end, Text: ins})
	}
	snap := b.Snapshot()
	all := Lines(b)
	for range 200 {
		from := r.IntN(len(all))
		to := from + r.IntN(min(200, len(all)-from)+1)
		got := LinesRange(snap, from, to)
		want := all[from:to]
		if !slices.Equal(got, want) {
			t.Fatalf("多块绳子 LinesRange(%d, %d) 不一致：len %d vs %d", from, to, len(got), len(want))
		}
	}
}

// 行是缓冲区那几块字的切片：和一行行取的一样，跨块的行、空行、结尾的换行、\r\n 都对。
func TestLines(t *testing.T) {
	long := strings.Repeat("x", 5000)
	var many strings.Builder
	for i := range 3000 {
		fmt.Fprintf(&many, "line %d %s\n", i, strings.Repeat("y", i%37))
	}
	for _, src := range []string{"", "a", "a\n", "\n\n", "a\r\nb\r\n", long, long + "\n" + long, many.String(), many.String() + "tail"} {
		b := NewBuffer(src)
		want := make([]string, b.LineCount())
		for i := range want {
			want[i] = b.Line(i)
		}
		if got := Lines(b); !slices.Equal(got, want) {
			t.Errorf("Lines(%d 字节)：%d 行，要 %d 行", len(src), len(got), len(want))
		}
	}
}
