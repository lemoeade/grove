package app

import "math"

// SplitNode 是二分拆分树的节点（编辑器组 EdNode 和终端分屏 TermNode 共用）：
// 叶子节点存 Leaf（非零值），内部节点沿 Row（左右）或列（上下）拆成 A、B 两半，A 占 Ratio。
type SplitNode[T comparable] struct {
	Leaf  T
	Row   bool
	Ratio float32
	A, B  *SplitNode[T]
}

// isLeaf 报 n 是不是叶子节点。
func (n *SplitNode[T]) isLeaf() bool {
	var zero T
	return n.Leaf != zero
}

// Count 返回树里叶子的个数（零分配）。
func (n *SplitNode[T]) Count() int {
	if n == nil {
		return 0
	}
	if n.isLeaf() {
		return 1
	}
	return n.A.Count() + n.B.Count()
}

// Each 按从左到右、从上到下的顺序对树里每个叶子调用 fn（零分配，顺序同 Leaves）。
func (n *SplitNode[T]) Each(fn func(T)) {
	if n == nil {
		return
	}
	if n.isLeaf() {
		fn(n.Leaf)
		return
	}
	n.A.Each(fn)
	n.B.Each(fn)
}

// Leaves 按从左到右、从上到下的顺序返回树里所有叶子。
func (n *SplitNode[T]) Leaves() []T {
	if n == nil {
		return nil
	}
	out := make([]T, 0, n.Count())
	var walk func(x *SplitNode[T])
	walk = func(x *SplitNode[T]) {
		if x == nil {
			return
		}
		if x.isLeaf() {
			out = append(out, x.Leaf)
			return
		}
		walk(x.A)
		walk(x.B)
	}
	walk(n)
	return out
}

// Find 返回叶子值为 v 的节点，没有为 nil。
func (n *SplitNode[T]) Find(v T) *SplitNode[T] {
	if n == nil {
		return nil
	}
	if n.isLeaf() {
		if n.Leaf == v {
			return n
		}
		return nil
	}
	if l := n.A.Find(v); l != nil {
		return l
	}
	return n.B.Find(v)
}

// Cut 把叶子 v 从树里拿掉，另一半占满两半的位置，返回占过来的那一半；v 是唯一叶子或不在树里时返回 nil。
func (n *SplitNode[T]) Cut(v T) *SplitNode[T] {
	if n == nil || n.isLeaf() {
		return nil
	}
	var zero T
	if v == zero {
		return nil
	}
	for _, kid := range [2]struct{ me, other *SplitNode[T] }{{n.A, n.B}, {n.B, n.A}} {
		if kid.me != nil && kid.me.Leaf == v {
			if kid.other == nil {
				return nil
			}
			*n = *kid.other
			return n
		}
	}
	if s := n.A.Cut(v); s != nil {
		return s
	}
	return n.B.Cut(v)
}

// First 是这一半里最左 / 最上的第一个叶子；树为空时返回零值。
func (n *SplitNode[T]) First() T {
	for n != nil && !n.isLeaf() {
		n = n.A
	}
	if n == nil {
		var zero T
		return zero
	}
	return n.Leaf
}

// Share 是拆分的两半里 A 占的比例（拖缝绑着它）；非法值（NaN / Inf）或不在 (0, 1) 里时先放回一半。
func (n *SplitNode[T]) Share() *float32 {
	if r := float64(n.Ratio); math.IsNaN(r) || math.IsInf(r, 0) || r <= 0 || r >= 1 {
		n.Ratio = 0.5
	}
	return &n.Ratio
}
