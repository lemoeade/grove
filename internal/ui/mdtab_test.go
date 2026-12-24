package ui

import (
	"fmt"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// 显示着预览的标签（⇧⌘V）说的是看着的那一页，不是看不见的源码：标签上写着是预览，状态栏没有光标、缩进、换行、编码，
// 大纲和标题栏的路径跟着预览最上面的标题走。

// 标签的图标和名字后面的字、状态栏的几项。
func TestPreviewTab(t *testing.T) {
	m := newMDRun(t, map[string]string{"a.md": mdSections(40, "一段字。"), "b.svg": `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"/>`})
	d := m.open("a.md")
	look := func(preview bool) {
		t.Helper()
		name, icon := "标签 a.md", (*wui.SVG)(nil)
		if preview {
			name, icon = "标签 a.md · 预览", iconEye
		}
		mustText(t, m.tt, name)
		if got := docKindIcon(d); got != icon {
			t.Errorf("预览 %v 的图标是 %p", preview, got)
		}
		for _, s := range []string{"行 1，列 1", "LF", "UTF-8"} {
			if m.tt.HasText(s) == preview {
				t.Errorf("预览 %v：状态栏上有没有“%s”反了", preview, s)
			}
		}
		mustText(t, m.tt, "Markdown")
	}
	look(false)
	m.exec("view.markdownPreview")
	m.previewing(d, true)
	look(true)
	m.exec("view.markdownPreview")
	look(false)

	s := m.open("b.svg")
	m.exec("view.markdownPreview")
	m.previewing(s, true)
	mustText(t, m.tt, "标签 b.svg · 预览")
	if m.tt.HasText("UTF-8") {
		t.Error("SVG 预览的状态栏上写着编码")
	}
}

// 大纲选中的和标题栏路径里写的是预览最上面的那一节；切回源码又跟着光标。
func TestPreviewOutline(t *testing.T) {
	m := newMDRun(t, map[string]string{"a.md": mdSections(40, "一段字。"), "big.md": mdSections(900, "一段字，凑够分段的长度，凑够分段的长度，凑够分段的长度。")})
	m.exec("view.outline")
	for _, f := range []string{"a.md", "big.md"} {
		d := m.open(f)
		at := func(want string) {
			t.Helper()
			st := outlineOf(d)
			i, ok := st.syms.ByKey[st.sel.Peek()]
			if !ok || st.syms.Flat[i].Name != want {
				t.Errorf("%s：大纲没选中 %s（%v）", f, want, ok)
			}
			mustText(t, m.tt, "位置 "+want)
		}
		d.GoTo(text.Pos{Line: 2 + 3*sectionLines})
		m.settle()
		at("第 3 节")
		m.exec("view.markdownPreview") // 顶上是文件开头那一段，不在哪一节里
		if m.tt.HasText("位置 第 3 节") {
			t.Errorf("%s：预览停在开头，路径里还是光标所在的那一节", f)
		}
		box, _ := m.tt.Find("预览 " + f)
		m.tt.Scroll(box.X+box.W/2, box.Y+box.H/2, 0, 900)
		m.settle()
		n := (int(m.top(d)+0.5) - 2) / sectionLines
		if n < 6 {
			t.Fatalf("%s：没滚下去，在第 %d 节", f, n)
		}
		want := fmt.Sprintf("第 %d 节", n)
		at(want)
		m.a.Palette().OpenPalette("@")
		m.settle()
		if got := uitest.ItemText(uitest.PaletteItems(m.a)[uitest.PaletteSel(m.a)]); got != want {
			t.Errorf("%s：“跳到符号”先选中 %q", f, got)
		}
		m.key(0, wui.KeyEscape)
	}
}
