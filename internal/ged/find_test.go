package ged

import (
	"strings"
	"testing"
)

// replaceState 是能就地替换的单栏编辑器，开着查找条的替换。
func replaceState(t *testing.T, src string) *Diff {
	t.Helper()
	d, s := editState(t, src, "a.txt")
	d.buf = s.Buf
	d.editable = true
	d.search.OpenReplace()
	return d
}

// TestReplaceAllInSelection：开着“在选区里查找”时全部替换只换选区里的（查找条数的那些），选区的尾跟着挪。
func TestReplaceAllInSelection(t *testing.T) {
	d := replaceState(t, "foo\nfoo ^foo foo|\nfoo")
	d.search.toggleScope()
	d.Find.With = "xyz12"
	d.search.Set("foo")
	if _, total, _ := d.search.Status(); total != 2 {
		t.Fatalf("选区里找到 %d 处", total)
	}
	if n := d.search.ReplaceAll(); n != 2 {
		t.Fatalf("换了 %d 处", n)
	}
	if got := strings.Join(d.lines[1], "\n"); got != "foo\nfoo xyz12 xyz12\nfoo" {
		t.Fatalf("全部替换：%q", got)
	}
	if sc := d.search.scope; sc == nil || sc[0] != (pos{1, 4}) || sc[1] != (pos{1, len("foo xyz12 xyz12")}) {
		t.Errorf("选区没跟着挪：%v", sc)
	}
}

// TestReplaceAllLongLine：一行 lineMax 字节之后的查找看不到，全部替换也不换。
func TestReplaceAllLongLine(t *testing.T) {
	long := strings.Repeat("a", lineMax) + "foo"
	d := replaceState(t, long+"\nfoo|")
	d.Find.With = "x"
	d.search.Set("foo")
	if _, total, _ := d.search.Status(); total != 1 {
		t.Fatalf("找到 %d 处", total)
	}
	if n := d.search.ReplaceAll(); n != 1 {
		t.Fatalf("换了 %d 处", n)
	}
	if d.lines[1][0] != long || d.lines[1][1] != "x" {
		t.Errorf("全部替换：%q", d.lines[1][1])
	}
}

// TestFindCloseForgets：关了查找条，找到的清掉，之后改内容不再重找；再开时照样找。
func TestFindCloseForgets(t *testing.T) {
	d := replaceState(t, "foo foo|")
	d.Find.Text = "foo"
	d.search.Set(d.Find.Text)
	d.search.Close()
	if d.search.q != "" || len(d.search.matches) != 0 {
		t.Fatalf("关了还留着：q %q，%d 处", d.search.q, len(d.search.matches))
	}
	d.search.Open()
	d.search.Set(d.Find.Text)
	if _, total, _ := d.search.Status(); total != 2 {
		t.Errorf("再开找到 %d 处", total)
	}
}
