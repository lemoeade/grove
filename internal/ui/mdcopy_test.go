package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/transfer"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
)

const copySections = 700

// copyDoc 是分段画的一篇：各种块都有，末尾的链接引用定义每段都会接上用到的。
func copyDoc() string {
	var b strings.Builder
	b.WriteString("---\ntitle: 长的\n---\n\n# 大文件\n\n开头 **粗的** 字。\n\n")
	for i := range copySections {
		fmt.Fprintf(&b, "## 第 %d 节\n\n这是 **第 %d 段** 正文，见[说明][doc]。\n\n- 甲 %d\n- 乙 `x`\n\n", i, i, i)
		if i%7 == 0 {
			fmt.Fprintf(&b, "```go\nfunc f%d() {\n\treturn\n}\n```\n\n| 名 | 值 |\n| --- | --- |\n| a%d | b |\n\n", i, i)
		}
	}
	b.WriteString("最后一段。\n\n[doc]: https://example.com/doc\n")
	return b.String()
}

func newCopyRun(t *testing.T) (*mdRun, *docs.Doc, string) {
	t.Helper()
	src := copyDoc()
	m := newMDRun(t, map[string]string{"big.md": src})
	d := m.open("big.md")
	m.exec("view.markdownPreview")
	m.previewing(d, true)
	if !mdViewOf(d, d).big.Peek() {
		t.Fatal("没有分段画")
	}
	return m, d, src
}

// copied 是剪贴板上的字和 Markdown。
func (m *mdRun) copied() (text, md string) {
	data := m.tt.ClipboardData()
	b, _ := data.Read(transfer.Markdown)
	return m.tt.Clipboard(), string(b)
}

// wantAll 看剪贴板上是不是整篇 src。
func (m *mdRun) wantAll(what, src string) {
	m.t.Helper()
	text, md := m.copied()
	if strings.TrimSpace(md) != strings.TrimSpace(src) {
		m.t.Errorf("%s：Markdown 有 %d 字节，应为 %d", what, len(md), len(src))
	}
	lines := strings.Split(text, "\n")
	for i := range copySections {
		if !slices.Contains(lines, fmt.Sprintf("第 %d 节", i)) || !slices.Contains(lines, fmt.Sprintf("这是 第 %d 段 正文，见说明。", i)) {
			m.t.Errorf("%s：文字里没有第 %d 节（一共 %d 字节）", what, i, len(text))
			return
		}
	}
	for _, s := range []string{"大文件", "开头 粗的 字。", "甲 5\n乙 x\n", "func f7() {\n\treturn\n}\n", "名\t值\na7\tb\n", "最后一段。"} {
		if !strings.Contains(text, s) {
			m.t.Errorf("%s：文字里没有 %q", what, s)
		}
	}
	for _, s := range []string{"## ", "**", "```", "[doc]", "| "} {
		if strings.Contains(text, s) {
			m.t.Errorf("%s：文字里带着写法 %q", what, s)
		}
	}
}

// 大文件只排着看得见的几段，全选、复制的是整篇；滚走了、从右键菜单来的也是。
func TestBigCopyAll(t *testing.T) {
	m, _, src := newCopyRun(t)
	m.key(wui.Cmd, wui.KeyA)
	m.key(wui.Cmd, wui.KeyC)
	m.wantAll("⌘A ⌘C", src)

	m.tt.SetClipboard("")
	for range 4 {
		m.key(0, wui.KeyPageDown)
	}
	m.key(wui.Cmd, wui.KeyC)
	m.wantAll("⌘A 往下滚 ⌘C", src)

	m.tt.SetClipboard("")
	m.key(wui.Cmd|wui.Shift, wui.KeyC)
	if text, md := m.copied(); text != src || md != src {
		t.Errorf("⇧⌘C 复制了 %d 字节，应为 %d", len(text), len(src))
	}

	// 点一下就不是全选了
	m.tt.SetClipboard("没动")
	box, _ := m.tt.Find("预览 big.md")
	m.tt.ClickAt(box.X+40, box.Y+200)
	m.settle()
	m.key(wui.Cmd, wui.KeyC)
	if got := m.tt.Clipboard(); got != "没动" {
		t.Errorf("没选字时 ⌘C 复制了 %d 字节", len(got))
	}
	m.key(wui.Cmd|wui.Shift, wui.KeyC)
	if got := m.tt.Clipboard(); got != src {
		t.Errorf("没选字时 ⇧⌘C 复制了 %d 字节，应为 %d", len(got), len(src))
	}
}

