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

// TestRatchet 是重构的棘轮：每个指标都不许比 baseline.json 里的大。
// 指标变小了就跑 -update 把基线收紧，免得以后又悄悄涨回去；-update 不会把任何指标调高。
// 真要调高（极少数情况），手改 baseline.json，并在 PR 里写明原因。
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
	for _, m := range Metrics {
		g := got[m.Name]
		b, ok := base[m.Name]
		if lost := p.Lost()[m.Name]; len(lost) > 0 && (!ok || b > 0) {
			// 量的东西改了名、挪走了：量出来的数（多半是 0）是假的，别比，更别 -update 收紧进基线让这个指标永远失效。
			// 基线已经是 0 的（量的函数删掉了，目标达到）不管
			t.Errorf("%s 要量的 %s 找不到了（改名、挪走了？）：改 metrics.go / modules.go 里的名字", m.Name, strings.Join(lost, "、"))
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
		if _, ok := got[name]; !ok {
			t.Errorf("%s 里的 %s 已经不是指标了：从基线里删掉", baselineFile, name)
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
