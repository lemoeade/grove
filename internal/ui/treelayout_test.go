package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 吸顶栈的几何：一个仓库下面四层目录 d1/d2/d3/d4（各带一个文件，不合并），d4 里 40 个文件；
// 一个像素一个像素往下滚，每一帧照上一帧的位置算栈：第一层是仓库、整个栈不过三行高（过渡时被盖着的、从仓库那层后面露出来的一截
// 加起来可以是四层）；钉着的行真的那行不能还露在栈底下（两份都看得见）；前后两帧都钉着的同一行挪不过 1.5（不跳，进去、出来都是）；
// 滚到 d4 的文件里是 [仓库, d3, d4]；d4 的最后一个文件上去以后 d4 那层不在了；到了仓库里的 x 只剩仓库那层。
// 只有一个仓库时没有仓库行：一样，栈是最近的三级目录 [d2, d3, d4]。
func TestStickyLayersGeometry(t *testing.T) {
	t.Run("有仓库行", func(t *testing.T) { stickyScroll(t, true) })
	t.Run("一个仓库", func(t *testing.T) { stickyScroll(t, false) })
}

func stickyScroll(t *testing.T, rooted bool) {
	r := &app.Repo{Name: "deep"}
	var rows []app.TreeRow
	top := -1 // 仓库行是第几行；没有是 -1，d1 就在最外面
	if rooted {
		rows, top = append(rows, app.TreeRow{Repo: r, Root: true, Parent: -1, Row: files.Row{Open: true}}), 0
	}
	dir := ""
	for d := 1; d <= 4; d++ {
		dir += fmt.Sprintf("/d%d", d)
		rows = append(rows, app.TreeRow{Repo: r, Parent: top + d - 1, Row: files.Row{Path: dir[1:], Name: fmt.Sprintf("d%d", d), Depth: d, Dir: true, Open: true}})
	}
	for i := range 40 {
		rows = append(rows, app.TreeRow{Repo: r, Parent: top + 4, Row: files.Row{Path: fmt.Sprintf("%s/g%02d", dir[1:], i), Depth: 5}})
	}
	for d := 4; d >= 1; d-- { // d1/d2/d3/x … x：仓库和 d1…d3 里各一个文件，排在子目录后面
		dir = dir[:len(dir)-3]
		rows = append(rows, app.TreeRow{Repo: r, Parent: top + d - 1, Row: files.Row{Path: strings.TrimPrefix(dir+"/x", "/"), Depth: d}})
	}
	const rowH = 22
	const boxH = 300
	rootH, last4 := float32(26), 5+39 // 仓库行的高（没有是 0）；d4 的最后一个文件
	full := []string{"deep", "d1/d2/d3", "d1/d2/d3/d4"}
	if !rooted {
		rootH, last4, full = 0, last4-1, []string{"d1/d2", "d1/d2/d3", "d1/d2/d3/d4"}

	}
	stackH := rootH + 2*rowH
	if !rooted {
		stackH = 3 * rowH
	}
	type span struct{ y, h float32 }
	spans := map[int]span{} // 列表里的行在哪，列表顶往下算
	name := func(i int) string {
		if uitest.TreeRowIsRepo(rows[i]) {
			return "deep"
		}
		return rows[i].Path
	}
	prev := map[int]float32{}
	sawCap := false
	for s := float32(0); s < 1100; s++ {
		clear(spans)
		first, last, y := -1, -1, 2-s
		for i, row := range rows {
			h := float32(rowH)
			if uitest.TreeRowIsRepo(row) {
				h = rootH
			}
			if y+h > 0 && y < boxH {
				if first < 0 {
					first = i
				}
				last = i
				spans[i] = span{y, h}
			}
			y += h
		}
		if first < 0 {
			break
		}
		layers := stickyLayers(stickyGeom{rows: rows, first: first, last: last, rowH: rowH, rootH: rootH, at: func(i int) (float32, float32, bool) {
			b, ok := spans[i]
			return b.y, b.h, ok
		}})
		desc := ""
		for _, l := range layers {
			desc += fmt.Sprintf(" %s@%.0f", name(l.i), l.y)
		}
		if len(layers) > maxSticky+1 || len(layers) > 0 && rooted && !uitest.TreeRowIsRepo(rows[layers[0].i]) {
			t.Fatalf("滚了 %.0f：栈是%s", s, desc)
		}
		for _, l := range layers {
			if l.y+l.h > stackH+0.5 {
				t.Fatalf("滚了 %.0f：栈比三行高：%s", s, desc)
			}
		}
		if len(layers) == 0 {
			if s > 30 && s < 900 {
				t.Fatalf("滚了 %.0f 栈是空的", s)
			}
			prev = map[int]float32{}
			continue
		}
		end := layers[len(layers)-1].y + layers[len(layers)-1].h
		now := map[int]float32{}
		for _, l := range layers {
			if b, ok := spans[l.i]; ok && b.y+b.h > end+0.5 {
				t.Errorf("滚了 %.0f：%s 钉着，真的那行还露在栈底下（%.0f–%.0f，栈底 %.0f）：%s", s, name(l.i), b.y, b.y+b.h, end, desc)
			}
			if p, ok := prev[l.i]; ok && (l.y-p > 1.5 || p-l.y > 1.5) {
				t.Errorf("滚了 %.0f：%s 那层从 %.1f 跳到 %.1f：%s", s, name(l.i), p, l.y, desc)
			}
			now[l.i] = l.y
		}
		prev = now
		if len(layers) == 3 && name(layers[0].i) == full[0] && name(layers[1].i) == full[1] && name(layers[2].i) == full[2] && layers[2].y == stackH-rowH {
			sawCap = true
		}
		// 滚到 d4 的最后一个文件也上去了：d4 那层不在了
		if b, ok := spans[last4]; ok && b.y+b.h < stackH-rowH {
			for _, l := range layers {
				if name(l.i) == "d1/d2/d3/d4" {
					t.Fatalf("滚了 %.0f：d4 的文件都上去了还钉着 d4：%s", s, desc)
				}
			}
		}
	}
	if !sawCap {
		t.Errorf("滚到 d4 的文件里，栈没出现过 %q", full)
	}
}

