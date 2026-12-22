package ged

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/linediff"
)

// ExpandMore：点箭头露 FoldStep 行，露完剩的不够再折时整段展开；Dirs 跟着段走。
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
	d.Collapse().ExpandMore(0, 1) // 剩 17 行，不够再露 20 行：整段展开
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

// 有箭头（steps）的折叠，点箭头一定还剩一条折叠；没有箭头的点哪都是整段展开。
func TestFoldSteps(t *testing.T) {
	for _, hidden := range []int{linediff.FoldMin, FoldStep + linediff.FoldMin - 1, FoldStep + linediff.FoldMin} {
		var old []string
		for i := range hidden + Context {
			old = append(old, strconv.Itoa(i))
		}
		old = append(old, "尾")
		new := slices.Clone(old)
		new[len(new)-1] = "改"
		d := NewDiff()
		d.Set(1, func() ([]string, []string) { return old, new }, nil)
		if r := d.Rows()[0]; r.Kind != Fold || r.N != hidden {
			t.Fatalf("藏 %d 行：开头是 %v", hidden, r)
		}
		d.Collapse().ExpandMore(0, 1)
		if left := d.Rows()[0].Kind == Fold; left != steps(hidden) {
			t.Errorf("藏 %d 行，点一下箭头后还折着 = %v，steps = %v", hidden, left, steps(hidden))
		}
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

// 很长的行只比前 lineMax 个字节里哪些词改了；算过的留太多时清掉。
func TestChangedWordsLimits(t *testing.T) {
	d := NewDiff()
	prefix := strings.Repeat("a", lineMax)
	old := []string{prefix + "OLD_TAIL"}
	cur := []string{prefix + "NEW_TAIL"}
	d.update(old, cur)
	// lineMax 之后的不同截断后相同，词级差异为空
	if ws := d.wordsOf(d.row(0)); len(ws[0]) != 0 || len(ws[1]) != 0 {
		t.Errorf("超过 lineMax 的尾部不应参与词级差异：%v", ws)
	}
	// 超过 2000 条时触发清理，不会无限增长
	const n = 2200
	o2, c2 := make([]string, n), make([]string, n)
	for i := range n {
		o2[i] = "foo " + strconv.Itoa(i)
		c2[i] = "bar " + strconv.Itoa(i)
	}
	d2 := NewDiff()
	d2.update(o2, c2)
	for i := range n {
		d2.wordsOf(d2.row(i))
	}
	if len(d2.words) > 2001 {
		t.Errorf("d.words 未封顶：%d", len(d2.words))
	}
}
