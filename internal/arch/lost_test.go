package arch

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"testing"
)

// 指标点名的类型改了名找不到时，Measure 量出 0 的同时记下来（Program.Lost），TestRatchet 靠它报错，
// 不把假的 0 当成“降了”收紧进基线；找得到的不记。
func TestMeasureNotesLostSubjects(t *testing.T) {
	const src = "package x\n\ntype T struct{ a, b int }\n\nfunc (T) M() {}\n"
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	tp, err := (&types.Config{}).Check("x", fset, []*ast.File{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := &Program{Fset: fset, Pkgs: map[string]*Package{"internal/x": {Path: "internal/x", Files: []*ast.File{f}, Types: tp}}}
	saved, sizes := Metrics, Sizes
	t.Cleanup(func() { Metrics, Sizes = saved, sizes })
	Sizes = nil
	Metrics = []Metric{
		{"fields/x.T", "", fieldsOf("internal/x", "T")},
		{"fields/x.Gone", "", fieldsOf("internal/x", "Gone")},
		{"methods/x.Gone", "", methodsOf("internal/x", "Gone")},
		{"fields/y.T", "", fieldsOf("internal/y", "T")},
	}
	got := Measure(p)
	if got["fields/x.T"] != 2 || got["fields/x.Gone"] != 0 {
		t.Fatalf("Measure = %v", got)
	}
	want := map[string][]string{
		"fields/x.Gone":  {"internal/x.Gone"},
		"methods/x.Gone": {"internal/x.Gone"},
		"fields/y.T":     {"internal/y.T"},
	}
	lost := p.Lost()
	if len(lost) != len(want) {
		t.Fatalf("Lost = %v，要 %v", lost, want)
	}
	for k, v := range want {
		if !slices.Equal(lost[k], v) {
			t.Errorf("Lost[%s] = %v，要 %v", k, lost[k], v)
		}
	}
}