// 文件树的尺寸（照 VS Code 量的）：行距 22、每级缩进 10、深 4 级的文件名从 100 起、
// 行里的类型图标在 16 宽的格子里、离名字 6。名字都是 n 开头，墨迹的左边一样。
func TestTreeSizes(t *testing.T) {
	repo := testutil.NewRepo(t, "proj")
	repo.Write("a/n1.cs", "package a\n")
	repo.Write("a/b/n2.cs", "package b\n")
	repo.Write("a/b/c/n3.cs", "package c\n")
	repo.Write("n0.cs", "package main\n")
	repo.Commit("init")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	a.Ed().ShowSidebar(workspace.ModeFiles)
	r := a.Ws.Current()
	a.Tree().EnsureFiles(r)
	wait("文件树", func() bool { return uitest.Files(r).Loaded })
	uitest.Files(r).Reveal("a/b/c/n3.cs")
	tt.Move(700, 400)
	wait("深的文件", func() bool { return tt.HasText("n3.cs") })
	const scale = 2
	tt.SetScale(scale)
	tt.Frame()
	img := tt.Image()
	// ink 是那一行（Find 到的是整行）里的图标和名字两块墨迹（DIP）
	ink := func(name string) (row wui.Rect, badge, text [2]float32) {
		t.Helper()
		row, ok := tt.Find(name)
		if !ok {
			t.Fatalf("找不到 %q：%q", name, tt.Texts())
		}
		bg := img.RGBAAt(int((row.X+row.W-20)*scale), int((row.Y+row.H/2)*scale))
		runs := inkRuns(img, wui.Rect{X: row.X + 1, Y: row.Y + 1, W: row.W - 30, H: row.H - 2}, scale, bg, 3)
		runs = dropGuides(runs, scale)
		if len(runs) != 2 {
			t.Fatalf("%s 那行的墨迹不是图标、名字两块：%v", name, runs)
		}
		span := func(r inkRun) [2]float32 { return [2]float32{float32(r.x0) / scale, float32(r.x1+1) / scale} }
		// 彩色的（默认，树里没有底块，图形往次级色混过）：名字前面那一截按差过 20 量（不扫参考线）
		if !uitest.Settings(a).TreeIconsPlain {
			text := span(runs[1])
			tile := inkRunsOver(img, wui.Rect{X: text[0] - 28, Y: row.Y + 1, W: 27, H: row.H - 2}, scale, bg, 1, 20)
			if len(tile) != 1 {
				t.Fatalf("%s 名字前面不是一块图标：%v", name, tile)
			}
			return row, span(tile[0]), text
		}
		return row, span(runs[0]), span(runs[1])
	}
	// 彩色的（树里没有底块）：图标在 16 宽的格子里居中，格子离名字 Gap 6（加上字形左边那一点）
	if _, b, n := ink("n3.cs"); b[1]-b[0] > 15 || n[0]-b[1] < 6 || n[0]-b[1] > 6+(16-(b[1]-b[0]))/2+1.5 {
		t.Errorf("彩色图标 %.1f–%.1f、名字从 %.1f 起：要在 16 宽的格子里居中、格子离名字 6", b[0], b[1], n[0])
	}
	// 下面量的是线形
	uitest.Settings(a).TreeIconsPlain = true
	a.Prefs().SettingsChanged()
	tt.Frame()
	tt.Frame()
	img = tt.Image()
	r0, _, n0 := ink("n0.cs")
	_, _, n1 := ink("n1.cs")
	r2, _, n2 := ink("n2.cs")
	r3, b3, n3 := ink("n3.cs")
	if n3[0] < 80 || n3[0] > 81.5 { // 只有一个仓库：没有仓库行，第一级从最左边起
		t.Errorf("深 4 级的文件名从 %.1f 起，应该是 80（加上字形左边那一点）", n3[0])
	}
	for _, d := range []float32{n1[0] - n0[0], n3[0] - n2[0]} {
		if d < 9.5 || d > 10.5 {
			t.Errorf("每级缩进 %.1f，应该是 10", d)
		}
	}
	if d := r2.Y - r3.Y; d != treeRowH || r0.H != treeRowH {
		t.Errorf("行距 %.1f、行高 %.1f，应该都是 %d", d, r0.H, treeRowH)
	}
	if w := b3[1] - b3[0]; w > 15 {
		t.Errorf("图标宽 %.1f，放不进 16 的格子", w)
	}
	if gap := n3[0] - b3[1]; gap < 6 || gap > 6+(16-(b3[1]-b3[0]))/2+1.5 {
		t.Errorf("图标离名字 %.1f，应该是图标在 16 的格子里居中，再加 Gap 6", gap)
	}
}

