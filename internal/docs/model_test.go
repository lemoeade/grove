package docs

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/text"
)

// diffRevs 和逐字节比的结果一样（随机改一段，块边界两边都试）。
func TestDiffRevs(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	naive := func(a, b string) rebase {
		pre := 0
		for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
			pre++
		}
		suf := 0
		for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
			suf++
		}
		return rebase{pre: pre, oldEnd: len(a) - suf, newEnd: len(b) - suf}
	}
	for i := range 300 {
		n := r.IntN(200)
		if i%10 == 0 {
			n = 64<<10 + r.IntN(70<<10)
		}
		var b strings.Builder
		for range n {
			b.WriteByte("ab\n"[r.IntN(3)])
		}
		old := b.String()
		s := r.IntN(len(old) + 1)
		e := s + r.IntN(len(old)-s+1)
		now := old[:s] + strings.Repeat("ba", r.IntN(3)) + old[e:]
		if got, want := diffRevs(StringRev(old), StringRev(now)), naive(old, now); got != want {
			t.Fatalf("#%d：得到 %+v，应为 %+v", i, got, want)
		}
	}
}

// 缓冲区被别处改了（格式化、撤销、语言服务器）：前面的光标不动，后面的跟着挪，被改掉的那段里的夹进改了的那段。
func TestModelFollowsEdits(t *testing.T) {
	d := &Doc{Document: &Document{Buf: text.NewBuffer("hello world\nsecond line\n")}}
	d.SetSelections(text.Selection{Anchor: 2, Head: 2}, text.Selection{Anchor: 12, Head: 18}) // "second"
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: ">> "})
	got := d.Selections()
	if got[0] != (text.Selection{Anchor: 5, Head: 5}) || got[1] != (text.Selection{Anchor: 15, Head: 21}) {
		t.Fatalf("前面插了字：%+v", got)
	}
	if d.Selection() != got[1] || d.Caret() != 21 {
		t.Errorf("主选择是最后设的那个：%+v %d", d.Selection(), d.Caret())
	}
	d.Buf.Edit(text.Edit{Start: 3, End: 14, Text: "X"}) // "hello world" 换成 X：里面的光标夹进 X 那段
	if got := d.Selections(); got[0] != (text.Selection{Anchor: 4, Head: 4}) || got[1] != (text.Selection{Anchor: 5, Head: 11}) {
		t.Fatalf("删掉一段：%+v", got)
	}
	d.Buf.Reset("")
	if got := d.Selections(); got[0] != (text.Selection{}) || got[1] != (text.Selection{}) {
		t.Fatalf("清空：%+v", got)
	}
}

// Insert：每个选择都换掉，一步撤销；行数和选择数一样时一个选择一行；只读时不改。
func TestModelInsert(t *testing.T) {
	d := &Doc{Document: &Document{Buf: text.NewBuffer("ab cd")}}
	d.SetSelections(text.Selection{Anchor: 0, Head: 2}, text.Selection{Anchor: 3, Head: 5})
	if d.SelectedText() != "ab\ncd" {
		t.Fatalf("选中的字 %q", d.SelectedText())
	}
	d.Insert("1\n2")
	if got := d.Buf.String(); got != "1 2" {
		t.Fatalf("一个选择一行：%q", got)
	}
	if got := d.Selections(); got[0] != (text.Selection{Anchor: 1, Head: 1}) || got[1] != (text.Selection{Anchor: 3, Head: 3}) {
		t.Fatalf("光标落在换上的字后面：%+v", got)
	}
	d.Insert("zz")
	if got := d.Buf.String(); got != "1zz 2zz" {
		t.Fatalf("每处贴整段：%q", got)
	}
	if !d.Exec(text.Undo) || d.Buf.String() != "1 2" {
		t.Fatalf("撤一步：%q", d.Buf.String())
	}
	d.SetReadOnly(true)
	d.Insert("no")
	if d.Exec(text.Undo) || d.Buf.String() != "1 2" {
		t.Fatalf("只读：%q", d.Buf.String())
	}
	d.Exec(text.SelectAll)
	if d.Selection() != (text.Selection{Anchor: 0, Head: 3}) {
		t.Errorf("全选：%+v", d.Selection())
	}
}