func TestBigCopyMenu(t *testing.T) {
	m, _, src := newCopyRun(t)
	mustRightClick(t, m.tt, "这是 第 1 段 正文，见说明。", "全选")
	m.settle()
	m.key(wui.Cmd, wui.KeyC)
	m.wantAll("右键全选 ⌘C", src)
	for range 4 {
		m.key(0, wui.KeyPageDown)
	}
	m.tt.SetClipboard("")
	m.key(wui.Cmd, wui.KeyC)
	m.wantAll("右键全选，往下滚 ⌘C", src)

	m.tt.SetClipboard("")
	for range 4 {
		m.key(0, wui.KeyPageUp)
	}
	mustRightClick(t, m.tt, "这是 第 1 段 正文，见说明。", "复制为 Markdown")
	if got := m.tt.Clipboard(); strings.TrimSpace(got) != strings.TrimSpace(src) {
		t.Errorf("全选以后右键复制为 Markdown：%d 字节，应为 %d", len(got), len(src))
	}
}

// 选了一部分就只复制那部分：一段里的、跨几段的、⇧⌘↓ 选到文末的。
func TestBigCopyPart(t *testing.T) {
	m, _, src := newCopyRun(t)
	rc, ok := m.tt.Find("这是 第 1 段 正文，见说明。")
	if !ok {
		t.Fatalf("没有正文：%q", m.tt.Texts())
	}
	at := wui.Point{X: rc.X + 4, Y: rc.Y + rc.H/2}
	m.tt.ClickCount(at, 3)
	m.settle()
	m.key(wui.Cmd, wui.KeyC)
	if text, md := m.copied(); text != "这是 第 1 段 正文，见说明。" || strings.TrimSpace(md) != "这是 **第 1 段** 正文，见[说明][doc]。" {
		t.Errorf("一段：%q，Markdown %q", text, md)
	}

	// 从第 1 节的标题拖到第 2 节的标题：中间的列表照源码
	from, _ := m.tt.Find("第 1 节")
	to, _ := m.tt.Find("第 2 节")
	m.tt.Drag(wui.Point{X: from.X + 1, Y: from.Y + from.H/2}, wui.Point{X: to.X + to.W + 20, Y: to.Y + to.H/2})
	m.settle()
	m.key(wui.Cmd|wui.Shift, wui.KeyC)
	a, b := strings.Index(src, "## 第 1 节"), strings.Index(src, "## 第 2 节")
	if got, want := m.tt.Clipboard(), src[a:b]+"## 第 2 节"; got != want {
		t.Errorf("跨几段：\n%q\n应为\n%q", got, want)
	}

	m.tt.ClickAt(at.X, at.Y)
	m.key(wui.Cmd|wui.Shift, wui.KeyDown)
	m.key(wui.Cmd, wui.KeyC)
	text, md := m.copied()
	if !strings.HasSuffix(text, "最后一段。") || !strings.Contains(text, "\n第 400 节\n") || strings.Contains(text, "大文件") {
		t.Errorf("⇧⌘↓：文字 %d 字节，结尾 %q", len(text), text[max(0, len(text)-40):])
	}
	if !strings.Contains(md, "\n\n## 第 400 节\n\n") || strings.Contains(md, "# 大文件") {
		t.Errorf("⇧⌘↓：Markdown %d 字节，应约 %d", len(md), len(src))
	}
}
