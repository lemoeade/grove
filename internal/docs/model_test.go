package docs

import (
	"math/rand/v2"
	"strings"
	"testing"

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
