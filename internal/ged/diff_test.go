package ged

import (
	"strconv"
	"testing"

	"github.com/lemoeade/grove/internal/linediff"
)

// ExpandMore：点箭头露 FoldStep 行，剩的不比它多时整段展开；Dirs 跟着段走。
func TestExpandMore(t *testing.T) {
	var old []string
	for i := range 100 {
		old = append(old, strconv.Itoa(i))
	}
	new := append([]string{}, old...)
	new[60] = "改"
	d := NewDiff()
	d.Set(1, func() ([]string, []string) { return old, new }, nil)
	if r := d.Rows()[0]; r.Kind != Fold || r.N != 57 {
		t.Fatalf("开头：%v", r)
	}
	if up, down := d.Collapse().Dirs(0); up || !down {
		t.Fatalf("开头那段能往哪露：up=%v down=%v", up, down)
	}
	d.Collapse().ExpandMore(0, 1)
	if r := d.Rows()[0]; r.Kind != Fold || r.N != 37 || d.Rows()[1].Old != 37 {
		t.Fatalf("往上露 20 行后：%v %v", r, d.Rows()[1])
	}
	d.Collapse().ExpandMore(0, 1)
	if r := d.Rows()[0]; r.Kind != Fold || r.N != 17 {
		t.Fatalf("再露 20 行后：%v", r)
	}
	d.Collapse().ExpandMore(0, 1) // 剩 17 行，不比 20 多：整段展开
	if r := d.Rows()[0]; r.Kind != Same || r.Old != 0 {
		t.Fatalf("剩的不多时该整段展开：%v", r)
	}
	last := len(d.Rows()) - 1
	if up, down := d.Collapse().Dirs(last); !up || down {
		t.Fatalf("结尾那段能往哪露：up=%v down=%v", up, down)
	}
	if !d.Collapse().ExpandMore(last, 0) || d.Rows()[len(d.Rows())-1].Kind == Fold {
		t.Fatal("整段展开结尾那段")
	}
	if d.Collapse().ExpandMore(0, 0) {
		t.Fatal("不是折叠的行不该展开")
	}
}

// 忽略行首行尾空白：只改了缩进、行尾空格的行算没改，真改了的照旧。
func TestAlignTrim(t *testing.T) {
	old := []string{"func f() {", "if x {", "return 1", "}", "}"}
	new := []string{"func f() {", "\tif x {  ", "\t\treturn 2", "\t}", "}"}
	kinds := func(rows []Row) (n int) {
		for _, r := range rows {
			if r.Kind != Same {
				n++
			}
		}
		return n
	}
	if n := kinds(linediff.Align(old, new)); n != 3 {
		t.Errorf("不忽略空白时改了 3 行，算出 %d", n)
	}
	rows := linediff.AlignTrim(old, new, true)
	if n := kinds(rows); n != 1 || rows[2].Kind != Changed {
		t.Errorf("忽略空白时只改了 return 那行：%v", rows)
	}
	d := NewDiff()
	d.Set(1, func() ([]string, []string) { return old, new }, nil)
	if len(d.Hunks()) != 1 || d.Hunks()[0].NewEnd-d.Hunks()[0].NewStart != 3 {
		t.Fatalf("不忽略：%+v", d.Hunks())
	}
	d.SetIgnoreTrim(true)
	if h := d.Hunks(); len(h) != 1 || h[0].NewStart != 2 || h[0].NewEnd != 3 {
		t.Fatalf("忽略后只剩 return 那一处：%+v", h)
	}
	d.SetIgnoreTrim(false)
	if h := d.Hunks(); h[0].NewEnd-h[0].NewStart != 3 {
		t.Fatalf("关掉后还原：%+v", h)
	}
}

func TestOccurrences(t *testing.T) {
	old := []string{"foo := bar(foo)", "x"}
	new := []string{"foo := bar(foo)", "y foo", "  "}
	d := NewDiff()
	d.Set(1, func() ([]string, []string) { return old, new }, nil)
	d.sel = selection{side: 1, a: pos{0, 0}, b: pos{0, 3}} // 选中新的一边第一行的 foo
	d.occ.text = d.occ.pick()
	if d.occ.text != "foo" {
		t.Fatalf("pick = %q", d.occ.text)
	}
	if got := d.Occurrences(1, 0); len(got) != 1 || got[0] != 11 {
		t.Errorf("同一行里另一处 foo：%v", got)
	}
	if got := d.Occurrences(1, 1); len(got) != 1 || got[0] != 2 {
		t.Errorf("下一行的 foo：%v", got)
	}
	if got := d.Occurrences(0, 0); len(got) != 2 {
		t.Errorf("旧的一边两处都涂：%v", got)
	}
	d.sel = selection{side: 1, a: pos{2, 0}, b: pos{2, 2}} // 全是空白：不涂
	if d.occ.pick() != "" {
		t.Error("全是空白的不该涂别处")
	}
	d.sel = selection{side: 1, a: pos{0, 0}, b: pos{1, 2}} // 跨行：不涂
	if d.occ.pick() != "" {
		t.Error("跨行的不该涂别处")
	}
}