// 诊断按给的那一版文字算，之后的编辑挪它们；整个在被改掉那段里的丢掉。
func TestModelDiagnostics(t *testing.T) {
	src := "aa bb cc"
	d := &Doc{Document: &Document{Buf: text.NewBuffer(src)}}
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "x"}) // 检查跑的时候又打了字
	d.SetDiagnostics(StringRev(src), []text.Diagnostic{{Start: 0, End: 2, Message: "a"}, {Start: 3, End: 5, Message: "b"}, {Start: 6, End: 8, Message: "c"}})
	ds := d.Diagnostics()
	if len(ds) != 3 || d.Buf.Slice(ds[0].Start, ds[0].End) != "aa" || d.Buf.Slice(ds[2].Start, ds[2].End) != "cc" {
		t.Fatalf("按跑那一刻的文字算：%+v", ds)
	}
	d.Buf.Edit(text.Edit{Start: 3, End: 7, Text: "QQ"}) // 把 " bb " 换掉
	ds = d.Diagnostics()
	if len(ds) != 2 || ds[0].Message != "a" || d.Buf.Slice(ds[1].Start, ds[1].End) != "cc" {
		t.Fatalf("改掉 bb：%+v（%q）", ds, d.Buf.String())
	}
	d.SetDiagnostics(d.Buf.Snapshot(), nil)
	if len(d.Diagnostics()) != 0 {
		t.Error("清空")
	}
}

// splitChunkRev 故意把字符串切成极小且不等长的块，用来压测 diffChunkRevs 在跨块与 UTF-8 字符中间边界上的正确性。
type splitChunkRev struct {
	s    string
	step int
}

func (r splitChunkRev) Len() int                    { return len(r.s) }
func (r splitChunkRev) Slice(start, end int) string { return r.s[start:end] }
func (r splitChunkRev) Chunks(start, end int, fn func(string) bool) {
	start = max(0, min(start, len(r.s)))
	end = max(start, min(end, len(r.s)))
	step := max(1, r.step)
	for p := start; p < end; {
		e := min(p+step, end)
		if !fn(r.s[p:e]) {
			return
		}
		p = e
	}
}

// sliceOnlyRev 只实现 Revision（不实现 Chunks），用来测试 diffRevsSlice 兜底路径。
type sliceOnlyRev string

func (s sliceOnlyRev) Len() int                    { return len(s) }
func (s sliceOnlyRev) Slice(start, end int) string { return string(s)[start:end] }

