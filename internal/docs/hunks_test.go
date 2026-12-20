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

// 开头重复的几行删掉又还原：重比的范围正好从那块的边上开始，也要连它一起重比，文字和旧的一样了就一块都不剩。
func TestHunkTrackerRevertRepeatedLines(t *testing.T) {
	old, nw := text.NewBuffer("x\n\t\nx\ny\n"), text.NewBuffer("x\ny\n")
	var tr HunkTracker
	hs := tr.Hunks(old, nw)
	if len(hs) != 1 {
		t.Fatalf("删了两行该是一块：%+v", hs)
	}
	RevertHunk(old, nw, hs[0])
	if hs := tr.Hunks(old, nw); nw.String() != old.String() || len(hs) != 0 {
		t.Fatalf("还原成 %q，还剩 %+v", nw.String(), hs)
	}
}

// 重复的行里改几处再一步步撤销回去：文字和旧的一样了就一块都不剩。只重比改动附近时，前面留下的块和新比出的块
// 合起来会是“这里加三行、那里删三行”，其实什么都没改。
func TestHunkTrackerBackToOld(t *testing.T) {
	oldS := "\n\na\na\n\na\na\n\na\na\n\na\n\na\na\n\n\n\n"
	old, nw := text.NewBuffer(oldS), text.NewBuffer(oldS)
	var tr HunkTracker
	tr.Hunks(old, nw)
	delLine := func(l int) {
		nw.Edit(text.Edit{Start: nw.Offset(text.Pos{Line: l}), End: nw.Offset(text.Pos{Line: l + 1})})
		tr.Hunks(old, nw)
	}
	delLine(11)
	nw.Edit(text.Edit{Start: 5, End: 7}) // 两行并成一行，中间的空行也没了
	tr.Hunks(old, nw)
	delLine(6)
	for range 3 {
		nw.Undo()
		if hs := tr.Hunks(old, nw); !validHunks(hs, old.LineCount(), nw.LineCount(), old, nw) {
			t.Fatalf("撤销后块对不上两边的行 %+v", hs)
		}
	}
	if nw.String() != oldS {
		t.Fatalf("撤销三次该回到旧的: %q", nw.String())
	}
	if hs := tr.Hunks(old, nw); len(hs) != 0 {
		t.Errorf("文字和旧的一样了，还剩 %+v", hs)
	}

	// 随机删行、加行、打字、撤销、重做：什么时候文字回到和旧的一样，什么时候就没有块
	same := 0
	for _, words := range [][]string{{"0,"}, {"a", ""}} {
		for seed := range uint64(400) {
			r := rand.New(rand.NewPCG(seed, 21))
			var sb strings.Builder
			for range 5 + r.IntN(40) {
				sb.WriteString(words[r.IntN(len(words))] + "\n")
			}
			oldS := sb.String()
			old, nw := text.NewBuffer(oldS), text.NewBuffer(oldS)
			var tr HunkTracker
			tr.Hunks(old, nw)
			for range 40 {
				n := nw.Len()
				switch k := r.IntN(10); {
				case k < 3 && nw.CanUndo():
					nw.Undo()
				case k < 4 && nw.CanRedo():
					nw.Redo()
				case k < 6: // 删一整行
					l := r.IntN(nw.LineCount())
					nw.Edit(text.Edit{Start: nw.Offset(text.Pos{Line: l}), End: nw.Offset(text.Pos{Line: l + 1})})
				case k < 8: // 加一整行
					at := nw.Offset(text.Pos{Line: r.IntN(nw.LineCount())})
					nw.Edit(text.Edit{Start: at, End: at, Text: words[r.IntN(len(words))] + "\n"})
				default:
					at := r.IntN(n + 1)
					nw.Edit(text.Edit{Start: at, End: min(n, at+r.IntN(3)), Text: []string{"", "z", "\n"}[r.IntN(3)]})
				}
				hs := tr.Hunks(old, nw)
				if !validHunks(hs, old.LineCount(), nw.LineCount(), old, nw) {
					t.Fatalf("%q #%d：块对不上两边的行 %+v", words, seed, hs)
				}
				if nw.String() != oldS {
					continue
				}
				if same++; len(hs) != 0 {
					t.Fatalf("%q #%d：文字和旧的一样了，还剩 %+v", words, seed, hs)
				}
			}
		}
	}
	if same < 500 {
		t.Errorf("只有 %d 次回到和旧的一样，没测到什么", same)
	}
}

