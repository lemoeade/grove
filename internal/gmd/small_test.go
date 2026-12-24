package gmd

import (
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"
)

// inkRows 是 r 里有墨的几行像素：第一行和最后一行（点），没有是 0、0。
func inkRows(tt *wui.Tester, r wui.Rect) (y0, y1 float32) {
	img, s := tt.Image(), scaleOf(tt)
	bg := img.RGBAAt(int(r.X*s), int(r.Y*s))
	first, last := -1, -1
	for y := int(r.Y * s); y < int((r.Y+r.H)*s); y++ {
		for x := int(r.X * s); x < int((r.X+r.W)*s); x++ {
			if c := img.RGBAAt(x, y); absInt(int(c.R)-int(bg.R))+absInt(int(c.G)-int(bg.G))+absInt(int(c.B)-int(bg.B)) > 150 {
				if first < 0 {
					first = y
				}
				last = y
				break
			}
		}
	}
	if first < 0 {
		return 0, 0
	}
	return float32(first) / s, float32(last+1) / s
}

func absInt(v int) int { return max(v, -v) }

// 正文里的脚注号、<sup> 是抬起来的，<sub> 放低，行还是一样高；页底的号和那行字在一条基线上。
func TestRaisedText(t *testing.T) {
	heights := map[string]float32{}
	for name, tail := range map[string]string{"平": "", "脚注": "[^1]", "上标": "<sup>1</sup>", "下标": "<sub>1</sub>"} {
		tt := show(t, "HHHH"+tail+"\n\n下一段\n\n[^1]: HHHH\n", nil, testW, 300, false)
		r := find(t, tt, "下一段")
		heights[name] = r.Y
		if name == "平" {
			continue
		}
		line := wui.Rect{X: 8, Y: 0, W: float32(testW - 16), H: r.Y}
		x0, x1 := ink(tt, line)
		y0, y1 := inkRows(tt, wui.Rect{X: x1 - 3, Y: line.Y, W: 4, H: line.H}) // 最后的 ] 或者 1
		h0, h1 := inkRows(tt, wui.Rect{X: x0 - 1, Y: line.Y, W: 8, H: line.H})
		switch {
		case y1 == 0:
			t.Fatalf("%s：没找到小字", name)
		case name == "下标" && y1 <= h1:
			t.Errorf("下标没放低：小字到 %.1f，字到 %.1f", y1, h1)
		case name != "下标" && (y1 > h1-2 || y0 > h0+1):
			t.Errorf("%s没抬起来：小字 %.1f～%.1f，字 %.1f～%.1f", name, y0, y1, h0, h1)
		}
	}
	for name, y := range heights {
		if y != heights["平"] {
			t.Errorf("%s把行撑高了：下一段在 %.2f，应为 %.2f", name, y, heights["平"])
		}
	}

	tt := show(t, "字[^1]\n\n[^1]: HHHH\n", nil, testW, 300, false)
	num, line := find(t, tt, "1."), find(t, tt, "HHHH")
	_, n1 := inkRows(tt, num)
	_, h1 := inkRows(tt, line)
	if d := n1 - h1; d > 0.5 || d < -0.5 {
		t.Errorf("页底的号和字不在一条基线上：%.1f、%.1f", n1, h1)
	}
}

// 提醒块的标题和正文之间，跟普通的两行一样远。
func TestAlertTitle(t *testing.T) {
	tt := show(t, "> [!NOTE]\n> 正文\\\n> 第二行\n", nil, testW, 300, false)
	title, body := find(t, tt, "Note"), find(t, tt, "正文\n第二行")
	if line := body.H / 2; body.Y+line/2-(title.Y+title.H/2) > line*1.05 {
		t.Errorf("标题到正文 %.1f，一行是 %.1f", body.Y+line/2-(title.Y+title.H/2), line)
	}
}

// 勾选框的名字是那一条的字，改了字跟着变。
func TestTaskNames(t *testing.T) {
	src := wui.NewSignal("- [ ] 买**牛奶**\n- [x] 修 `a.go`\n  - [ ] 里面的\n- 不是任务\n")
	tt := showState(t, func() { View(src, &Options{}) }, testW, 300, false)
	names := func() (out []string) {
		for _, a := range tt.AccessAll() {
			if a.Role == wui.RoleCheckBox {
				out = append(out, a.Name)
			}
		}
		return out
	}
	if got := strings.Join(names(), "|"); got != "买牛奶|修 a.go|里面的" {
		t.Errorf("勾选框的名字：%q", got)
	}
	src.Set("- [ ] 买面包\n")
	tt.Frame()
	if got := strings.Join(names(), "|"); got != "买面包" {
		t.Errorf("改了以后：%q", got)
	}
}
