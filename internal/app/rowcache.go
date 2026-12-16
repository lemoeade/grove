package app

import "slices"

// rowCache 留着一个列表上次算出来的行，和它由哪些东西定（deps，挨个比）：一样就还给同一片。一次跳里列表要看好几遍，
// 几千行时每次重建要一毫秒左右；界面也靠它在不在原处认出没变。读到的东西都是整片换的，deps 里放那一片的指针就够了，
// 原地改的（展开、收起）由改它的地方加一个计数。
type rowCache[T any] struct {
	deps []any
	rows []T
}

func (c *rowCache[T]) get(deps []any, build func() []T) []T {
	if c.deps == nil || !slices.Equal(c.deps, deps) {
		c.deps, c.rows = deps, build()
	}
	return c.rows
}
