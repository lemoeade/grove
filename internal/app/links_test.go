package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// 终端里 ⌘点击：仓库里的 path:行 固定打开并跳行、相对终端目录、~/、file://、目录在文件树里显示；
// 仓库外的文件也能开；网址和找不到的路径交回给终端。
func TestOpenLink(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	outside := filepath.Join(home, "notes.txt")
	if err := os.WriteFile(outside, []byte("一\n二\n三\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "guide.md"), []byte("# 指南\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, wait := newTestApp(t, ws)
	r := a.Ws.Repos[0]
	loaded := func(d *docs.Doc) func() bool { return func() bool { return !d.Loading && d.Buf != nil } }
	line := func(d *docs.Doc) int { p, _ := d.Cursor(); return p.Line }

	for _, link := range []string{"https://example.org", "mailto:a@b.c", "nope.txt:3", "/no/such/file"} {
		if a.MD().OpenLink(root, link) {
			t.Errorf("%q 不该由应用打开", link)
		}
	}
	if len(a.Ws.Editor.Docs) != 0 {
		t.Fatalf("没打开东西却多了标签：%d", len(a.Ws.Editor.Docs))
	}

	if !a.MD().OpenLink(root, "a.txt:20") || !a.Win().WantsFocus(FocusEditor) {
		t.Fatal("a.txt:20 没打开")
	}
	d := a.Ed().CurrentDoc()
	if d.Rel != "a.txt" || !d.Pinned || d.Kind != docs.File {
		t.Fatalf("a.txt:20 打开的是 %+v", d)
	}
	wait("读 a.txt", loaded(d))
	if line(d) != 19 {
		t.Fatalf("a.txt:20 光标在第 %d 行", line(d)+1)
	}

	// 相对终端现在的目录：在 docs 里 ⌘点 ../a.txt:5:3
	if !a.MD().OpenLink(filepath.Join(root, "docs"), "../a.txt:5:3") {
		t.Fatal("../a.txt:5:3 没打开")
	}
	if c := a.Ed().CurrentDoc(); c != d || line(d) != 4 {
		t.Fatalf("../a.txt:5:3 应在同一个标签里跳到第 5 行：%v 第 %d 行", c == d, line(d)+1)
	}
	if !a.MD().OpenLink(filepath.Join(root, "docs"), "guide.md") || a.Ed().CurrentDoc().Rel != "docs/guide.md" {
		t.Fatalf("docs 里的 guide.md 没打开：%+v", a.Ed().CurrentDoc())
	}

	// file:// 和 ~/ 都能开仓库外的文件
	if !a.MD().OpenLink(root, "file://"+root+"/README.md") || a.Ed().CurrentDoc().Rel != "README.md" {
		t.Fatalf("file:// 没打开 README.md：%+v", a.Ed().CurrentDoc())
	}
	if !a.MD().OpenLink(root, "~/notes.txt:2") {
		t.Fatal("~/notes.txt:2 没打开")
	}
	o := a.Ed().CurrentDoc()
	if o.Abs != outside || o.Kind != docs.File {
		t.Fatalf("~/notes.txt 打开的是 %+v", o)
	}
	wait("读 notes.txt", loaded(o))
	if line(o) != 1 {
		t.Fatalf("~/notes.txt:2 光标在第 %d 行", line(o)+1)
	}

	// 仓库里的目录：在文件树里显示；仓库外的目录交回给终端
	n := len(a.Ws.Editor.Docs)
	a.W.Lay.Sidebar = false
	if !a.MD().OpenLink(root, "./docs") || !a.W.Lay.Sidebar || a.W.Lay.SidebarMode != workspace.ModeFiles {
		t.Fatal("./docs 没在文件树里显示")
	}
	wait("文件列表", func() bool { return FilesOf(r).Loaded && a.Tree().TreeSelRow() >= 0 })
	if row := a.Tree().TreeRows()[a.Tree().TreeSelRow()]; !row.Dir || row.Path != "docs" {
		t.Fatalf("选中的是 %+v", row)
	}
	if a.MD().OpenLink(root, home) || len(a.Ws.Editor.Docs) != n {
		t.Fatal("仓库外的目录不该由应用打开")
	}
}

// 预览认过的行内代码记着有上限（两代各一半）：一直在问的（画着的）总留着，不问的挤掉；记的总数不过 mdCodeLinkMax。
func TestCodeLinkCacheBounded(t *testing.T) {
	st := &codeLinkState{cur: map[string]codeLink{}}
	hot := codeLink{dest: "/r/hot.go"}
	st.put("hot.go", hot)
	for i := range 3 * mdCodeLinkMax {
		st.put(fmt.Sprintf("f%d.go", i), codeLink{})
		if i%100 == 0 { // 画着的那条每帧都问：从旧的一代挪回新的
			if _, ok := st.cur["hot.go"]; !ok {
				if l, ok := st.old["hot.go"]; ok {
					st.put("hot.go", l)
				}
			}
		}
		if n := len(st.cur) + len(st.old); n > mdCodeLinkMax {
			t.Fatalf("记了 %d 条，超过 %d", n, mdCodeLinkMax)
		}
	}
	l, ok := st.cur["hot.go"]
	if !ok {
		l, ok = st.old["hot.go"]
	}
	if !ok || l.dest != hot.dest {
		t.Error("一直在问的那条被挤掉了")
	}
	// 行内代码是源码的一截：键抄一份，不然改一次字、记一条，就多留着一整篇旧源码
	code := strings.Clone("new.go")
	st.put(code, codeLink{})
	for k := range st.cur {
		if unsafe.StringData(k) == unsafe.StringData(code) {
			t.Error("记着的键没抄一份")
		}
	}
}

// TerminalLink / OpenLink / MarkdownLink：拦截危险协议与远程 file://，绝不落回 mygo OpenURL；
// 放行安全 https/mailto 与仓库内文件；MarkdownLink 打开 file:///.../100%25.md 不二次解码。
func TestUnsafeLinksNotOpened(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("a.txt", "line1\nline2\nline3\n")
	alpha.Write("100%.md", "# 百\n")
	alpha.Write("100%20.md", "# 百分二十\n")
	alpha.Write("index.md", "# 首页\n")
	alpha.Commit("links")

	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	var opened []string
	a.W.Host.OpenURL = func(u string) error {
		opened = append(opened, u)
		return nil
	}

	// 仓库外的 .app 目录（模拟 /System/Applications/Calculator.app）
	fakeApp := filepath.Join(t.TempDir(), "Calculator.app")
	if err := os.MkdirAll(fakeApp, 0o755); err != nil {
		t.Fatal(err)
	}

	// 危险链接：TerminalLink 一律返回 true（绝不交给 mygo 默认 OpenURL），且绝不调 Host.OpenURL
	blocked := []struct {
		link      string
		wantToast string
	}{
		{"FILE:///tmp/nonexistent-evil-pass3.command", "不打开 file: 链接"},
		{"file:///System/Applications/Calculator.app", "不打开 file: 链接"},
		{"file://" + fakeApp, "不打开 file: 链接"},
		{"shortcuts://run-shortcut?name=pwn", "不打开 shortcuts: 链接"},
		{"file://attacker/x", "不打开 file: 链接"},
		{"javascript:alert(1)", "不打开 javascript: 链接"},
		{"https://example.org/a\nfoo", "不打开这个链接："},
		{"https://example.org/a\\foo", "不打开这个链接："},
		{"https://example.org/a\x00foo", "不打开这个链接："},
	}
	for _, tc := range blocked {
		a.Ws.saying = Saying{}
		if !a.MD().TerminalLink(r.Root, tc.link) {
			t.Errorf("TerminalLink(%q) 返回 false，会落回 mygo 未过滤 OpenURL", tc.link)
		}
		if len(opened) != 0 {
			t.Errorf("TerminalLink(%q) 不应调用 Host.OpenURL，实际打开 %v", tc.link, opened)
			opened = nil
		}
		if !strings.Contains(a.Ws.saying.Text, tc.wantToast) {
			t.Errorf("TerminalLink(%q) Toast=%q，应包含 %q", tc.link, a.Ws.saying.Text, tc.wantToast)
		}
	}

	// 找不到的普通路径也必须返回 true，不触发系统打开
	a.Ws.saying = Saying{}
	if !a.MD().TerminalLink(r.Root, "no-such-path.go:10") {
		t.Fatal("找不到的路径 TerminalLink 必须返回 true")
	}
	if len(opened) != 0 {
		t.Fatalf("找不到的路径不应调用 Host.OpenURL：%v", opened)
	}

	// 安全的 https / mailto 通过 Host.OpenURL 打开，并返回 true
	for _, u := range []string{"https://example.org/docs", "mailto:dev@example.org"} {
		if !a.MD().TerminalLink(r.Root, u) {
			t.Fatalf("TerminalLink(%q) 应返回 true", u)
		}
	}
	if !slices.Equal(opened, []string{"https://example.org/docs", "mailto:dev@example.org"}) {
		t.Fatalf("安全链接打开记录不对：%v", opened)
	}
	opened = nil

	// 仓库文件、大小写不敏感 FILE://、file://localhost 都通过 OpenLink 在编辑器打开，不走 Host.OpenURL
	if !a.MD().TerminalLink(r.Root, "a.txt:2") || a.Ed().CurrentDoc() == nil || a.Ed().CurrentDoc().Rel != "a.txt" {
		t.Fatalf("TerminalLink 打开仓库文件失败：%+v", a.Ed().CurrentDoc())
	}
	if !a.MD().TerminalLink(r.Root, "FILE://"+filepath.Join(r.Root, "index.md")) || a.Ed().CurrentDoc().Rel != "index.md" {
		t.Fatalf("FILE:// 大小写不敏感打开失败：%+v", a.Ed().CurrentDoc())
	}
	if !a.MD().TerminalLink(r.Root, "file://LOCALHOST"+filepath.Join(r.Root, "a.txt")) || a.Ed().CurrentDoc().Rel != "a.txt" {
		t.Fatalf("file://LOCALHOST 打开失败：%+v", a.Ed().CurrentDoc())
	}
	// rg / ls / eza 的 OSC 8 链接写的是 file://<本机主机名>/路径：带不带 .local、大小写都当本机
	if host, err := os.Hostname(); err == nil && host != "" {
		for _, h := range []string{host, strings.ToUpper(host), strings.TrimSuffix(host, ".local") + ".local"} {
			a.MD().TerminalLink(r.Root, "a.txt") // 先切到别的标签，看主机名链接确实切回 index.md
			if !a.MD().TerminalLink(r.Root, "file://"+h+filepath.Join(r.Root, "index.md")) || a.Ed().CurrentDoc() == nil || a.Ed().CurrentDoc().Rel != "index.md" {
				t.Fatalf("file://%s 本机主机名打开失败：%+v toast=%q", h, a.Ed().CurrentDoc(), a.Ws.saying.Text)
			}
		}
	}
	if a.MD().OpenLink(r.Root, "file://attacker"+filepath.Join(r.Root, "a.txt")) {
		t.Fatal("OpenLink 不应接受非 localhost 的 file:// 主机")
	}
	if a.MD().OpenLink(r.Root, "shortcuts://run-shortcut?name=x") {
		t.Fatal("OpenLink 不应接受非 file 协议")
	}
	if len(opened) != 0 {
		t.Fatalf("本地路径不应调用 Host.OpenURL：%v", opened)
	}

	// MarkdownLink 打开 file:///.../100%25.md 与 100%2520.md 不做二次 PathUnescape
	idx := a.Ed().OpenFile(r, "index.md", true)
	wait("读 index.md", func() bool { return !idx.Loading && idx.Buf != nil })

	a.Ws.saying = Saying{}
	a.MD().MarkdownLink(idx, "file://"+filepath.Join(r.Root, "100%25.md"))
	cur := a.Ed().CurrentDoc()
	if cur == nil || cur.Rel != "100%.md" || !cur.Preview {
		t.Fatalf("file:///.../100%%25.md 应打开 100%%.md 预览，实际 doc=%+v toast=%q", cur, a.Ws.saying.Text)
	}
	a.Ws.saying = Saying{}
	a.MD().MarkdownLink(idx, "file://"+filepath.Join(r.Root, "100%2520.md"))
	cur = a.Ed().CurrentDoc()
	if cur == nil || cur.Rel != "100%20.md" || !cur.Preview {
		t.Fatalf("file:///.../100%%2520.md 不应二次解码，实际 doc=%+v toast=%q", cur, a.Ws.saying.Text)
	}

	// 链接指着文件自己（README.md#用法）：就在点的那个预览里滚过去，旁边的预览不把源文件的编辑器翻成预览
	idx = a.Ed().OpenFile(r, "index.md", true)
	idx.Preview = true
	a.MD().MarkdownLink(idx, "index.md#Usage")
	if a.Ed().CurrentDoc() != idx || idx.Anchor != "usage" || !idx.Preview {
		t.Errorf("就地预览：当前是它 %v，Anchor %q，预览 %v", a.Ed().CurrentDoc() == idx, idx.Anchor, idx.Preview)
	}
	idx.Preview, idx.Anchor = false, ""
	a.Ed().ToggleSidePreview()
	side := a.Ed().SidePreviewOf(idx)
	a.MD().MarkdownLink(side, "index.md#usage")
	if side.Anchor != "usage" || idx.Anchor != "" || idx.Preview {
		t.Errorf("旁边的预览：Anchor %q，源文件 Anchor %q 预览 %v", side.Anchor, idx.Anchor, idx.Preview)
	}
	// 锁定的预览不跟着换，源文件那组可能正显示着别的标签：点指着它自己的链接只滚预览，别的组不动
	a.Ed().LockPreview(side)
	txt := a.Ed().OpenFile(r, "a.txt", true)
	side.Anchor = ""
	a.MD().MarkdownLink(side, "./index.md#usage")
	if side.Anchor != "usage" || a.Ed().CurrentDoc() != txt {
		t.Errorf("锁定的预览：Anchor %q，当前标签 %q（该还是 a.txt）", side.Anchor, a.Ed().CurrentDoc().Title)
	}
}
