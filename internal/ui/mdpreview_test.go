package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// writeDoc 在临时仓库 root 下写一个文件（目录跟着建）。
func writeDoc(t *testing.T, root, rel, s string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

// stubFetch 把取网上图片换成桩：回一张不带字的 SVG（120×20），数一共取了几次。
func stubFetch(t *testing.T) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	keep := app.System.FetchImage
	app.System.FetchImage = func(string) ([]byte, error) {
		n.Add(1)
		return []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="120" height="20"><rect width="120" height="20" fill="#4c1"/></svg>`), nil
	}
	app.System.ForgetImages()
	t.Cleanup(func() { app.System.FetchImage = keep; app.System.ForgetImages() })
	return &n
}

// 预览里的 front matter 是一张元数据卡片；<p align="center"> 里网上的徽章取来画出来（设置里关了就只有说明、不取）；
// <details> 默认收着，点 summary 展开；行内代码里像路径的能点开；链接的右键菜单能复制路径、在访达中显示。
func TestMarkdownRichPreview(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	writeDoc(t, root, "docs/guide.md", "---\ntitle: 指南标题\nowner: 小组\n---\n\n"+
		"<p align=\"center\">\n  <img src=\"https://img.example.com/badge\" alt=\"构建徽章\" width=\"120\">\n</p>\n\n"+
		"<details>\n<summary>点开看细节</summary>\n\n藏起来的正文\n\n</details>\n\n"+
		"看 `docs/other.md` 这个文件，`不是路径` 不能点。\n\n去看[另一篇](other.md)吧\n")
	writeDoc(t, root, "docs/other.md", "# 另一篇\n")
	fetched := stubFetch(t)
	var copied string
	keepCopy := app.System.CopyText
	app.System.CopyText = func(s string) { copied = s }
	t.Cleanup(func() { app.System.CopyText = keepCopy })

	a, tt, wait := newUI(t, ws, "")
	var shown []string
	uitest.OnShowPath(a, func(p string) error { shown = append(shown, p); return nil })
	a.Ed().OpenFile(uitest.Repos(a)[0], "docs/guide.md", true)
	guide := a.Ed().CurrentDoc()
	wait("读好 guide.md", func() bool { return uitest.Buf(guide) != nil })
	a.Exec("view.markdownPreview")
	wait("预览", func() bool { return uitest.Previewing(guide) && tt.HasText("点开看细节") })

	// front matter：卡片，不是一条线加一段文字
	for _, s := range []string{"元数据", "title", "指南标题", "owner", "小组"} {
		mustText(t, tt, s)
	}
	if tt.HasText("title: 指南标题") {
		t.Fatal("front matter 还是原文")
	}

	// 徽章：取了一次，按写的宽度画
	wait("徽章", func() bool {
		rc, ok := tt.Find("构建徽章")
		return ok && rc.W > 100 && rc.W < 140 && rc.H > 10
	})
	if fetched.Load() != 1 {
		t.Fatalf("取了 %d 次图片", fetched.Load())
	}
	if dir := os.Getenv("WORKBENCH_SHOT"); dir != "" {
		writeShot(t, tt, dir, "md-rich.png")
	}

	// <details>：收着，点开
	if tt.HasText("藏起来的正文") {
		t.Fatal("details 默认该收着")
	}
	mustClick(t, tt, "点开看细节")
	wait("展开 details", func() bool { return tt.HasText("藏起来的正文") })

	// 链接的右键菜单
	mustRightClick(t, tt, "另一篇", "复制路径")
	if want := filepath.Join(root, "docs", "other.md"); copied != want {
		t.Fatalf("复制的路径 %q，要 %q", copied, want)
	}
	mustRightClick(t, tt, "另一篇", "在访达中显示")
	if len(shown) != 1 || shown[0] != filepath.Join(root, "docs", "other.md") {
		t.Fatalf("在访达中显示了 %q", shown)
	}

	// 关了网上的图片：只剩说明，不再取
	uitest.Settings(a).NoRemoteImages = true
	app.System.ForgetImages()
	wait("徽章变成说明", func() bool {
		rc, ok := tt.Find("构建徽章")
		return ok && tt.HasText("构建徽章") && rc.H > 0
	})
	if fetched.Load() != 1 {
		t.Fatalf("关了还在取图片：%d 次", fetched.Load())
	}

	// 行内代码里的路径：点了打开那个文件
	mustClick(t, tt, "docs/other.md")
	wait("打开 other.md", func() bool { d := a.Ed().CurrentDoc(); return d != guide && uitest.Rel(d) == "docs/other.md" })
}

// 大文件的预览分段画在虚拟列表里：#标题 的链接、大纲（AnchorLine）都滚得到还没排出来的那一段；切回源码再切回来接着用分好的段。
func TestMarkdownBigPreview(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	var b strings.Builder
	b.WriteString("# 大文档\n\n点这里[跳到结尾](#结尾一节)看看\n\n")
	line := 4
	mid := 0
	for i := range 900 {
		if i == 450 {
			b.WriteString("## 中间一节\n\n")
			mid = line
			line += 2
		}
		b.WriteString("第 " + itoa(i+1) + " 段，写长一点好让文件超过分段的门槛。\n\n")
		line += 2
	}
	b.WriteString("## 结尾一节\n\n")
	for i := range 60 { // 后面还得有一屏多，标题才滚得到最上面
		b.WriteString("结尾的第 " + itoa(i+1) + " 段。\n\n")
	}
	writeDoc(t, root, "big.md", b.String())

	a, tt, wait := newUI(t, ws, "")
	a.Ed().OpenFile(uitest.Repos(a)[0], "big.md", true)
	d := a.Ed().CurrentDoc()
	wait("读好 big.md", func() bool { return uitest.Buf(d) != nil })
	a.Exec("view.markdownPreview")
	wait("预览", func() bool { return tt.HasText("跳到结尾") })
	v := mdViewOf(d)
	if len(v.chunks) < 2 {
		t.Fatalf("大文件没分段：%d 段", len(v.chunks))
	}
	if rc, ok := tt.Find("结尾一节"); ok && rc.H > 0 {
		t.Fatal("结尾一开始就排出来了")
	}

	mustClick(t, tt, "跳到结尾")
	wait("滚到结尾", func() bool {
		rc, ok := tt.Find("结尾一节")
		return ok && rc.H > 0 && rc.Y < 160 && uitest.Anchor(d) == ""
	})

	uitest.SetAnchorLine(d, mid+1) // 大纲里点了“中间一节”
	wait("滚到中间", func() bool {
		rc, ok := tt.Find("中间一节")
		return ok && rc.H > 0 && rc.Y < 160 && uitest.AnchorLine(d) == 0
	})

	chunks := v.chunks
	a.Exec("view.markdownPreview")
	wait("源码", func() bool { return !uitest.Previewing(d) })
	a.Exec("view.markdownPreview")
	wait("又是预览", func() bool { return uitest.Previewing(d) && tt.HasText("中间一节") })
	if mdViewOf(d) != v || len(v.chunks) != len(chunks) || &v.chunks[0] != &chunks[0] {
		t.Fatal("切回来重新分了段")
	}
}

// ⌥⇧⌘V 在旁边一组开并排预览，键盘留在源文件；打字停一下预览跟上；编辑器滚到哪预览跟到哪；
// 再按一次关掉；源文件关了预览跟着关。
func TestMarkdownSidePreview(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	var b strings.Builder
	b.WriteString("# 开头\n\n")
	for i := range 120 {
		b.WriteString("第 " + itoa(i+1) + " 段。\n\n")
	}
	end := 2 + 240
	b.WriteString("## 结尾一节\n\n")
	for i := range 60 { // 后面还得有一屏多，标题才滚得到最上面
		b.WriteString("结尾的第 " + itoa(i+1) + " 段。\n\n")
	}
	writeDoc(t, root, "guide.md", b.String())

	a, tt, wait := newUI(t, ws, "")
	a.Ed().OpenFile(uitest.Repos(a)[0], "guide.md", true)
	a.Win().RequestFocus(app.FocusEditor)
	wait("打开 guide.md", func() bool { return tt.Focused("编辑 guide.md") })
	guide := a.Ed().CurrentDoc()

	tt.Key(wui.Alt|wui.Shift|wui.Cmd, wui.KeyV)
	var pv *docs.Doc
	wait("并排预览", func() bool {
		pv = a.Ed().SidePreviewOf(guide)
		return pv != nil && len(a.Ed().Groups()) == 2 && tt.HasText("开头")
	})
	if _, ok := tt.Find("预览 guide.md"); !ok {
		t.Fatal("没有预览区")
	}
	wait("键盘还在源文件", func() bool { return tt.Focused("编辑 guide.md") && a.Ed().CurrentDoc() == guide })
	if !uitest.CmdChecked(a, "view.markdownSidePreview") {
		t.Fatal("菜单没打勾")
	}

	// 打字：停下来才重排
	tt.Type("# 新标题\n\n")
	tt.Frame()
	if tt.HasText("新标题") {
		t.Fatal("一打字就重排了")
	}
	tt.Advance(300 * time.Millisecond)
	wait("预览跟上", func() bool { return tt.HasText("新标题") })
	end += 2

	// 编辑器滚到结尾那一节：预览把它滚到最上面
	uitest.SetTop(guide, end)
	wait("预览跟着滚", func() bool {
		rc, ok := tt.Find("结尾一节")
		return ok && rc.H > 0 && rc.Y < 200 && rc.X > 720
	})
	if dir := os.Getenv("WORKBENCH_SHOT"); dir != "" {
		writeShot(t, tt, dir, "md-side.png")
	}

	// 再按一次：关掉，键盘还在源文件
	tt.Key(wui.Alt|wui.Shift|wui.Cmd, wui.KeyV)
	wait("关掉并排预览", func() bool { return a.Ed().SidePreviewOf(guide) == nil && len(a.Ed().Groups()) == 1 })

	// 源文件关了：预览跟着关
	tt.Key(wui.Alt|wui.Shift|wui.Cmd, wui.KeyV)
	wait("又开了", func() bool { return a.Ed().SidePreviewOf(guide) != nil })
	a.Ed().RemoveDoc(guide)
	wait("跟着关", func() bool {
		return !slices.ContainsFunc(a.Ed().AllDocs(), func(d *docs.Doc) bool { return uitest.Kind(d) == docs.MDPreview })
	})
}

// mdLinkPath：相对文件、带行号的、file: 的是本地文件；网址、#标题、别的协议不是。
func TestMarkdownLinkPath(t *testing.T) {
	d := docs.NewFile("/r", "docs/guide.md")
	for _, tc := range []struct {
		u, want string
		ok      bool
	}{
		{"other.md", "/r/docs/other.md", true},
		{"../a.txt:3", "/r/a.txt", true},
		{"../a.txt:3:5", "/r/a.txt", true},
		{"sub/x%20y.md#节", "/r/docs/sub/x y.md", true},
		{"file:///tmp/z.md", "/tmp/z.md", true},
		{"/abs/p.md?x=1", "/abs/p.md", true},
		{"https://example.com/a.md", "", false},
		{"mailto:x@y.z", "", false},
		{"vscode://open", "", false},
		{"#结尾", "", false},
		{"", "", false},
	} {
		got, ok := mdLinkPath(d, tc.u)
		if ok != tc.ok || ok && got != tc.want {
			t.Errorf("mdLinkPath(%q) = %q, %v；要 %q, %v", tc.u, got, ok, tc.want, tc.ok)
		}
	}
}

// 带样式的 HTML（<style> 里的 class、grid）在预览里照 CSS 排：三张卡片一行。
func TestMarkdownStyledHTML(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	writeDoc(t, root, "arch.md", "# 架构\n\n<style>\n.g { display: grid; grid-template-columns: 1fr 1fr 1fr; gap: 12px; }\n"+
		".c { background: #e8f1ff; border: 1px solid #9ab8e8; border-radius: 8px; padding: 10px; }\n</style>\n\n"+
		"<div class=\"g\">\n  <div class=\"c\">接入层</div>\n  <div class=\"c\">服务层</div>\n  <div class=\"c\">存储层</div>\n</div>\n\n正文。\n")
	a, tt, wait := newUI(t, ws, "")
	a.Ed().OpenFile(uitest.Repos(a)[0], "arch.md", true)
	d := a.Ed().CurrentDoc()
	wait("读好 arch.md", func() bool { return uitest.Buf(d) != nil })
	a.Exec("view.markdownPreview")
	wait("预览", func() bool { return uitest.Previewing(d) && tt.HasText("存储层") && tt.HasText("正文。") })
	x, _ := tt.Find("接入层")
	y, _ := tt.Find("服务层")
	z, _ := tt.Find("存储层")
	if !(x.X < y.X && y.X < z.X) || x.Y != y.Y || y.Y != z.Y {
		t.Fatalf("grid 的卡片没排成一行：%v %v %v", x, y, z)
	}
	if dir := os.Getenv("WORKBENCH_SHOT"); dir != "" {
		writeShot(t, tt, dir, "md-styled-html.png")
	}
}

// 行内代码里像路径的很多：找不找得到在后台看（画的时候不 stat，app.MDMod.CodeLink），认过的记在标签上，之后每帧不再看；
// 源码变了认过的照旧是链接（不闪一下），后台再看一遍，新建的文件也认得出。
func TestMarkdownCodeLinkCache(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	var b strings.Builder
	b.WriteString("# 路径\n\n见 `a.txt`。\n\n")
	for i := range 700 {
		b.WriteString("`src/f" + itoa(i) + ".go` ")
		if i%10 == 9 {
			b.WriteString("\n\n")
		}
	}
	writeDoc(t, root, "paths.md", b.String())
	a, tt, wait := newUI(t, ws, "")
	a.Ed().OpenFile(uitest.Repos(a)[0], "paths.md", true)
	d := a.Ed().CurrentDoc()
	wait("读好 paths.md", func() bool { return uitest.Buf(d) != nil })
	a.Exec("view.markdownPreview")
	wait("预览", func() bool { return tt.HasText("src/f699.go") })
	isLink := func(code string) bool {
		dest, ok := a.MD().CodeLink(d, code, code)
		return ok && dest == filepath.Join(root, code)
	}
	wait("a.txt 认成链接", func() bool { return isLink("a.txt") })
	// 画着的都看过了：隔一会儿再画也不再看
	n := -1
	wait("画着的都看过", func() bool {
		time.Sleep(20 * time.Millisecond)
		tt.Frame()
		m := a.MD().CodeLinkChecks(d)
		done := m == n
		n = m
		return done
	})
	for range 5 {
		tt.Frame()
	}
	if got := a.MD().CodeLinkChecks(d) - n; got != 0 {
		t.Errorf("看过以后又画了 5 帧，后台又看了 %d 条", got)
	}
	if isLink("src/f0.go") {
		t.Fatal("src/f0.go 还没有，不该是链接")
	}

	// 建了 src/f0.go，改源码：a.txt 一直是链接，src/f0.go 认出来
	os.MkdirAll(filepath.Join(root, "src"), 0o755)
	os.WriteFile(filepath.Join(root, "src", "f0.go"), []byte("package src\n"), 0o644)
	uitest.Buf(d).Edit(text.Edit{Start: 0, End: 0, Text: "改了\n\n"})
	tt.Frame()
	tt.Advance(mdSettle + 50*time.Millisecond)
	tt.Frame()
	if !isLink("a.txt") {
		t.Error("源码变了，重新看的时候 a.txt 不该先变回不是链接")
	}
	wait("源码变了重新看", func() bool { return tt.HasText("改了") && isLink("src/f0.go") })
}

// 预览里很多链接：画的时候不 stat 链接指向的文件（gmd 每帧每个链接都要提示，每次都 stat 的话在慢的卷上卡主线程），
// 停在链接上、提示显示时才看：在的显示路径，不在的说找不到。
func TestMarkdownLinkPreviewLazy(t *testing.T) {
	root := t.TempDir()
	writeDoc(t, root, "here.md", "# 在\n")
	d := docs.NewFile(root, "links.md")
	var stats atomic.Int32
	stat := func(p string) (os.FileInfo, error) { stats.Add(1); return os.Stat(p) }
	dests := []string{"here.md", "gone.md"}
	for i := range 200 {
		dests = append(dests, "d/f"+itoa(i)+".md")
	}
	tt := wui.NewTester(func(c *wui.Context) {
		wui.Column(c).Children(func() {
			for i, dest := range dests {
				l := wui.Link(c.Key(i), "", "")
				l.Children(func() { wui.Text(c, "链接"+itoa(i)) })
				if fill := mdLinkPreview(d, stat, c, dest); fill != nil {
					wui.TooltipBase(c, l, fill)
				}
			}
		})
	}, 600, 4000)
	for range 5 {
		tt.Frame()
	}
	if n := stats.Load(); n != 0 {
		t.Fatalf("没停在链接上，5 帧 stat 了 %d 次", n)
	}
	hover := func(label string) {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("没有 %q", label)
		}
		tt.Move(r.X+r.W/2, r.Y+r.H/2)
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		tt.Frame()
	}
	hover("链接0")
	if !tt.HasText("here.md") || tt.HasText("找不到这个文件") || stats.Load() == 0 {
		t.Fatalf("停在 here.md 上：%q，stat %d 次", tt.Texts(), stats.Load())
	}
	hover("链接1")
	if !tt.HasText("gone.md") || !tt.HasText("找不到这个文件") {
		t.Fatalf("停在 gone.md 上：%q", tt.Texts())
	}
}
