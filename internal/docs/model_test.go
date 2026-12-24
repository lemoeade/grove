package docs

import (
	"testing"

	"github.com/lemoeade/grove/internal/text"
)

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
	at := d.Buf.Snapshot()
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "x"}) // 检查跑的时候又打了字
	d.SetDiagnostics(at, []text.Diagnostic{{Start: 0, End: 2, Message: "a"}, {Start: 3, End: 5, Message: "b"}, {Start: 6, End: 8, Message: "c"}})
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

// 一次改了好几处（保存时去行尾空白、格式化），两处中间的光标和诊断停在原来的字上，不跟着头一处少的字数漂。
func TestModelManyPlaces(t *testing.T) {
	src := "aa   \nbb\ncaret\ncc\ndd   \n"
	d := &Doc{Document: &Document{Buf: text.NewBuffer(src)}}
	d.Select(12, 12)
	d.SetDiagnostics(d.Buf.Snapshot(), []text.Diagnostic{{Start: 9, End: 14, Message: "m"}})
	d.Buf.Edit(text.Edit{Start: 2, End: 5}, text.Edit{Start: 20, End: 23})
	if got := d.Buf.String(); got != "aa\nbb\ncaret\ncc\ndd\n" {
		t.Fatalf("去掉行尾空白：%q", got)
	}
	if got := d.Caret(); got != 9 {
		t.Errorf("光标在 %d，要 9（caret 的 r 后面）", got)
	}
	if ds := d.Diagnostics(); len(ds) != 1 || d.Buf.Slice(ds[0].Start, ds[0].End) != "caret" {
		t.Errorf("诊断是 %+v，要盖住 caret", ds)
	}
}
