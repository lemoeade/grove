package problems

import (
	"path/filepath"
	"testing"
)

// rows 是 n 条只差行号的问题。
func rows(n int) []Problem {
	ps := make([]Problem, n)
	for i := range ps {
		ps[i] = Problem{Line: i + 1, Msg: "x"}
	}
	return ps
}

// countOf 是来源 lang 下文件 rel 留着的问题数（所有仓库）。
func countOf(p *State, lang, rel string) int {
	n := 0
	for s, qs := range p.sets {
		for _, q := range qs {
			if s.lang == lang && q.Rel == rel {
				n++
			}
		}
	}
	return n
}

// 到了上限，刚报的文件优先：腾掉别的文件（按仓库、文件倒着整个拿掉），而不是把新报的截没。
func TestReplaceFileCap(t *testing.T) {
	const lang, limit = "lsp:x", 10
	a, b := lintSet{"/r/a", lang}, lintSet{"/r/b", lang}
	other := lintSet{"/r/a", "lsp:y"}
	p := &State{}
	p.replaceFile(a, "a1.go", rows(4), limit)
	p.replaceFile(a, "a2.go", rows(3), limit)
	p.replaceFile(b, "b1.go", rows(3), limit)
	p.replaceFile(other, "a1.go", rows(5), limit) // 别的来源不占这个来源的额度
	if n := countOf(p, lang, "b1.go"); n != 3 {
		t.Fatalf("b1.go = %d, want 3", n)
	}

	// 新文件报 2 条：总数 12 > 10，倒着第一个是 /r/b 的 b1.go，整个腾掉
	changed, ev := p.replaceFile(a, "a3.go", rows(2), limit)
	if !changed {
		t.Fatal("changed = false")
	}
	if n := countOf(p, lang, "a3.go"); n != 2 {
		t.Fatalf("new file a3.go = %d, want 2 (it must not be dropped at the cap)", n)
	}
	if n := countOf(p, lang, "b1.go"); n != 0 || !ev[filepath.Join("/r/b", "b1.go")] || len(ev) != 1 {
		t.Fatalf("b1.go = %d, evicted %v; want b1.go evicted", n, ev)
	}
	if countOf(p, lang, "a1.go") != 4 || countOf(p, lang, "a2.go") != 3 || countOf(p, "lsp:y", "a1.go") != 5 {
		t.Fatalf("other files changed: %v", p.sets)
	}

	// 已有的文件变多：腾倒着最后的 a3.go（2 条）还不够，再腾 a2.go
	_, ev = p.replaceFile(a, "a1.go", rows(8), limit)
	if n := countOf(p, lang, "a1.go"); n != 8 {
		t.Fatalf("growing a1.go = %d, want 8", n)
	}
	if !ev[filepath.Join("/r/a", "a3.go")] || !ev[filepath.Join("/r/a", "a2.go")] || len(ev) != 2 {
		t.Fatalf("evicted %v, want a3.go and a2.go", ev)
	}

	// 一个文件自己就超过上限时才截它
	p.replaceFile(b, "big.go", rows(limit+5), limit)
	if n := countOf(p, lang, "big.go"); n != limit {
		t.Fatalf("big.go = %d, want %d", n, limit)
	}
	total := 0
	for s, qs := range p.sets {
		if s.lang == lang {
			total += len(qs)
		}
	}
	if total != limit {
		t.Fatalf("total = %d, want %d", total, limit)
	}

	// 清空一个文件：没有腾别的
	if changed, ev := p.replaceFile(b, "big.go", nil, limit); !changed || ev != nil || countOf(p, lang, "big.go") != 0 {
		t.Fatalf("clearing: changed=%v evicted=%v", changed, ev)
	}
	if changed, _ := p.replaceFile(b, "big.go", nil, limit); changed {
		t.Fatal("clearing again changed")
	}
}
