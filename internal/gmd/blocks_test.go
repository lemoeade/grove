package gmd

import (
	"image"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// 块对着源码的哪一段、在窗口的哪里；源码改了，还在的块还是它、位置跟着挪。
func TestBlocks(t *testing.T) {
	src := "# One\n\ntext[^n]\n\n- a\n- b\n\n[^n]: note\n\n## Two\n\nlast\n"
	sig := wui.NewSignal(src)
	var bs Blocks
	var hooked []Block
	o := &Options{Block: func(d *parser.Document, i int) bool {
		if d.Block(i).Parent == 0 {
			hooked = append(hooked, Here())
		}
		return false
	}}
	tt := wui.NewTester(func() { _, bs = ViewBlocks(sig, o) }, float32(testW), 600)
	tt.Frame()

	texts := func() (out []string) {
		for b := range bs.All() {
			start, next, _ := b.Span()
			out = append(out, strings.TrimSpace(sig.Peek()[start:next]))
		}
		return out
	}
	want := []string{"# One", "text[^n]", "- a\n- b", "## Two", "last"}
	if got := texts(); !slices.Equal(got, want) {
		t.Fatalf("块：%q", got)
	}
	if all := slices.Collect(bs.All()); !slices.Equal(hooked, all) {
		t.Errorf("Here 给的和 All 的不一样")
	}
	two, ok := bs.Heading(1)
	if r := find(t, tt, "Two"); !ok || two.HeadingNo() != 1 || two.Bounds().Y != r.Y {
		t.Errorf("标题 Two：%v 第 %d 个 %v，字在 %v", ok, two.HeadingNo(), two.Bounds(), r)
	}
	if _, ok := bs.Heading(2); ok {
		t.Error("没有的标题找到了")
	}

	sig.Set("new\n\n" + src)
	tt.Frame()
	if b, _ := bs.Heading(1); b != two {
		t.Error("前面加了一段，标题换成了别的块")
	}
	if got := texts(); !slices.Equal(got, append([]string{"new"}, want...)) {
		t.Errorf("加了一段以后：%q", got)
	}
}

// 标题的 #名字照 GitHub：小写、空格变 -、去掉标点；重复的接 -1、-2，接出来的和别的标题撞了就再往后。
func TestSlugs(t *testing.T) {
	d := parser.Parse("# Usage\n\n## `foo` & Bar!\n\n> ## Usage\n\n## usage\n\n## Usage 1\n\n## 用法\n\n## 用法\n")
	want := []string{"usage", "foo--bar", "usage-1", "usage-2", "usage-1-1", "用法", "用法-1"}
	if got := Slugs(d); !slices.Equal(got, want) {
		t.Errorf("得到 %q，要 %q", got, want)
	}
}

// 视图不留着图的像素：看不见的图不问 ImageVer 之后的新样子，画的时候才取；缓存挤掉过的读好了补画，大小不变。
func TestImagesStayInCache(t *testing.T) {
	ver := wui.NewSignal(0)
	asked := map[string]int{}
	evicted := false
	black := image.NewGray(image.Rect(0, 0, 120, 40))
	bmp := wui.NewBitmap(black)
	o := &Options{
		ImageVer: func() { ver.Get() },
		Image: func(u string) (wui.ImageSource, float32, float32, error, bool) {
			asked[u]++
			return bmp, 120, 40, nil, !evicted
		},
	}
	scroll := wui.NewScrollState()
	tt := wui.NewTester(func() {
		wui.ScrollView().TrackScroll(scroll).Style(style.Grow(1)).Children(func() {
			View("![top](a.png)\n\n"+strings.Repeat("text\n\n", 60)+"![low](b.png)\n", o)
		})
	}, float32(testW), 300)
	tt.Frame()
	clear(asked)
	ver.Set(1)
	tt.Frame()
	if asked["a.png"] == 0 || asked["b.png"] != 0 {
		t.Errorf("问了 %v，该只问看得见的 a.png", asked)
	}
	size := func() wui.Rect { r, _ := tt.AccessByRole(wui.RoleImage, "low"); return r.Bounds }

	evicted = true
	scroll.ScrollTo(0, 1e6)
	tt.Frame()
	tt.Frame()
	if asked["b.png"] == 0 {
		t.Fatal("滚到眼前了没去取")
	}
	if r := size(); r.W != 120 || r.H != 40 {
		t.Errorf("挤掉了的图大小变了：%v", r)
	}
	r := size()
	x, y := r.X+r.W/2, r.Y+r.H/2
	red := func() uint8 { v, _, _ := at(tt, x, y); return v }
	blank := red()
	evicted = false
	ver.Set(2)
	tt.Frame()
	if red() == blank {
		t.Error("重新读好了没有补画")
	}
}
