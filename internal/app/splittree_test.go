package app

import (
	"math"
	"slices"
	"testing"
)

// TestSplitNode 验证通用 SplitNode[T] 的 Leaves / Count / Find / Cut / First / Share（含 NaN/Inf）及 TermTab.PaneCount。
func TestSplitNode(t *testing.T) {
	var nilNode *SplitNode[int]
	if nilNode.Count() != 0 || nilNode.Leaves() != nil || nilNode.Find(1) != nil || nilNode.Cut(1) != nil || nilNode.First() != 0 {
		t.Fatal("nil SplitNode 方法应安全返回零值")
	}

	g1, g2, g3 := &Group{sel: -1}, &Group{sel: -1}, &Group{sel: -1}
	root := &EdNode{
		Row:   true,
		Ratio: 0.4,
		A:     &EdNode{Leaf: g1},
		B: &EdNode{
			Row:   false,
			Ratio: 0.6,
			A:     &EdNode{Leaf: g2},
			B:     &EdNode{Leaf: g3},
		},
	}

	if got := root.Count(); got != 3 {
		t.Fatalf("Count = %d，期望 3", got)
	}
	if got := root.Leaves(); !slices.Equal(got, []*Group{g1, g2, g3}) {
		t.Fatalf("Leaves = %v，期望 [g1 g2 g3]", got)
	}
	if root.First() != g1 {
		t.Fatalf("First = %v，期望 g1", root.First())
	}
	if root.Find(g2) != root.B.A || root.Find(nil) != nil || root.Find(&Group{}) != nil {
		t.Fatal("Find 未准确找到或误匹配了不存在 / nil 叶子")
	}
	if root.Cut(nil) != nil {
		t.Fatal("Cut(nil) 不应改动内部节点")
	}

	// Share 夹住 NaN / Inf / 越界值
	for _, bad := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), 0, 1, -1, 2} {
		n := &EdNode{Ratio: bad}
		if got := *n.Share(); got != 0.5 {
			t.Errorf("Share(%v) = %v，期望 0.5", bad, got)
		}
	}
	valid := &EdNode{Ratio: 0.35}
	if got := *valid.Share(); got != 0.35 {
		t.Errorf("合法 Share = %v，期望 0.35", got)
	}

	// Cut 拿掉 g2 后 B 被 g3 顶替，再拿掉 g1 后 root 变成唯一叶子 g3，继续 Cut 返回 nil
	if s := root.Cut(g2); s == nil || s.Leaf != g3 || root.Count() != 2 || !slices.Equal(root.Leaves(), []*Group{g1, g3}) {
		t.Fatalf("Cut(g2) 后不对：count=%d leaves=%v", root.Count(), root.Leaves())
	}
	if s := root.Cut(g1); s == nil || s.Leaf != g3 || root.Count() != 1 || root.First() != g3 {
		t.Fatalf("Cut(g1) 后不对：count=%d first=%v", root.Count(), root.First())
	}
	if root.Cut(g3) != nil {
		t.Fatal("唯一叶子 Cut 应返回 nil")
	}

	// TermTab.PaneCount 零分配且与 Panes() 数量一致
	p1, p2 := &TermPane{ID: 1}, &TermPane{ID: 2}
	tab := &TermTab{Root: &TermNode{Row: true, Ratio: 0.5, A: &TermNode{Leaf: p1}, B: &TermNode{Leaf: p2}}}
	if tab.PaneCount() != 2 || len(tab.Panes()) != 2 {
		t.Fatalf("PaneCount=%d len(Panes)=%d", tab.PaneCount(), len(tab.Panes()))
	}
}
