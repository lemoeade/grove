package text

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf8"
)

// 随机改很多步（一步几处、撤销、重做、整份换掉），从随便哪一版问到现在：改动照着旧文字能拼回新文字，按位置排好、
// 两头没有一样的字，没被换掉的字按 At 找得到。
func TestSinceRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 9))
	words := []string{"", "a", "bb", "中", "人", "\n", "  ", "x\ny", "😀", "é\n"}
	word := func() string { return words[r.IntN(len(words))] }
	for range 60 {
		var sb strings.Builder
		for range r.IntN(40) {
			sb.WriteString(word())
		}
		b := NewBuffer(sb.String())
		snaps := []Snapshot{b.Snapshot()}
		for range 30 {
			switch r.IntN(8) {
			case 0:
				b.Undo()
			case 1:
				b.Redo()
			case 2:
				b.Reset(b.String() + word())
			default:
				b.randomEdit(r, word)
			}
			snaps = append(snaps, b.Snapshot())
		}
		now := b.Snapshot()
		for i, old := range snaps {
			checkSince(t, old, now)
			if i > 0 {
				checkSince(t, snaps[i-1], old)
			}
		}
	}
}

func (b *Buffer) randomEdit(r *rand.Rand, word func() string) {
	s := b.String()
	cuts := []int{len(s)}
	for i := range s {
		cuts = append(cuts, i)
	}
	var es []Edit
	at := 0
	for range 1 + r.IntN(4) {
		x, y := cuts[r.IntN(len(cuts))], cuts[r.IntN(len(cuts))]
		if x, y = min(x, y), max(x, y); x < at {
			continue
		}
		es, at = append(es, Edit{Start: x, End: y, Text: word()}), y+1
	}
	b.Edit(es...)
}

func checkSince(t *testing.T, old, now Snapshot) {
	t.Helper()
	es, o, n := now.Since(old), old.String(), now.String()
	var sb strings.Builder
	at := 0
	for i, c := range es {
		if i > 0 && c.OldStart <= es[i-1].OldEnd && c.NewStart <= es[i-1].NewEnd {
			t.Fatalf("改动没按位置排开：%+v", es)
		}
		x, y := o[c.OldStart:c.OldEnd], n[c.NewStart:c.NewEnd]
		if !utf8.ValidString(x) || !utf8.ValidString(y) || x == y {
			t.Fatalf("改动 %+v 是 %q 换成 %q：%q → %q", c, x, y, o, n)
		}
		sb.WriteString(o[at:c.OldStart])
		sb.WriteString(y)
		at = c.OldEnd
	}
	if got := sb.String() + o[at:]; got != n {
		t.Fatalf("照改动 %+v 拼回来的是 %q：%q → %q", es, got, o, n)
	}
	h := es.Hull()
	last := 0
	for off := range len(o) + 1 {
		got := es.At(off)
		if got < last || got > len(n) {
			t.Fatalf("At(%d) = %d（前一个 %d，全长 %d）：%q → %q", off, got, last, len(n), o, n)
		}
		last = got
		if (off < h.OldStart && got != off) || (off >= h.OldEnd && got != off+len(n)-len(o)) {
			t.Fatalf("At(%d) = %d，在改动外面却没跟着字走：%q → %q", off, got, o, n)
		}
	}
}

// 一步里的几处各算各的：两处中间的字跟着头一处挪，两处自己换掉的字去掉头尾一样的部分。
func TestSinceManyPlaces(t *testing.T) {
	b := NewBuffer("aa  \nfoo( 1 )\nbar  \n")
	old := b.Snapshot()
	b.Edit(Edit{Start: 2, End: 4}, Edit{Start: 9, End: 10}, Edit{Start: 11, End: 12}, Edit{Start: 17, End: 19})
	es := b.Snapshot().Since(old)
	if len(es) != 4 { // "foo( 1 )" 里去掉的是两个空格，各算各的
		t.Fatalf("改动是 %+v，要四处", es)
	}
	for _, c := range []struct {
		word string
		off  int
	}{{"foo", 0}, {"bar", 0}, {"bar", 3}} {
		if got, want := es.At(strings.Index(old.String(), c.word)+c.off), strings.Index(b.String(), c.word)+c.off; got != want {
			t.Errorf("%s 的第 %d 个字挪到 %d，要 %d", c.word, c.off, got, want)
		}
	}
	b = NewBuffer("f(one, two, three)")
	old = b.Snapshot()
	b.Edit(Edit{Start: 2, End: 10, Text: "x"}, Edit{Start: 12, End: 17, Text: "yy"})
	es = b.Snapshot().Since(old)
	if _, _, ok := es.Move(7, 9); ok {
		t.Error("整个在换掉的那段里的还在")
	}
	if s, e, ok := es.Move(12, 17); !ok || b.Slice(s, e) != "yy" {
		t.Errorf("整个换掉的一段挪到 [%d, %d) %v，要盖住换上的 yy", s, e, ok)
	}
}