// 页签那一行的按钮一直画着（指针在编辑器里也画），指针进出侧栏时按钮和下面的行都不挪；一个仓库时没有仓库行，第一行就在筛选框下面。
func TestPageToolsStay(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	for _, c := range []struct {
		what, ws string
		row      bool // 有仓库行
	}{{"一个仓库", ws, false}, {"两个仓库", testutil.Workspace(t, root, testutil.NewRepo(t, "other").Root), true}} {
		t.Run(c.what, func(t *testing.T) {
			a, tt, wait := newUI(t, c.ws, "")
			a.Ed().ShowSidebar(workspace.ModeFiles)
			r := a.Ws.Current()
			a.Tree().EnsureFiles(r)
			wait("文件树", func() bool { return uitest.Files(r).Loaded && tt.HasText("a.txt") })
			labels := []string{"新建文件…", "新建文件夹…", "在文件树里显示当前文件", "收起所有目录", "更多", "a.txt"}
			at := func(x, y float32) (out []wui.Rect) {
				t.Helper()
				tt.Move(x, y)
				tt.Frame()
				tt.Frame()
				for _, l := range labels {
					b, ok := tt.Find(l)
					if !ok {
						t.Fatalf("指针在 %.0f,%.0f：没有 %q；%q", x, y, l, tt.Texts())
					}
					out = append(out, b)
				}
				return out
			}
			if out, in := at(700, 400), at(100, 300); !slices.Equal(out, in) {
				t.Errorf("指针进侧栏时挪了：%v → %v", out, in)
			}
			if _, ok := tt.Find("demo（仓库）"); ok != c.row {
				t.Errorf("仓库行画了没有：%v", ok)
			}
		})
	}
}

// 悬停高亮：淡底、实底两种选中样式下，指针下面那行（没选中）都有看得见的底色。
func TestTreeHoverBg(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	a.Ed().ShowSidebar(workspace.ModeFiles)
	r := a.Ws.Current()
	a.Tree().EnsureFiles(r)
	wait("文件树", func() bool { return uitest.Files(r).Loaded && tt.HasText("a.txt") && tt.HasText("u.txt") })
	for _, solid := range []bool{false, true} {
		uitest.Settings(a).SolidSelection = solid
		a.Prefs().SettingsChanged()
		uitest.SetTreeSel(a, -1)
		tt.Move(700, 400)
		tt.Frame()
		tt.Frame()
		hov, ok1 := tt.Find("a.txt")
		ref, ok2 := tt.Find("u.txt")
		if !ok1 || !ok2 {
			t.Fatalf("找不到 a.txt / u.txt：%q", tt.Texts())
		}
		x := hov.X + hov.W - 40 // 行右边空着的地方（状态字母更靠右）
		before := tt.Image().RGBAAt(int(x), int(hov.Y+hov.H/2))
		tt.Move(x, hov.Y+hov.H/2)
		tt.Frame()
		tt.Frame()
		img := tt.Image()
		after, other := img.RGBAAt(int(x), int(hov.Y+hov.H/2)), img.RGBAAt(int(x), int(ref.Y+ref.H/2))
		if d := inkDist(before, after); d < 8 {
			t.Errorf("实底=%v：悬停的行底色 %v，没悬停时 %v，差 %d 看不出来", solid, after, before, d)
		}
		if d := inkDist(after, other); d < 8 {
			t.Errorf("实底=%v：悬停的行 %v 和别的行 %v 差 %d", solid, after, other, d)
		}
	}
}
