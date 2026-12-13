package ui

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// 临时仓库里的 Markdown：⇧⌘V 切到预览，表格和本地图片显示出来；点链接——网址交给系统浏览器（测试里换掉）、
// 相对路径的 Markdown 直接开成预览、带 :行 的文件在编辑器里跳过去、#标题 滚到那个标题、
// 找不到的文件和不认识的协议给提示；再按 ⇧⌘V 回到源码、焦点给编辑器。预览状态随会话保存。
func TestMarkdownPreview(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	var b strings.Builder
	b.WriteString("# 指南\n\n[网站](https://example.com/x) · [另一篇](other.md#第二节) · [代码](../a.txt:3) · " +
		"[没有的](nope.md) · [奇怪的](vscode://open) · [跳到结尾](#结尾一节)\n\n" +
		"| 名字 | 说明 |\n| --- | --- |\n| 甲 | 单元格一 |\n| 乙 | 单元格二 |\n\n![示意图](pic.png)\n\n")
	for i := range 80 {
		b.WriteString("第 " + itoa(i+1) + " 段，撑开页面。\n\n")
	}
	b.WriteString("## 结尾一节\n\n")
	for i := range 40 {
		b.WriteString("结尾第 " + itoa(i+1) + " 段。\n\n")
	}
	write := func(rel, s string) {
		p := filepath.Join(root, "docs", rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("guide.md", b.String())
	write("other.md", "# 另一篇\n\n另一篇的正文\n\n## 第二节\n\n第二节的正文\n")
	img := image.NewRGBA(image.Rect(0, 0, 300, 30))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	img.Set(0, 0, color.Black)
	f, err := os.Create(filepath.Join(root, "docs", "pic.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	f.Close()

	stateDir := t.TempDir()
	a, tt, wait := newUI(t, ws, stateDir)
	var opened []string
	uitest.OnOpenURL(a, func(u string) error { opened = append(opened, u); return nil })
	r := uitest.Repos(a)[0]
	a.Ed().OpenFile(r, "docs/guide.md", true)
	a.Win().RequestFocus(app.FocusEditor)
	wait("打开 guide.md", func() bool { return tt.Focused("编辑 guide.md") })
	guide := a.Ed().CurrentDoc()

	tt.Key(wui.Shift|wui.Cmd, wui.KeyV)
	wait("预览", func() bool { return uitest.Previewing(guide) && tt.HasText("单元格二") && tt.HasText("网站") })
	if _, ok := tt.Find("预览 guide.md"); !ok {
		t.Fatal("没有预览区")
	}
	if tt.HasText("| 名字") {
		t.Fatal("表格还是源码")
	}
	wait("图片读好", func() bool {
		rc, ok := tt.Find("示意图")
		return ok && rc.H > 0 && rc.W/rc.H > 8 // 300×30 的图；没读好时是一小块写着说明的占位
	})

	// 网址交给系统浏览器
	mustClick(t, tt, "网站")
	if !slices.Equal(opened, []string{"https://example.com/x"}) {
		t.Fatalf("打开的网址 %q", opened)
	}

	// #标题：滚到结尾那一节
	if rc, ok := tt.Visible("结尾一节"); ok && rc.H > 0 {
		t.Fatalf("结尾一节一开始就在窗口里 %+v", rc)
	}
	mustClick(t, tt, "跳到结尾")
	wait("滚到结尾", func() bool {
		rc, ok := tt.Visible("结尾一节")
		return ok && rc.H > 0 && rc.Y < 160 && uitest.Anchor(guide) == "" // 滚到最上面
	})

	// 找不到的文件、不认识的协议：提示，不开
	toTop(tt, wait, "没有的")
	mustClick(t, tt, "没有的")
	wait("找不到的提示", func() bool { return tt.HasText("找不到 nope.md") })
	mustClick(t, tt, "奇怪的")
	wait("协议的提示", func() bool { return tt.HasText("不打开 vscode: 链接") })
	if len(opened) != 1 || len(uitest.Docs(a)) != 1 {
		t.Fatalf("不该开：网址 %q，标签 %d", opened, len(uitest.Docs(a)))
	}

	// 相对路径的 Markdown：开成预览，滚到 #第二节
	mustClick(t, tt, "另一篇")
	wait("另一篇的预览", func() bool {
		d := a.Ed().CurrentDoc()
		return d != guide && uitest.Rel(d) == "docs/other.md" && uitest.Previewing(d) && tt.HasText("第二节的正文")
	})

	// 带行号的文件：编辑器里跳过去
	a.Ed().SelectDoc(slices.Index(uitest.Docs(a), guide))
	wait("回到 guide 的预览", func() bool { return tt.HasText("单元格二") })
	toTop(tt, wait, "代码")
	mustClick(t, tt, "代码")
	wait("a.txt 第 3 行", func() bool {
		d := a.Ed().CurrentDoc()
		p, ok := d.Cursor()
		return uitest.Rel(d) == "a.txt" && ok && p.Line == 2 && tt.Focused("编辑 a.txt")
	})

	// 预览状态随会话保存；⇧⌘V 回到源码，焦点给编辑器
	a.Flush()
	st, err := uitest.LoadState(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	var previews []string
	for _, x := range st.Sessions[ws].Tabs {
		if x.Preview {
			previews = append(previews, filepath.Base(x.Path))
		}
	}
	if !slices.Equal(previews, []string{"guide.md", "other.md"}) {
		t.Fatalf("存下来的预览 %q", previews)
	}
	a.Ed().SelectDoc(slices.Index(uitest.Docs(a), guide))
	wait("guide 的预览", func() bool { return tt.HasText("单元格二") })
	tt.Key(wui.Shift|wui.Cmd, wui.KeyV)
	wait("回到源码", func() bool { return !uitest.Previewing(guide) && tt.Focused("编辑 guide.md") })
	if a.Exec("view.markdownPreview"); !uitest.Previewing(guide) {
		t.Fatal("命令没切")
	}
	a.Ed().SelectDoc(slices.IndexFunc(uitest.Docs(a), func(d *docs.Doc) bool { return uitest.Rel(d) == "a.txt" }))
	tt.Frame()
	if a.CanRun(app.Find("view.markdownPreview")) {
		t.Fatal("不是 Markdown 也能预览")
	}
}

// toTop 把预览滚回最上面，等 s 露出来。
func toTop(tt *uitest.Tester, wait func(string, func() bool), s string) {
	tt.Move(700, 400)
	tt.Scroll(700, 400, 0, -100000)
	wait("滚回顶上", func() bool { rc, ok := tt.Visible(s); return ok && rc.H > 0 && rc.Y < 300 })
}

// 这个文件是 Markdown 预览的测试里要标签条、状态栏和真编辑器的那几处，合到一起以后再开。

// 状态栏里的缩进按语言：Markdown 是 2 个空格。
func TestMarkdownIndentStatus(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	writeDoc(t, root, "guide.md", "# 指南\n")
	a, tt, wait := newUI(t, ws, "")
	a.Ed().OpenFile(uitest.Repos(a)[0], "guide.md", true)
	a.Win().RequestFocus(app.FocusEditor)
	wait("打开 guide.md", func() bool { return tt.Focused("编辑 guide.md") })
	mustText(t, tt, "空格 2")
}

// Markdown 标签条上只有“在旁边打开预览”，没有眼睛；就地预览里留一个回源码的按钮。
func TestMarkdownPreviewButtons(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	writeDoc(t, root, "one.md", "# 第一篇\n")
	a, tt, wait := newUI(t, ws, "")
	one := a.Ed().OpenFile(uitest.Repos(a)[0], "one.md", true)
	a.Win().RequestFocus(app.FocusEditor)
	wait("打开 one.md", func() bool { return tt.Focused("编辑 one.md") })
	if _, ok := tt.Find(app.Tip(i18n.T("Markdown 预览"), "view.markdownPreview")); ok {
		t.Fatal("Markdown 标签条上还有眼睛")
	}
	mustClick(t, tt, "在旁边打开预览（左右并排，跟着编辑器滚）（⌥⇧⌘V）")
	wait("并排预览", func() bool { return a.Ed().SidePreviewOf(one) != nil && tt.HasText("第一篇") })
	a.Ed().FocusGroup(a.Ed().GroupOf(one))
	a.Exec("view.markdownPreview")
	wait("就地预览", func() bool { return uitest.Previewing(one) })
	if _, ok := tt.Find(app.Tip(i18n.T("显示源码"), "view.markdownPreview")); !ok {
		t.Fatal("就地预览里没有回源码的按钮")
	}
}

// 软换行按文件类型：默认只给 Markdown 和纯文本换行；⌥Z（编辑器有焦点时也能按）只换当前标签，设置不动，
// 切回和设置一样就又跟着设置；设置改成"所有文件""关"，没按过 ⌥Z 的标签跟着变。显示空白字符改了马上套上、存进 state.json。
func TestEditorDisplayOptions(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	a, tt, wait := newUI(t, ws, stateDir)
	r := uitest.Repos(a)[0]
	open := func(name string) *docs.Doc {
		t.Helper()
		a.Ed().OpenFile(r, name, true)
		a.Win().RequestFocus(app.FocusEditor)
		wait("打开 "+name, func() bool { return tt.Focused("编辑 " + name) })
		return a.Ed().CurrentDoc()
	}
	on := func(id string) bool { return uitest.CmdChecked(a, id) }
	checked := func() bool { return on("view.softWrap") }
	d := open("a.txt")
	txt := uitest.Text(d)
	if !d.SoftWrap() || !checked() {
		t.Fatal("纯文本默认该软换行")
	}

	tt.Key(wui.Alt, wui.KeyZ)
	wait("a.txt 关软换行", func() bool { return !d.SoftWrap() && !checked() })
	if uitest.Text(d) != txt {
		t.Fatal("⌥Z 往文件里打了字")
	}
	if uitest.Settings(a).Wrap != "" {
		t.Fatalf("⌥Z 改了设置：%q", uitest.Settings(a).Wrap)
	}

	g := open("main.go")
	if g.SoftWrap() || checked() {
		t.Fatal("代码文件默认不该软换行")
	}
	tt.Key(wui.Alt, wui.KeyZ)
	wait("main.go 软换行", func() bool { return g.SoftWrap() && checked() })
	if d.SoftWrap() {
		t.Fatal("⌥Z 连别的标签也换了")
	}

	// 设置改成都不换：按过 ⌥Z 的照它自己的；main.go 再按一次和设置一样了，又跟着设置
	uitest.Settings(a).Wrap = "off"
	tt.Frame()
	if !g.SoftWrap() || d.SoftWrap() {
		t.Fatalf("设置关：main.go %v a.txt %v", g.SoftWrap(), d.SoftWrap())
	}
	tt.Key(wui.Alt, wui.KeyZ)
	wait("main.go 关软换行", func() bool { return !g.SoftWrap() })
	uitest.Settings(a).Wrap = "all"
	tt.Frame()
	if !g.SoftWrap() || d.SoftWrap() {
		t.Fatalf("设置所有文件：main.go %v（该跟着设置）a.txt %v（按过 ⌥Z 关的）", g.SoftWrap(), d.SoftWrap())
	}

	d = open("a.txt")
	a.Exec("view.whitespace")
	tt.Frame()
	if !on("view.whitespace") {
		t.Fatal("空白字符没打开")
	}
	st, err := uitest.LoadState(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Settings.Whitespace != "all" {
		t.Fatalf("没存：%+v", st.Settings)
	}

	// 缩进：纯文本按语言是 4 个空格；设置里改成 8 个空格，状态栏和编辑器马上跟上
	mustText(t, tt, "空格 4")
	uitest.Settings(a).Indent = "8"
	tt.Frame()
	mustText(t, tt, "空格 8")
	if d.TabSize() != 8 || d.IndentStyle() != text.IndentSpaces {
		t.Fatalf("缩进 %d %v", d.TabSize(), d.IndentStyle())
	}
	// 制表符也按 8 格画（以前 Style.Tab 没人设，总是 4）
	tt.Frame()
	if g, ok := d.EditorView().(interface{ TabWidth() int }); !ok || g.TabWidth() != 8 {
		t.Fatalf("editor tab width wrong (ok %v), want 8", ok)
	}
	uitest.Settings(a).Indent = "tab"
	tt.Frame()
	tt.Frame()
	mustText(t, tt, "Tab 4")
	if g := d.EditorView().(interface{ TabWidth() int }); g.TabWidth() != 4 {
		t.Fatalf("editor tab width with tabs = %d, want 4", g.TabWidth())
	}
}
