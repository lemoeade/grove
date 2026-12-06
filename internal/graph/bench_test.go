package graph

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"
)

// benchDAG 生成 n 个按显示顺序（子在前、父在后）排好的提交，保持大约 lanes 条活跃泳道，
// 并混入常规合并、跨步汇入、octopus 合并与偶发根提交。
func benchDAG(seed int64, n, lanes int) []commit {
	rng := rand.New(rand.NewSource(seed))
	hashes := make([]string, n)
	for i := range n {
		hashes[i] = fmt.Sprintf("%040x", i+1)
	}
	cs := make([]commit, n)
	if lanes <= 1 {
		for i := range n {
			cs[i].hash = hashes[i]
			if i+1 < n {
				cs[i].parents = []string{hashes[i+1]}
			}
		}
		return cs
	}

	branch := make([]int, n)
	for i := range n {
		if i < lanes {
			branch[i] = i // 开头先把所有泳道铺开
		} else {
			branch[i] = rng.Intn(lanes)
		}
	}
	lastSeen := make([]int, lanes)
	prevSeen := make([]int, lanes)
	for b := range lanes {
		lastSeen[b], prevSeen[b] = -1, -1
	}
	for i := n - 1; i >= 0; i-- {
		b := branch[i]
		cs[i].hash = hashes[i]
		var ps []string
		// 主父提交（偶发根提交以触发泳道回收复用）
		if lastSeen[b] >= 0 && rng.Intn(80) != 0 {
			ps = append(ps, hashes[lastSeen[b]])
		}
		// 频繁合并与分叉
		if x := rng.Intn(100); x < 24 {
			extra := 1
			if x < 3 {
				extra = 2 + rng.Intn(2) // octopus 合并
			}
			for range extra {
				b2 := rng.Intn(lanes)
				if b2 == b {
					b2 = (b2 + 1) % lanes
				}
				target := lastSeen[b2]
				if rng.Intn(3) == 0 && prevSeen[b2] >= 0 {
					target = prevSeen[b2] // 指向更远祖先，开新泳道并随后汇入
				}
				if target >= 0 {
					h := hashes[target]
					if !slices.Contains(ps, h) {
						ps = append(ps, h)
					}
				}
			}
		}
		cs[i].parents = ps
		prevSeen[b] = lastSeen[b]
		lastSeen[b] = i
	}
	return cs
}

func BenchmarkGraphNext_5000(b *testing.B) {
	for _, tc := range []struct {
		name  string
		lanes int
	}{
		{"L1", 1},
		{"L20", 20},
		{"L80", 80},
	} {
		cs := benchDAG(42, 5000, tc.lanes)
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				var l Lanes
				rows := make([]Row, 0, len(cs))
				for _, cm := range cs {
					rows = append(rows, l.Next(cm.hash, cm.parents))
				}
				if len(rows) != len(cs) {
					b.Fatal("unexpected row count")
				}
			}
		})
	}
}
