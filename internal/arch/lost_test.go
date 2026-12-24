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
	saved := Metrics
	t.Cleanup(func() { Metrics = saved })
	methods := func(pkg, name string) func(*Program) int {
		return func(p *Program) int {
			if n := named(p, pkg, name); n != nil {
				return n.NumMethods()
			}
			return 0
		}
	}
	Metrics = []Metric{
		{"x.T", "", methods("internal/x", "T")},
		{"x.Gone", "", methods("internal/x", "Gone")},
		{"y.T", "", methods("internal/y", "T")},
	}
	got := Measure(p)
	if got["x.T"] != 1 || got["x.Gone"] != 0 {
		t.Fatalf("Measure = %v", got)
	}
	want := map[string][]string{
		"x.Gone": {"internal/x.Gone"},
		"y.T":    {"internal/y.T"},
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
