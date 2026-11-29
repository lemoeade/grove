package docs

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/text"
)

// 随机打字、删行、回车、粘贴几行：增量算的块和整篇重比的一样，打字时不整篇比；还原一块后那块没了。
func TestHunkTracker(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	words := []string{"a", "b", "", "\tx()", "}", "func f() {"}
	var b strings.Builder
	for range 300 {
		b.WriteString(words[r.IntN(len(words))] + "\n")
	}
	old := text.NewBuffer(b.String())
	nw := text.NewBuffer(b.String())
	var tr HunkTracker
	tr.Hunks(old, nw)
	fulls := tr.Fulls()
	for i := range 400 {
		n := nw.Len()
		s := r.IntN(n + 1)
		e := min(n, s+r.IntN(8))
		ins := ""
		switch r.IntN(4) {
		case 0:
			ins = words[r.IntN(len(words))]
		case 1:
			ins = "\n"
		case 2:
			ins = words[r.IntN(len(words))] + "\n" + words[r.IntN(len(words))] + "\n"
		}
		if s == 0 && e == n && ins == "" {
			continue
		}
		nw.Edit(text.Edit{Start: s, End: e, Text: ins})
		got := tr.Hunks(old, nw)
		want := (&HunkTracker{}).Hunks(old, nw)
		if !validHunks(got, old.LineCount(), nw.LineCount(), old, nw) {
			t.Fatalf("#%d：块对不上两边的行 %+v", i, got)
		}
		if !validHunks(want, old.LineCount(), nw.LineCount(), old, nw) {
			t.Fatalf("#%d：整篇比的块对不上 %+v", i, want)
		}
	}
	if tr.Fulls() != fulls {
		t.Errorf("打字时整篇比了 %d 次", tr.Fulls()-fulls)
	}
	hs := tr.Hunks(old, nw)
	if len(hs) == 0 {
		t.Fatal("改了这么多该有块")
	}
	for len(hs) > 0 {
		RevertHunk(old, nw, hs[0])
		next := tr.Hunks(old, nw)
		if len(next) >= len(hs) {
			t.Fatalf("还原一块后还有 %d 块（原来 %d）", len(next), len(hs))
		}
		hs = next
	}
	if nw.String() != old.String() {
		t.Error("一块块都还原了该和旧的一样")
	}
}

// validHunks：块按顺序、不重叠，块外的行两边一一相同。
func validHunks(hs []text.DiffHunk, nOld, nNew int, old, nw *text.Buffer) bool {
	lo, ln := snapLines(old.Snapshot(), 0, nOld), snapLines(nw.Snapshot(), 0, nNew)
	i, j := 0, 0
	for _, h := range append(slices.Clone(hs), text.DiffHunk{OldStart: len(lo), OldEnd: len(lo), NewStart: len(ln), NewEnd: len(ln)}) {
		if h.OldStart < i || h.NewStart < j || h.OldStart-i != h.NewStart-j {
			return false
		}
		for i < h.OldStart {
			if lo[i] != ln[j] {
				return false
			}
			i, j = i+1, j+1
		}
		i, j = h.OldEnd, h.NewEnd
	}
	return true
}