// 记不到那么早的、别的缓冲区的，比两份字得出一处；没改是空的。
func TestSinceFallsBack(t *testing.T) {
	b := NewBuffer("one two three")
	old := b.Snapshot()
	if es := b.Snapshot().Since(old); len(es) != 0 || es.At(5) != 5 {
		t.Errorf("没改：%+v", es)
	}
	for range keepSteps + 10 {
		b.Edit(Edit{Start: 4, End: 4, Text: "x"})
	}
	es := b.Snapshot().Since(old)
	if want := (Change{4, 4, 4, 4 + keepSteps + 10}); len(es) != 1 || es[0] != want {
		t.Errorf("隔了很多步：%+v，要一处 %+v", es, want)
	}
	if got := len(b.log.steps); got > keepSteps {
		t.Errorf("记了 %d 步，最多 %d", got, keepSteps)
	}
	other := NewBuffer("one TWO three")
	if h := other.Snapshot().Since(old).Hull(); h != (Change{4, 7, 4, 7}) {
		t.Errorf("换了缓冲区：%+v", h)
	}
	long := strings.Repeat("a", 64<<10-1) // 比的时候一段一段来，段边上的字也不切开
	for _, c := range [][2]string{{"", ""}, {"", "中文😀"}, {"中文😀", ""}, {"a中b", "a人b"}, {"aéx", "a©x"}, {"a一b", "a什b"},
		{"x😀y", "x😁y"}, {"中文", "前面中文"}, {"中文", "中文后面"}, {"a中😀b", "ab"}, {long + "中" + long, long + "人" + long}} {
		old, now := NewBuffer(c[0]).Snapshot(), NewBuffer(c[1]).Snapshot()
		if len(c[0]) < 100 {
			checkSince(t, old, now)
		} else if h := now.Since(old).Hull(); h != (Change{len(long), len(long) + 3, len(long), len(long) + 3}) {
			t.Errorf("段边上的字：%+v", h)
		}
	}
	big := NewBuffer(strings.Repeat("a\n", keepChanges+5))
	first := big.Snapshot()
	big.Edit(Edit{Start: 0, End: 0, Text: "z"})
	before := big.Snapshot()
	var all []Edit
	for i := range keepChanges + 5 {
		all = append(all, Edit{Start: 1 + 2*i, End: 2 + 2*i, Text: "bb"})
	}
	big.Edit(all...)
	if es := big.Snapshot().Since(before); len(es) != len(all) {
		t.Errorf("最近一步再多处也留着：%d 处", len(es))
	}
	if es := big.Snapshot().Since(first); len(es) != 1 {
		t.Error("记满了，早的那步还在")
	}
}

// 光标跟着自己那行、那几个字走：整行整行加在它前面、后面都一样；在换掉的一大段里的留在原来的第几行第几列。
func TestEditsCaret(t *testing.T) {
	for _, c := range []struct{ name, before, now, want string }{
		{"前面加一行", "a\nb|c", "x\na\nbc", "x\na\nb|c"},
		{"紧挨着的上一行后面加一行", "a\n|bc", "a\nx\nbc", "a\nx\n|bc"},
		{"行尾后面加一行", "a|\nb", "a\nx\nb", "a|\nx\nb"},
		{"文件末尾后面加一行", "a\nb|", "a\nb\nx", "a\nb|\nx"},
		{"光标处插字", "ab|cd", "abXcd", "abX|cd"},
		{"行尾接着写", "ab|\nc", "abX\nc", "abX|\nc"},
		{"换掉的一段里", "one\ntwo|\nthree\nx", "ONE!\nTWO!\nTHREE!\nx", "ONE!\nTWO|!\nTHREE!\nx"},
		{"换掉的一段里，那行变短了", "one\nsecond|\nthree\nx", "ONE\nS\nT\nx", "ONE\nS|\nT\nx"},
		{"换掉的一段里，没那么多行了", "one\ntwo\nthr|ee\nx", "ONE\nx", "ONE|\nx"},
		{"不停在一个字中间", "ab|c\nx", "你好\nx", "|你好\nx"},
		{"前面全删掉", "ab\nc|d", "", "|"},
	} {
		off, before := strings.Index(c.before, "|"), strings.Replace(c.before, "|", "", 1)
		b := NewBuffer(before)
		old := b.Snapshot()
		b.Set(c.now)
		now := b.Snapshot()
		at := now.Since(old).Caret(old, now, off)
		if got := c.now[:at] + "|" + c.now[at:]; got != c.want {
			t.Errorf("%s：%q → %q，要 %q", c.name, c.before, got, c.want)
		}
	}
}
