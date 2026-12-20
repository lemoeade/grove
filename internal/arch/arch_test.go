package arch

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "把 baseline.json 里变小了的指标收紧到当前值（只降不升）")

const baselineFile = "baseline.json"

// TestRatchet 是重构的棘轮：Metrics 里的每个指标都不许比 baseline.json 里的大。
// 指标变小了就跑 -update 把基线收紧，免得以后又悄悄涨回去；-update 不会把任何指标调高。
// 真要调高（极少数情况），手改 baseline.json，并在 PR 里写明原因。
// Sizes 里的只写进报告，不比。
func TestRatchet(t *testing.T) {
	if testing.Short() {
		t.Skip("要 go list -export 编整个 module，-short 下跳过")
	}
	p, err := Load(filepath.Join("..", ".."), Checked, WithTests)
	if err != nil {
		t.Fatal(err)
	}
	got := Measure(p)

	base := map[string]int{}
	if b, err := os.ReadFile(baselineFile); err == nil {
		if err := json.Unmarshal(b, &base); err != nil {
			t.Fatalf("%s: %v", baselineFile, err)
		}
	} else if !*update {
		t.Fatalf("没有 %s：先跑 go test ./internal/arch -run TestRatchet -update", baselineFile)
	}

	var report strings.Builder
	changed := false
	// 量的东西改了名、挪走了：量出来的数（多半是 0）是假的
	lost := func(m Metric) bool {
		l := p.Lost()[m.Name]
		if len(l) > 0 {
			t.Errorf("%s 要量的 %s 找不到了（改名、挪走了？）：改 metrics.go / modules.go 里的名字", m.Name, strings.Join(l, "、"))
		}
		return len(l) > 0
	}
	ratcheted := map[string]bool{}
	for _, m := range Metrics {
		ratcheted[m.Name] = true
		g := got[m.Name]
		b, ok := base[m.Name]
		// 假的数别比，更别 -update 收紧进基线让这个指标永远失效。基线已经是 0 的（量的函数删掉了，目标达到）不管
		if (!ok || b > 0) && lost(m) {
			continue
		}
		switch {
		case !ok:
			fmt.Fprintf(&report, "  新指标 %-26s %6d  %s\n", m.Name, g, m.Doc)
			if *update {
				base[m.Name] = g
				changed = true
			} else {
				t.Errorf("%s 不在 %s 里：跑 -update 记下当前值 %d", m.Name, baselineFile, g)
			}
		case g > b:
			t.Errorf("%s 涨了：%d → %d（%s）", m.Name, b, g, m.Doc)
		case g < b:
			fmt.Fprintf(&report, "  降了   %-26s %6d → %d\n", m.Name, b, g)
			if *update {
				base[m.Name] = g
				changed = true
			}
		default:
			fmt.Fprintf(&report, "         %-26s %6d\n", m.Name, g)
		}
	}
	for name := range base {
		if !ratcheted[name] {
			t.Errorf("%s 里的 %s 不是拦着的指标了：从基线里删掉", baselineFile, name)
		}
	}
	report.WriteString("  只报告，不拦：\n")
	for _, m := range Sizes {
		if !lost(m) {
			fmt.Fprintf(&report, "         %-26s %6d\n", m.Name, got[m.Name])
		}
	}
	for _, v := range LayerViolations(p) {
		fmt.Fprintf(&report, "  分层：%s\n", v)
	}
	t.Logf("\n%s", report.String())

	if *update && changed {
		names := make([]string, 0, len(base))
		for n := range base {
			names = append(names, n)
		}
		sort.Strings(names)
		var b strings.Builder
		b.WriteString("{\n")
		for i, n := range names {
			comma := ","
			if i == len(names)-1 {
				comma = ""
			}
			fmt.Fprintf(&b, "  %q: %d%s\n", n, base[n], comma)
		}
		b.WriteString("}\n")
		if err := os.WriteFile(baselineFile, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const (
	layerDocFile  = "../../docs/architecture.md"
	layerDocBegin = "<!-- layers:begin (generated from internal/arch/layers.go: go test ./internal/arch -run TestLayerDoc -update) -->\n"
	layerDocEnd   = "<!-- layers:end -->\n"
)

// TestLayerDoc 看 docs/architecture.md 里的分层表是不是照 layers.go 生成的那份；-update 重写那一段。
func TestLayerDoc(t *testing.T) {
	b, err := os.ReadFile(layerDocFile)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	i, j := strings.Index(doc, layerDocBegin), strings.Index(doc, layerDocEnd)
	if i < 0 || j < i {
		t.Fatalf("%s 里没有分层表的标记（%q … %q）", layerDocFile, strings.TrimSpace(layerDocBegin), strings.TrimSpace(layerDocEnd))
	}
	want := doc[:i+len(layerDocBegin)] + LayerDoc() + doc[j:]
	if want == doc {
		return
	}
	if !*update {
		t.Fatalf("%s 里的分层表和 layers.go 对不上：跑 go test ./internal/arch -run TestLayerDoc -update", layerDocFile)
	}
	if err := os.WriteFile(layerDocFile, []byte(want), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestAppFiles：internal/app 的每个文件（测试不算）正好有一个归属——某个模块的 Files，或拼装层的 CoreFiles；
// 列着的文件都还在。
func TestAppFiles(t *testing.T) {
	owner := map[string]string{}
	place := func(file, who string) {
		if prev, ok := owner[file]; ok {
			t.Errorf("%s 列了两次（%s、%s）", file, prev, who)
		}
		owner[file] = who
	}
	for _, m := range AppModules {
		for _, f := range m.Files {
			place(f, m.Name)
		}
	}
	for _, f := range CoreFiles {
		place(f, "拼装层")
	}
	ents, err := os.ReadDir(filepath.Join("..", "app"))
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, e := range ents {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		have[name] = true
		if _, ok := owner[name]; !ok {
			t.Errorf("internal/app/%s 没有归属：加进 modules.go 里它那个模块的 Files，或 CoreFiles", name)
		}
	}
	for f, who := range owner {
		if !have[f] {
			t.Errorf("%s 列在 %s 里，可没有这个文件了", f, who)
		}
	}
}

// TestModuleDoc：docs/architecture/app.md 里的模块表每一行列的文件就是 modules.go 里那个模块的，拼装层那一段列的就是 CoreFiles。
func TestModuleDoc(t *testing.T) {
	b, err := os.ReadFile("../../docs/architecture/app.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	files := func(text string) []string {
		var out []string
		for _, part := range strings.Split(text, "`") {
			if strings.HasSuffix(part, ".go") && !strings.ContainsAny(part, " /") {
				out = append(out, part)
			}
		}
		sort.Strings(out)
		return out
	}
	same := func(what string, got, want []string) {
		want = append([]string(nil), want...)
		sort.Strings(want)
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("app.md 里 %s 的文件和 modules.go 对不上：\n文档 %v\n代码 %v", what, got, want)
		}
	}
	for _, m := range AppModules {
		if m.Pkg != "" {
			continue
		}
		_, row, ok := strings.Cut(doc, "\n| "+m.Name+" | ")
		if !ok {
			t.Errorf("app.md 的模块表里没有 %s", m.Name)
			continue
		}
		row, _, _ = strings.Cut(row, "\n")
		cols := strings.Split(row, " | ")
		if len(cols) < 2 {
			t.Errorf("app.md 里 %s 那一行读不懂", m.Name)
			continue
		}
		same(m.Name, files(cols[1]), m.Files)
	}
	_, core, ok := strings.Cut(doc, "What stays on `App`")
	core, _, ok2 := strings.Cut(core, "is the composition core")
	if !ok || !ok2 {
		t.Fatal("app.md 里没有拼装层那一段（What stays on `App` … is the composition core）")
	}
	same("拼装层", files(core), CoreFiles)
}