// TestDiffRevsUTF8AndBoundaries 压测多字节 UTF-8、块边界、跨叶绳子与三条 diffRevs 路径完全一致，并确认 diffSnapRevs 零分配。
func TestDiffRevsUTF8AndBoundaries(t *testing.T) {
	cases := []struct {
		name     string
		old, now string
	}{
		{"空对空", "", ""},
		{"空对非空", "", "中文😀"},
		{"非空对空", "中文😀", ""},
		{"完全相同", "hello 中😀文 world", "hello 中😀文 world"},
		{"同首字节三字节字", "a中b", "a人b"},
		{"同尾字节两字节字", "aéx", "a©x"},
		{"首尾字节全同三字节字", "a一b", "a什b"},
		{"前三字节全同四字节表情", "x😀y", "x😁y"},
		{"前插多字节", "中文", "前面中文"},
		{"后插多字节", "中文", "中文后面"},
		{"中间删多字节", "a中😀b", "ab"},
		{"跨64KB边界同首字节", strings.Repeat("a", 64<<10-1) + "中" + strings.Repeat("b", 64<<10-1),
			strings.Repeat("a", 64<<10-1) + "人" + strings.Repeat("b", 64<<10-1)},
		{"跨64KB边界四字节表情", strings.Repeat("x", 64<<10-2) + "😀" + strings.Repeat("y", 64<<10+17),
			strings.Repeat("x", 64<<10-2) + "😁" + strings.Repeat("y", 64<<10+17)},
	}
	checkUTF8Bounds := func(t *testing.T, name, old, now string, r rebase) {
		t.Helper()
		if r.pre < 0 || r.pre > len(old) || r.pre > len(now) {
			t.Fatalf("%s: pre 越界 %+v", name, r)
		}
		if r.oldEnd < r.pre || r.oldEnd > len(old) || r.newEnd < r.pre || r.newEnd > len(now) {
			t.Fatalf("%s: end 越界 %+v", name, r)
		}
		if old[:r.pre] != now[:r.pre] {
			t.Fatalf("%s: 前缀不相等 %+v", name, r)
		}
		if old[r.oldEnd:] != now[r.newEnd:] {
			t.Fatalf("%s: 后缀不相等 %+v", name, r)
		}
		if r.pre < len(old) && !utf8.RuneStart(old[r.pre]) {
			t.Fatalf("%s: pre 劈在 old 字符中间 %+v", name, r)
		}
		if r.pre < len(now) && !utf8.RuneStart(now[r.pre]) {
			t.Fatalf("%s: pre 劈在 now 字符中间 %+v", name, r)
		}
		if r.oldEnd < len(old) && !utf8.RuneStart(old[r.oldEnd]) {
			t.Fatalf("%s: oldEnd 劈在 old 字符中间 %+v", name, r)
		}
		if r.newEnd < len(now) && !utf8.RuneStart(now[r.newEnd]) {
			t.Fatalf("%s: newEnd 劈在 now 字符中间 %+v", name, r)
		}
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := diffRevs(sliceOnlyRev(tc.old), sliceOnlyRev(tc.now))
			checkUTF8Bounds(t, tc.name+"/slice", tc.old, tc.now, want)

			// Snapshot vs Snapshot
			bo, bn := text.NewBuffer(tc.old), text.NewBuffer(tc.now)
			if got := diffRevs(bo.Snapshot(), bn.Snapshot()); got != want {
				t.Fatalf("Snapshot = %+v, want %+v", got, want)
			}
			// StringRev vs Snapshot
			if got := diffRevs(StringRev(tc.old), bn.Snapshot()); got != want {
				t.Fatalf("StringRev->Snapshot = %+v, want %+v", got, want)
			}
			// 极端小块（1、2、3、7 字节）把多字节 UTF-8 从中间劈开
			if len(tc.old) < 4096 {
				for _, steps := range [][2]int{{1, 1}, {1, 2}, {2, 3}, {3, 5}} {
					got := diffRevs(splitChunkRev{tc.old, steps[0]}, splitChunkRev{tc.now, steps[1]})
					if got != want {
						t.Fatalf("splitChunkRev(%v) = %+v, want %+v", steps, got, want)
					}
				}
			}
		})
	}

	// 随机含多字节 UTF-8 的编辑，验证多叶绳子 + MoveDiagnostics
	r := rand.New(rand.NewPCG(19, 23))
	pieces := []string{"a", "中", "人", "一", "什", "é", "©", "😀", "😁", "\n"}
	for iter := range 200 {
		var sb strings.Builder
		for range 1 + r.IntN(80) {
			sb.WriteString(pieces[r.IntN(len(pieces))])
		}
		oldStr := sb.String()
		buf := text.NewBuffer(oldStr)
		// 拆出若干绳块
		oldSnap := buf.Snapshot()
		// 在合法字符边界做 1-3 次随机编辑
		for range 1 + r.IntN(3) {
			s := buf.String()
			var offs []int
			for i := range s {
				offs = append(offs, i)
			}
			offs = append(offs, len(s))
			a := offs[r.IntN(len(offs))]
			b := offs[r.IntN(len(offs))]
			if a > b {
				a, b = b, a
			}
			buf.Edit(text.Edit{Start: a, End: b, Text: pieces[r.IntN(len(pieces))]})
		}
		nowSnap := buf.Snapshot()
		nowStr := nowSnap.String()
		got := diffRevs(oldSnap, nowSnap)
		want := diffRevs(sliceOnlyRev(oldStr), sliceOnlyRev(nowStr))
		if got != want {
			t.Fatalf("#%d: diffRevs(snap) = %+v, want %+v", iter, got, want)
		}
		checkUTF8Bounds(t, "rand", oldStr, nowStr, got)
		if got2 := diffRevs(splitChunkRev{oldStr, 2}, splitChunkRev{nowStr, 3}); got2 != want {
			t.Fatalf("#%d: splitChunkRev = %+v, want %+v", iter, got2, want)
		}
		ds := MoveDiagnostics(buf, oldSnap, []text.Diagnostic{{Start: 0, End: len(oldStr), Message: "m"}})
		for _, g := range ds {
			if g.Start < 0 || g.End > len(nowStr) || g.Start > g.End {
				t.Fatalf("#%d: MoveDiagnostics 越界 %+v", iter, g)
			}
		}
	}

	// 验证 diffSnapRevs 在大快照上零分配
	big := strings.Repeat("func foo(x int) int { return x + 1 }\n", 5000)
	buf := text.NewBuffer(big)
	oldSnap := buf.Snapshot()
	mid := len(big) / 2
	buf.Edit(text.Edit{Start: mid, End: mid + 1, Text: "Z"})
	nowSnap := buf.Snapshot()
	if got := diffSnapRevs(oldSnap, nowSnap); got.pre != mid || got.oldEnd != mid+1 || got.newEnd != mid+1 {
		t.Fatalf("大快照 diffSnapRevs = %+v", got)
	}
	if allocs := testing.AllocsPerRun(10, func() { _ = diffSnapRevs(oldSnap, nowSnap) }); allocs != 0 {
		t.Errorf("diffSnapRevs 分配了 %.1f 次，期望 0 次", allocs)
	}
}
