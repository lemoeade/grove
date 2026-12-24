package ui

import (
	"image/color"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/uitest"
)

// 图读不出来：为什么就写在那里，路径从仓库写起；自己排的那几处（徽章行）和正文里的一样。
func TestPreviewImageReasons(t *testing.T) {
	m := newMDRun(t, map[string]string{
		"docs/a.md": "# 图\n\n![截图](images/gone.png)\n\n![明文](http://a.test/x.png)\n\n" +
			"<p align=\"center\"><img src=\"../logo.png\" alt=\"标志\"></p>\n",
	})
	m.open("docs/a.md")
	m.exec("view.markdownPreview")
	for _, s := range []string{"截图  找不到 docs/images/gone.png", "明文  不读 http 的图片（只读 https）", "标志  找不到 logo.png"} {
		m.wait("写着 "+s, func() bool { return m.tt.HasText(s) })
	}
}

// 空文件的预览说一句，写了字就画出来，删光了又回到那一句；旁边的预览也一样。
func TestPreviewEmpty(t *testing.T) {
	const says = "这个文件是空的"
	m := newMDRun(t, map[string]string{"a.md": "\n  \n"})
	d := m.open("a.md")
	m.exec("view.markdownPreview")
	if !m.tt.HasText(says) {
		t.Fatalf("空文件没说：%q", m.tt.Texts())
	}
	m.exec("view.markdownPreview")
	m.exec("view.markdownSidePreview")
	if !m.tt.HasText(says) {
		t.Fatalf("旁边的预览没说：%q", m.tt.Texts())
	}
	uitest.Buf(d).Set("# 有字了\n")
	m.wait("写了字", func() bool { m.settle(); return !m.tt.HasText(says) && m.tt.HasText("有字了") })
	uitest.Buf(d).Set("")
	m.wait("删光了", func() bool { m.settle(); return m.tt.HasText(says) })
}

// 预览的右键菜单：转到按着的那一行源码；按在本地的图上最前面是打开图片，网上的图没有。小文件和大文件都是。
func TestPreviewMenu(t *testing.T) {
	const head = "第一段在这里。\n\n![本地的图](pic.png)\n\n第二段在这里。\n\n"
	for name, tail := range map[string]string{"小文件": "", "大文件": mdSections(3000, strings.Repeat("一段够长的正文。", 6))} {
		m := newMDRun(t, map[string]string{"a.md": head + tail})
		writePNG(t, uitest.RepoRoot(m.r), "pic.png", 200, 120, color.RGBA{200, 40, 40, 255})
		d := m.open("a.md")
		m.exec("view.markdownPreview")
		if big := mdViewOf(d, d).big.Peek(); big != (tail != "") {
			t.Fatalf("%s：分了段 %v", name, big)
		}
		mustRightClick(t, m.tt, "第二段在这里。", "转到这一行源码")
		m.settle()
		m.previewing(d, false)
		if at := uitest.Cursor(d); strings.Count(uitest.Text(d)[:at], "\n") != 4 {
			t.Errorf("%s 转到源码：光标在 %d，应在第 5 行", name, at)
		}

		m.exec("view.markdownPreview")
		var pic wui.Rect
		m.wait("图画出来", func() bool {
			m.settle()
			box, ok := m.tt.AccessByRole(wui.RoleImage, "本地的图")
			pic = box.Bounds
			return ok && pic.H > 100
		})
		m.tt.RightClickAt(pic.X+pic.W/2, pic.Y+pic.H/2)
		m.settle()
		m.tt.Click("打开图片")
		m.settle()
		if cur := m.a.Ed().CurrentDoc(); uitest.Title(cur) != "pic.png" {
			t.Errorf("%s 打开图片：开的是 %s", name, uitest.Title(cur))
		}
	}
}
