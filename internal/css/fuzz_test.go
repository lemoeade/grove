package css

import (
	"math"
	"testing"
)

// FuzzCSSCompute 对样式表解析、声明解析、长度/轨道/颜色解析及 Compute 做模糊测试，
// 确保任意恶意输入都不会 panic、死循环或产出 NaN/Inf 字号。
func FuzzCSSCompute(f *testing.F) {
	f.Add(`:root { --a: var(--b); --b: var(--a) } p.x#i:is(.y, #z) { color: var(--a, red); font-weight: NaN; flex: Inf }`, `width: 3e38in; content: "{}"`)
	f.Add(`:root { --v: va; --r: r(--x); --x: var(--v)var(--r) } p::before { content: "var(--x)" }`, `--x: var(--x)`)
	f.Add(`div > p:nth-child(2n+1):not(.a, .b) { grid-template-columns: repeat(1000, -1fr); margin: 1px 2px }`, `font-size: 2rem`)
	f.Add(`/* unclosed`, `color: rgb(1, 2, 3) !important`)

	f.Fuzz(func(t *testing.T, sheetSrc, inlineSrc string) {
		if len(sheetSrc) > 16<<10 || len(inlineSrc) > 4<<10 {
			return
		}
		sh := ParseSheet(sheetSrc)
		decls := ParseDecls(inlineSrc)
		_, _ = ParseLength(inlineSrc)
		_, _ = ParseTracks(inlineSrc)
		_, _ = ParseColor(inlineSrc)

		leaf := el("p", "id=i class=x data-k=v")
		sib := el("span", "class=y")
		root := el("div", "id=root", sib, leaf)

		rSt := Compute(sh, root, "", nil, nil, 16)
		lSt := Compute(sh, leaf, "", decls, rSt, 16)
		if px := lSt.FontPx(); math.IsNaN(float64(px)) || math.IsInf(float64(px), 0) || px < 0 {
			t.Fatalf("非法 FontPx: %v", px)
		}
		if sh.HasPseudo() {
			_ = Compute(sh, leaf, "before", nil, lSt, 16)
			_ = Compute(sh, leaf, "after", nil, lSt, 16)
		}
	})
}
