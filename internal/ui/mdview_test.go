package ui

import (
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// 这个文件测预览建好以后的那些：改源码只动改了的块，折叠块开着的还开着，切走、收缓存、换主题都停在原处。

// openPreview 开一篇就地预览，等 s 画出来。
func openPreview(t *testing.T, name, src, s string) (*app.App, *uitest.Tester, func(string, func() bool), *docs.Doc) {
	t.Helper()
	root, ws := testutil.TempRepo(t)
	writeDoc(t, root, name, src)
	a, tt, wait := newUI(t, ws, "")
	a.Ed().OpenFile(uitest.Repos(a)[0], name, true)
	d := a.Ed().CurrentDoc()
	wait("读好 "+name, func() bool { return uitest.Buf(d) != nil })
	a.Exec("view.markdownPreview")
	wait("预览", func() bool { return uitest.Previewing(d) && tt.HasText(s) })
	return a, tt, wait, d
}

// edit 把源码里头一处 old 换成 now，等预览换上。
func editPreview(t *testing.T, tt *uitest.Tester, d *docs.Doc, old, now string) {
	t.Helper()
	i := strings.Index(uitest.Text(d), old)
	if i < 0 {
		t.Fatalf("源码里没有 %q", old)
	}
	uitest.Buf(d).Edit(text.Edit{Start: i, End: i + len(old), Text: now})
	tt.Frame()
	tt.Advance(mdSettle + 50*time.Millisecond)
	tt.Frame()
}

// topLine 是就地预览顶上对着源码的哪一行。
func topLine(t *testing.T, tt *uitest.Tester, d *docs.Doc) float64 {
	t.Helper()
	v := mdViewOf(d, d)
	box, ok := tt.Find(i18n.Tf("预览 %s", uitest.Title(d)))
	if !ok {
		t.Fatal("没有预览区")
	}
	v.blocks = v.laidBlocks()
	L, _ := v.lineAt(box.Y)
	return L
}

func longDoc(n int) string {
	var b strings.Builder
	b.WriteString("# 长文档\n\n")
	for i := range n {
		if i%10 == 0 {
			b.WriteString("## 节 " + itoa(i) + "\n\n")
		}
		b.WriteString("第 " + itoa(i) + " 段，写长一点：一二三四五六七八九十一二三四五六七八九十。\n\n")
	}
	return b.String()
}

// 大文件里改一处：只有那一段的源码换了，别的段、那一段里没改的块都还是原来那些。
func TestMarkdownEditKeepsRest(t *testing.T) {
	_, tt, _, d := openPreview(t, "big.md", longDoc(900), "第 3 段，写长一点：一二三四五六七八九十一二三四五六七八九十。")
	v := mdViewOf(d, d)
	old := slices.Clone(v.chunks.Peek())
	if len(old) < 10 {
		t.Fatalf("没分段：%d", len(old))
	}
	src := make([]string, len(old))
	for i, ch := range old {
		src[i] = ch.src.Peek()
	}
	blocks := slices.Collect(old[0].blocks.All())

	editPreview(t, tt, d, "第 3 段", "改过的第 3 段\n又一行")
	if !tt.HasText("改过的第 3 段 又一行，写长一点：一二三四五六七八九十一二三四五六七八九十。") {
		t.Fatalf("没换上：%q", tt.Texts())
	}
	if !slices.Equal(v.chunks.Peek(), old) {
		t.Fatal("重新建了段")
	}
	for i, ch := range old {
		if changed := ch.src.Peek() != src[i]; changed != (i == 0) {
			t.Errorf("第 %d 段的源码换了：%v", i, changed)
		}
		if want := v.lineOf(ch.at.Peek()); ch.line != want {
			t.Errorf("第 %d 段从第 %d 行起，记成了 %d", i, want, ch.line)
		}
	}
	now := slices.Collect(old[0].blocks.All())
	if len(now) != len(blocks) {
		t.Fatalf("块从 %d 个变成 %d 个", len(blocks), len(now))
	}
	made := 0
	for i := range now {
		if now[i] != blocks[i] {
			made++
		}
	}
	if made > 1 {
		t.Errorf("改一段，重做了 %d 块", made)
	}
}

// 缓冲区里连着改：停下来才重排，一直改着也不会每个字整理一遍。
func TestMarkdownSettle(t *testing.T) {
	_, tt, _, d := openPreview(t, "a.md", "# 开头\n\n一段\n", "一段")
	v := mdViewOf(d, d)
	prep := v.prep
	for i := range 10 {
		uitest.Buf(d).Edit(text.Edit{Start: 0, End: 0, Text: itoa(i)})
		tt.Frame()
		tt.Advance(mdSettle / 2)
	}
	if v.prep != prep {
		t.Error("还在改就重排了")
	}
	tt.Advance(mdSettle)
	if v.prep == prep || !tt.HasText("9876543210# 开头") {
		t.Errorf("停下来没重排：%q", tt.Texts())
	}
}

// 点开的 <details> 在改了里面、外面、标题以后还开着；开标签的属性改了（正文没变）也跟上。
func TestMarkdownContainersFollowEdits(t *testing.T) {
	_, tt, _, d := openPreview(t, "a.md", "开头的字\n\n<details>\n<summary>折叠</summary>\n\n里面的字\n\n</details>\n\n"+
		"<div align=\"center\">\n\n居中的字\n\n</div>\n", "折叠")
	mustClick(t, tt, "折叠")
	mustText(t, tt, "里面的字")
	editPreview(t, tt, d, "开头的字", "改了开头")
	mustText(t, tt, "改了开头")
	mustText(t, tt, "里面的字")
	editPreview(t, tt, d, "里面的字", "里面的新字")
	mustText(t, tt, "里面的新字")
	editPreview(t, tt, d, "<summary>折叠</summary>", "<summary>新标题</summary>")
	mustText(t, tt, "新标题")
	mustText(t, tt, "里面的新字")
	card, _ := tt.Find("新标题") // 名字是卡片的，展开以后它中间是正文：点标题那一行
	tt.ClickAt(card.X+40, card.Y+14)
	if tt.HasText("里面的新字") {
		t.Error("收不起来了")
	}

	box, _ := tt.Find("预览 a.md")
	edge := func() (left, right float32) { // 字离两边多远（对齐以后整段的框还是满宽，看画出来的字）
		img := tt.Image()
		rc, ok := tt.Find("居中的字")
		if !ok {
			t.Fatal("没有居中的字")
		}
		lo, hi := float32(1e9), float32(0)
		bg := img.RGBAAt(int(box.X)+8, int(rc.Y+rc.H/2))
		for x := int(box.X) + 8; x < int(box.X+box.W)-20; x++ {
			for y := int(rc.Y); y < int(rc.Y+rc.H); y++ {
				if img.RGBAAt(x, y) != bg {
					lo, hi = min(lo, float32(x)), max(hi, float32(x))
				}
			}
		}
		return lo - box.X, box.X + box.W - hi
	}
	if l, r := edge(); abs32(l-r) > 20 {
		t.Fatalf("没居中：左 %.0f 右 %.0f", l, r)
	}
	editPreview(t, tt, d, `align="center"`, `align="right"`)
	if l, r := edge(); r > 60 || l < 200 {
		t.Errorf("改成靠右没跟上：左 %.0f 右 %.0f", l, r)
	}
}

// 切到源码、收掉缓存（后台标签回收内存）再切回来，换深浅色，都停在原来看的地方；大文件、小文件都一样。
func TestMarkdownPreviewKeepsPlace(t *testing.T) {
	for _, n := range []int{120, 900} {
		t.Run(itoa(n), func(t *testing.T) {
			a, tt, wait, d := openPreview(t, "long.md", longDoc(n), "长文档")
			tt.Move(700, 400)
			for range 8 {
				tt.Scroll(700, 400, 0, 250)
			}
			tt.Frame()
			at := topLine(t, tt, d)
			if at < 20 {
				t.Fatalf("没滚下去：第 %.1f 行", at)
			}
			same := func(what string) {
				t.Helper()
				tt.Frame()
				if now := topLine(t, tt, d); abs64(now-at) > 1 {
					t.Errorf("%s以后从第 %.1f 行跑到第 %.1f 行", what, at, now)
				}
			}
			toggle := func(on bool) {
				t.Helper()
				a.Exec("view.markdownPreview")
				wait("切换", func() bool { return uitest.Previewing(d) == on })
			}
			toggle(false)
			toggle(true)
			same("切走再回来")
			toggle(false)
			mdTrim(d)
			if v := mdViewOf(d, d); v.prep != nil || v.raw != "" || v.chunks.Peek()[0].src.Peek() != "" {
				t.Error("没放掉整理好的源码")
			}
			toggle(true)
			same("收了缓存")
			tt.SetDark(true)
			same("换成深色")
		})
	}
}

// 都收掉以后过一阵才清图片缓存；又开了就不清。
func TestMarkdownIdleTrim(t *testing.T) {
	a, tt, wait, d := openPreview(t, "a.md", "# 开头\n", "开头")
	idle := &winOf(a.W).mdIdle
	if idle.shown != 1 || idle.cancel != nil {
		t.Fatalf("开着一个：%d", idle.shown)
	}
	toggle := func(on bool) {
		t.Helper()
		a.Exec("view.markdownPreview")
		wait("切换", func() bool { return uitest.Previewing(d) == on })
		tt.Frame()
	}
	toggle(false)
	if idle.shown != 0 || idle.cancel == nil {
		t.Fatalf("收掉以后还记着 %d 个，排了没有 %v", idle.shown, idle.cancel != nil)
	}
	toggle(true)
	if idle.shown != 1 || idle.cancel != nil {
		t.Fatalf("又开了，还排着清：%d", idle.shown)
	}
	toggle(false)
	tt.Advance(mdIdleTrimAge + time.Second)
	if idle.cancel != nil {
		t.Error("到时候没清")
	}
}

// 右键选中的字：复制为 Markdown 带着标记。
func TestMarkdownCopyAsMarkdown(t *testing.T) {
	_, tt, _, _ := openPreview(t, "a.md", "# 开头\n\n正文 **粗的** 字\n", "开头")
	rc, ok := tt.Find("正文 粗的 字")
	if !ok {
		t.Fatalf("没有正文：%q", tt.Texts())
	}
	tt.ClickCount(wui.Point{X: rc.X + 4, Y: rc.Y + rc.H/2}, 3)
	mustRightClick(t, tt, "正文 粗的 字", "复制为 Markdown")
	if got := strings.TrimSpace(tt.Clipboard()); got != "正文 **粗的** 字" {
		t.Errorf("复制了 %q", got)
	}
}

// 居中、靠右的列里放图：缩到单元格里，不盖到旁边那一列上。
func TestMarkdownImageTableAligned(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	writePNG(t, root, "wide.png", 2000, 200, color.RGBA{200, 60, 60, 255})
	writeDoc(t, root, "t.md", "| 左 | 中 | 右 |\n| --- | :---: | ---: |\n| 字 | ![中图](wide.png) | ![右图](wide.png) |\n")
	a, tt, wait := newUI(t, ws, "")
	uitest.SetPreviewing(a.Ed().OpenFile(uitest.Repos(a)[0], "t.md", true), true)
	wait("图", func() bool { rc, ok := tt.Find("右图"); return ok && rc.H > 0 && rc.W/rc.H > 9 })
	m, _ := tt.Find("中图")
	r, _ := tt.Find("右图")
	box, _ := tt.Find("预览 t.md")
	col := (box.W - 64) / 3
	if m.X < box.X+32+col || m.X+m.W > box.X+32+2*col || r.X < box.X+32+2*col || r.X+r.W > box.X+box.W-32 {
		t.Errorf("图出了单元格：中 %+v 右 %+v，一列宽 %.0f，从 %.0f 起", m, r, col, box.X+32)
	}
}