// 新的一边清空了（全选删掉）再还原那一块：换回的就是旧的那几行，不多出一个换行。两种分行都看：HunkTracker 的
// （空文字没有行，旧的整篇是一块）和 Diff 标签 DiffModel 的（空文字是一行空的）。
func TestRevertHunkEmptyNew(t *testing.T) {
	split := func(s string) []string { return strings.Split(s, "\n") }
	for _, oldS := range []string{"a", "a\n", "b\na", "b\na\n", "\n", "\n\n", "a\n\n", "\na"} {
		old := text.NewBuffer(oldS)
		hs := (&HunkTracker{}).Hunks(old, text.NewBuffer(""))
		if len(hs) != 1 {
			t.Errorf("旧的 %q、新的空：该是一块，得到 %+v", oldS, hs)
			continue
		}
		nw := text.NewBuffer("")
		RevertHunk(old, nw, hs[0])
		if got := nw.String(); got != oldS {
			t.Errorf("编辑器里的块：旧的 %q 清空后还原成 %q", oldS, got)
		}
		for _, h := range (&DiffModel{Old: old, New: text.NewBuffer("")}).Hunks() {
			nw := text.NewBuffer("")
			RevertHunk(old, nw, h)
			want := strings.Join(slices.Concat(split("")[:h.NewStart], split(oldS)[h.OldStart:h.OldEnd], split("")[h.NewEnd:]), "\n")
			if got := nw.String(); got != want {
				t.Errorf("Diff 里的块 %+v：旧的 %q 清空后还原成 %q，该是 %q", h, oldS, got, want)
			}
		}
	}
}

// TestHunkTrackerManyHunksBoundary 压测多改动块场景：首尾增删、合并相邻两块、拆分一块、清空与恢复。
func TestHunkTrackerManyHunksBoundary(t *testing.T) {
	var sb strings.Builder
	for i := range 400 {
		sb.WriteString("line ")
		sb.WriteByte(byte('0' + (i/100)%10))
		sb.WriteByte(byte('0' + (i/10)%10))
		sb.WriteByte(byte('0' + i%10))
		sb.WriteByte('\n')
	}
	src := sb.String()
	old := text.NewBuffer(src)
	nw := text.NewBuffer(src)
	var tr HunkTracker
	if got := tr.Hunks(old, nw); len(got) != 0 {
		t.Fatalf("初始应无块：%v", got)
	}
	// 制造 40 个等距改动块
	for k := 0; k < 40; k++ {
		at := nw.Offset(text.Pos{Line: k*10 + 3, Col: 0})
		nw.Edit(text.Edit{Start: at, End: at + 4, Text: "EDIT"})
	}
	hs := tr.Hunks(old, nw)
	if len(hs) != 40 || !validHunks(hs, old.LineCount(), nw.LineCount(), old, nw) {
		t.Fatalf("40 块异常：len=%d", len(hs))
	}
	// 在所有块之前插行、在所有块之后删行
	nw.Edit(text.Edit{Start: 0, End: 0, Text: "head1\nhead2\n"})
	got := tr.Hunks(old, nw)
	if !validHunks(got, old.LineCount(), nw.LineCount(), old, nw) {
		t.Fatalf("头部插行后块不对：%v", got)
	}
	// 删除两个相邻块之间的全部未改行，迫使前后两块合并
	if len(got) >= 5 {
		h1, h2 := got[2], got[3]
		s, e := nw.Offset(text.Pos{Line: h1.NewEnd}), nw.Offset(text.Pos{Line: h2.NewStart})
		nw.Edit(text.Edit{Start: s, End: e, Text: ""})
		merged := tr.Hunks(old, nw)
		if !validHunks(merged, old.LineCount(), nw.LineCount(), old, nw) {
			t.Fatalf("删掉两块之间后块不对：%v", merged)
		}
		if len(merged) >= len(got) {
			t.Fatalf("相邻两块应合并：之前 %d 之后 %d", len(got), len(merged))
		}
	}
	// 清空再恢复
	nw.Edit(text.Edit{Start: 0, End: nw.Len(), Text: ""})
	if got := tr.Hunks(old, nw); !validHunks(got, old.LineCount(), nw.LineCount(), old, nw) {
		t.Fatalf("清空后块不对：%v", got)
	}
	nw.Edit(text.Edit{Start: 0, End: 0, Text: src})
	if got := tr.Hunks(old, nw); len(got) != 0 {
		t.Fatalf("恢复原样后应无块：%v", got)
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
