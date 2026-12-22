package ui

import (
	"fmt"
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// TestEdCompletionsFoldEquivalence 核对 edCompletions 在空前缀、ASCII 大小写、子序列、FilterText 与 Unicode 下的筛选顺序。
func TestEdCompletionsFoldEquivalence(t *testing.T) {
	items := []text.Completion{
		{Label: "formatPrint", Insert: "formatPrint"},
		{Label: "fmtPrintln", Insert: "fmtPrintln"},
		{Label: "otherItem", Insert: "otherItem", FilterText: "FmtPrefix"},
		{Label: "中文函数", Insert: "中文函数"},
		{Label: "unrelated", Insert: "unrelated"},
	}
	labelsOf := func(cs []text.Completion) []string {
		out := make([]string, len(cs))
		for i, c := range cs {
			out[i] = c.Label
		}
		return out
	}

	// 空前缀直接原样返回全部候选项
	d := docs.NewFile("/tmp/test-ui", "main.go")
	uitest.SetBuf(d, text.NewBuffer("\t"))
	d.Select(1, 1)
	uitest.SetCompletions(d, &docs.Completions{Start: 1, Items: items})
	if got := labelsOf(edCompletions(d)); !slices.Equal(got, labelsOf(items)) {
		t.Fatalf("空前缀：%v，要 %v", got, labelsOf(items))
	}

	// ASCII 混合大小写：前缀匹配（fmtPrintln、FilterText=FmtPrefix）在前，子序列匹配（formatPrint）在后
	uitest.SetBuf(d, text.NewBuffer("\tfmtP"))
	d.Select(5, 5)
	uitest.SetCompletions(d, &docs.Completions{Start: 1, Items: items})
	if got := labelsOf(edCompletions(d)); !slices.Equal(got, []string{"fmtPrintln", "otherItem", "formatPrint"}) {
		t.Fatalf("ASCII 筛选：%v", got)
	}

	// 非 ASCII 前缀
	uitest.SetBuf(d, text.NewBuffer("\t中文"))
	d.Select(len("\t中文"), len("\t中文"))
	uitest.SetCompletions(d, &docs.Completions{Start: 1, Items: items})
	if got := labelsOf(edCompletions(d)); !slices.Equal(got, []string{"中文函数"}) {
		t.Fatalf("Unicode 筛选：%v", got)
	}
}

// BenchmarkEdCompletionsFilter 测补全弹层在不同候选规模（200 / 2,000）与空/非空前缀下 edCompletions 的每键筛选开销。
func BenchmarkEdCompletionsFilter(b *testing.B) {
	makeItems := func(n int) []text.Completion {
		items := make([]text.Completion, n)
		for i := range n {
			var label string
			switch i % 10 {
			case 0:
				label = fmt.Sprintf("fmtPrintln_%04d", i)
			case 1:
				label = fmt.Sprintf("formatPrintValue_%04d", i)
			default:
				label = fmt.Sprintf("computeHandlerItem_%04d", i)
			}
			items[i] = text.Completion{
				Label:  label,
				Insert: label,
				Detail: "func()",
				Kind:   text.CompletionFunction,
			}
		}
		return items
	}

	cases := []struct {
		name   string
		count  int
		prefix string
	}{
		{"200_Empty", 200, ""},
		{"200_Prefix", 200, "fmtP"},
		{"2000_Empty", 2000, ""},
		{"2000_Prefix", 2000, "fmtP"},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			d := docs.NewFile("/tmp/bench-ui", "main.go")
			uitest.SetBuf(d, text.NewBuffer("package main\n\nfunc main() {\n\t"+tc.prefix+"\n}\n"))
			start := len("package main\n\nfunc main() {\n\t")
			cur := start + len(tc.prefix)
			d.Select(cur, cur)

			cl := &docs.Completions{Start: start, Items: makeItems(tc.count)}
			uitest.SetCompletions(d, cl)
			v := edViewOf(d)

			b.ReportAllocs()
			b.ResetTimer()
			sink := 0
			for range b.N {
				// 忘掉记着的那份，模拟每次按键后的实时筛选
				v.compl = complMemo{}
				got := edCompletions(d)
				sink += len(got)
			}
			if sink == 0 {
				b.Fatal("unexpected zero sink")
			}
		})
	}
}

// 名字里打了的字加粗：连着出现的优先（不标前面散着的），没有连着的就按顺序一个个标，凑不齐的不标。
func TestComplHits(t *testing.T) {
	for _, c := range []struct {
		label, typed string
		want         []int
	}{
		{"getContext", "", nil},
		{"getContext", "GET", []int{0, 1, 2}},
		{"getContext", "text", []int{6, 7, 8, 9}},
		{"getContext", "gc", []int{0, 3}},
		{"中文函数", "函", []int{6}},
		{"otherItem", "fmt", nil},
	} {
		if got := complHits(c.label, c.typed); !slices.Equal(got, c.want) {
			t.Errorf("complHits(%q, %q) = %v，要 %v", c.label, c.typed, got, c.want)
		}
	}
}
