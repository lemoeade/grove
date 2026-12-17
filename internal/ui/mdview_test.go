package ui

import (
	"image/color"
	"math"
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

// 点开的 <details> 在改了里面、外面、标题以后还开着；开标签的属性改了（正文没变）也跟上，同一个 HTML 块里写在它前面的也画。
func TestMarkdownContainersFollowEdits(t *testing.T) {
	_, tt, _, d := openPreview(t, "a.md", "开头的字\n\n<details>\n<summary>折叠</summary>\n\n里面的字\n\n</details>\n\n"+
		"<p>上面一行</p>\n<div align=\"center\">\n\n居中的字\n\n</div>\n", "折叠")
	mustText(t, tt, "上面一行")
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
				if now := topLine(t, tt, d); math.Abs(now-at) > 1 {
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

// 链接引用定义（[名字]: 地址）写在文末，用在 <div align>、<details>、带图片的表格里也认得：那几处的字是单独解析的。
func TestMarkdownRefsInside(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	writePNG(t, root, "a.png", 100, 50, color.RGBA{200, 60, 60, 255})
	writeDoc(t, root, "r.md", "<div align=\"center\">\n\n看[手册][doc]\n\n<details open>\n<summary>里层</summary>\n\n再看[附录][doc]\n\n</details>\n\n</div>\n\n"+
		"| 图 | 说明 |\n| --- | --- |\n| ![甲图][pic] | 见[表格][doc] |\n\n结尾\n\n[doc]: https://example.com/doc\n[pic]: a.png\n")
	a, tt, wait := newUI(t, ws, "")
	uitest.SetPreviewing(a.Ed().OpenFile(uitest.Repos(a)[0], "r.md", true), true)
	wait("预览", func() bool { return tt.HasText("结尾") })
	for _, s := range []string{"手册", "附录", "表格"} {
		if _, ok := tt.Find(s); !ok {
			t.Errorf("[%s][doc] 没认成链接：%q", s, tt.Texts())
		}
	}
	wait("表格里的图", func() bool { rc, ok := tt.Find("甲图"); return ok && rc.H > 0 && rc.W/rc.H > 1.9 && rc.W/rc.H < 2.1 })
}

// 分段的更新日志：每段只接上它用到的那几条定义，不是每段都接全部（几百段 × 几十 KB）；像定义又不是的一行（[注意]: 一句话）
// 不会在每段后面多画一遍。
func TestMarkdownChunkRefs(t *testing.T) {
	var b, defs strings.Builder
	b.WriteString("# 更新日志\n\n[注意]: 这一行 不是定义\n\n")
	for i := range 400 {
		n := itoa(i)
		b.WriteString("## [1." + n + ".0]\n\n" + strings.Repeat("- 改了一处 [#"+n+"][pr"+n+"]\n", 12) + "\n")
		defs.WriteString("[1." + n + ".0]: https://example.com/compare/v1." + n + ".0...v1." + n + ".1\n[pr" + n + "]: https://example.com/pull/" + n + "\n")
	}
	src := b.String() + defs.String()
	_, tt, _, d := openPreview(t, "log.md", src, "1.0.0")
	total, notes := 0, 0
	for _, ch := range mdViewOf(d, d).chunks.Peek() {
		total += len(ch.src.Peek())
		notes += strings.Count(ch.src.Peek(), "[注意]:")
	}
	if notes != 1 {
		t.Errorf("[注意] 那一行在 %d 段里", notes)
	}
	if total > 2*len(src) {
		t.Errorf("%d 字节的文件，各段一共 %d 字节", len(src), total)
	}
	if _, ok := tt.Find("#0"); !ok {
		t.Errorf("[#0][pr0] 没认成链接：%q", tt.Texts())
	}
}

// 复制为 Markdown 是源码原来的样子：front matter、收着的 <details> 夹在选中的两头中间，没选中字时是整篇，都不带换上去的围栏。
func TestMarkdownCopyRegions(t *testing.T) {
	src := "---\ntitle: 题\n---\n\n开头\n\n<details>\n<summary>折叠</summary>\n\n里面 **字**\n\n</details>\n\n结尾\n"
	_, tt, _, _ := openPreview(t, "c.md", src, "结尾")
	mustRightClick(t, tt, "开头", "复制为 Markdown")
	if got := tt.Clipboard(); got != src {
		t.Errorf("整篇复制成\n%q\n应为\n%q", got, src)
	}
	rc, _ := tt.Find("开头")
	tt.ClickAt(rc.X+4, rc.Y+rc.H/2)
	tt.Command("selectAll")
	tt.Key(wui.Cmd|wui.Shift, wui.KeyC)
	want := strings.TrimSuffix(src[strings.Index(src, "开头"):], "\n")
	if got := tt.Clipboard(); got != want {
		t.Errorf("全选复制成\n%q\n应为\n%q", got, want)
	}
}
