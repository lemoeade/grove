package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// 中文输入法敲出来的全角开头、末尾的冒号行号、名字后面的＠，都当半角的；文件名中间的全角标点不动。
func TestPaletteQuery(t *testing.T) {
	for in, want := range map[string]string{
		"：12": ":12", "：3：2": ":3:2", "》提交": ">提交", "＞x": ">x", "＠foo": "@foo", "＃foo": "#foo", "！build": "!build", "？": "?",
		"a.go：7": "a.go:7", "a.go：7：3": "a.go:7:3", "a.go:7：": "a.go:7:", "a.go＠start": "a.go@start",
		"会议：纪要.md": "会议：纪要.md", "a！b》c": "a！b》c", "": "", "a.go:7": "a.go:7",
	} {
		if got := paletteQuery(in); got != want {
			t.Errorf("%q → %q，应为 %q", in, got, want)
		}
	}
}

// 编译器、grep 的一行只留“文件:行:列”；名字里带时间的不是。
func TestDropMessage(t *testing.T) {
	for in, want := range map[string]string{
		"handlers/orders.go:12:3: undefined: x": "handlers/orders.go:12:3",
		"a.go:12: x := 1":                       "a.go:12",
		"a.go:12:x := 1":                        "a.go:12",
		`C:\src\a.go:12:3: bad`:                 `C:\src\a.go:12:3`,
		"notes 10:30 meeting.md":                "notes 10:30 meeting.md",
		"a.go:12:3:":                            "a.go:12:3:",
		"a.go:12":                               "a.go:12",
		"a.go: 12":                              "a.go: 12",
	} {
		if got := dropMessage(in); got != want {
			t.Errorf("%q → %q，应为 %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"./src/a.ts": "src/a.ts", "../../a": "a", "~/x/y": "x/y", "/etc/hosts": "/etc/hosts", "a/b": "a/b"} {
		if got := plainPath(in); got != want {
			t.Errorf("plainPath(%q) = %q，应为 %q", in, got, want)
		}
	}
}

// ":" 只跳行：没敲行号时说能敲几到几，不列文件；比最后一行大的跳到最后一行。
func TestPaletteLine(t *testing.T) {
	one := testutil.NewRepo(t, "one")
	one.Write("a.go", strings.Repeat("line\n", 20)+"end")
	one.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, one.Root))
	t.Cleanup(a.Close)
	a.Ed().OpenFile(a.Ws.Repos[0], "a.go", true)
	d := a.Ed().CurrentDoc()
	wait("读 a.go", func() bool { return d.Buf != nil })
	p := &a.Ws.Palette
	for _, q := range []string{":", "：", ":abc", ":0", ": "} {
		a.Palette().OpenPalette(q)
		a.Palette().UpdatePalette()
		if len(p.Items) != 0 || p.Note != "输入行号，1 到 21（后面可以接 :列号）" {
			t.Errorf("%q：%v %q", q, itemTexts(p.Items), p.Note)
		}
	}
	a.Palette().OpenPalette("：99999")
	a.Palette().UpdatePalette()
	if got := itemTexts(p.Items); !slices.Equal(got, []string{"跳到最后一行"}) || p.Items[0].Detail != "a.go 只有 21 行" {
		t.Fatalf("：99999：%v %+v", got, p.Items)
	}
	a.Palette().AcceptPalette(0)
	if pos, _ := d.Cursor(); pos.Line != 20 {
		t.Errorf("光标在 %+v，应在最后一行", pos)
	}
}

// 粘来的路径直接打开，带行号的跳过去；仓库外的也行。没有这个文件时当名字找。
func TestPalettePath(t *testing.T) {
	one := testutil.NewRepo(t, "one")
	one.Write("src/a@2x.ts", "1\n2\n3\n")
	one.Write("src/lib/b.ts", "1\n2\n3\n")
	one.Commit("初始")
	two := testutil.NewRepo(t, "two")
	two.Write("src/lib/b.ts", "1\n2\n3\n")
	two.Commit("初始")
	home := t.TempDir()
	t.Setenv("HOME", home)
	outside := filepath.Join(home, "notes.txt")
	if err := os.WriteFile(outside, []byte("1\n2\n3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, wait := newTestApp(t, testutil.Workspace(t, one.Root, two.Root))
	t.Cleanup(a.Close)
	p := &a.Ws.Palette
	a.Palette().OpenPalette("")
	wait("读文件列表", func() bool { return FilesOf(a.Ws.Repos[0]).Loaded && FilesOf(a.Ws.Repos[1]).Loaded })
	open := func(q string) (string, int) {
		a.Palette().OpenPalette(q)
		a.Palette().UpdatePalette()
		if len(p.Items) != 1 || p.Sel != 0 {
			t.Fatalf("%q：%v %q", q, itemTexts(p.Items), p.Note)
		}
		a.Palette().AcceptPalette(0)
		d := a.Ed().CurrentDoc()
		wait("读 "+q, func() bool { return d.Buf != nil })
		pos, _ := d.Cursor()
		if p.Open || !a.Win().WantsFocus(FocusEditor) {
			t.Errorf("%q：面板开着 %v", q, p.Open)
		}
		return d.Abs, pos.Line + 1
	}
	b1, b2 := filepath.Join(one.Root, "src", "lib", "b.ts"), filepath.Join(two.Root, "src", "lib", "b.ts")
	for _, c := range []struct {
		q, abs string
		line   int
	}{
		{b2 + ":2", b2, 2},
		{b1 + ":3:1: error: 没有 x", b1, 3},
		{outside + ":2", outside, 2},
		{"~/notes.txt:3", outside, 3},
		{filepath.Join(one.Root, "src", "a@2x.ts"), filepath.Join(one.Root, "src", "a@2x.ts"), 1},
		{"./lib/b.ts:2", b1, 2}, // 从当前文件 one/src/a@2x.ts 的目录算起
		{"../a@2x.ts:3", filepath.Join(one.Root, "src", "a@2x.ts"), 3},
	} {
		if abs, line := open(c.q); abs != c.abs || line != c.line {
			t.Errorf("%q 打开了 %s:%d，应为 %s:%d", c.q, abs, line, c.abs, c.line)
		}
	}
	// 仓库外的写成 ~/…
	a.Palette().OpenPalette(outside)
	a.Palette().UpdatePalette()
	if it := p.Items[0]; it.Text != "~/notes.txt" || it.Text[it.Name:] != "notes.txt" {
		t.Errorf("仓库外的文件：%+v", it)
	}
	// 目录、没有的文件：当名字找
	for _, q := range []string{"./src/lib/b", "./lib/b.t", "../../b.ts"} {
		a.Palette().OpenPalette(q)
		a.Palette().UpdatePalette()
		if len(p.Items) != 2 {
			t.Errorf("%q：%v %q", q, itemTexts(p.Items), p.Note)
		}
	}
	a.Palette().OpenPalette(one.Root)
	a.Palette().UpdatePalette()
	if slices.ContainsFunc(p.Items, func(it PaletteItem) bool { return it.outside != "" }) {
		t.Errorf("目录不该当文件：%v", itemTexts(p.Items))
	}
}

// 最近打开的里删掉的不列；Git 忽略的打开过就按名字找得到，删了就没有了。
func TestPaletteRecentGone(t *testing.T) {
	one := testutil.NewRepo(t, "one")
	one.Write(".gitignore", ".env.local\n")
	one.Write("a.go", "1\n")
	one.Write("b.go", "1\n")
	one.Write(".env.local", "A=1\n")
	one.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, one.Root))
	t.Cleanup(a.Close)
	r, p := a.Ws.Repos[0], &a.Ws.Palette
	a.Palette().OpenPalette("env")
	wait("读文件列表", func() bool { return FilesOf(r).Loaded })
	a.Palette().UpdatePalette()
	if len(p.Items) != 1 || p.Items[0].Kind != ItemSearch {
		t.Fatalf("没打开过的忽略文件不列：%v", itemTexts(p.Items))
	}
	for _, f := range []string{"b.go", ".env.local", "a.go"} {
		a.Ed().OpenFile(r, f, true)
	}
	find := func(q string) []string {
		a.Palette().OpenPalette(q)
		a.Palette().UpdatePalette()
		return itemTexts(p.Items)
	}
	if got := find("env"); !slices.Equal(got, []string{".env.local"}) {
		t.Errorf("打开过的忽略文件：%v", got)
	}
	if got := find(""); !slices.Equal(got, []string{".env.local", "b.go"}) {
		t.Errorf("最近打开：%v", got)
	}
	os.Remove(filepath.Join(one.Root, "b.go"))
	os.Remove(filepath.Join(one.Root, ".env.local"))
	a.Tree().LoadFiles(r)
	wait("重读文件列表", func() bool { return !FilesOf(r).Has("b.go") })
	if got := find(""); len(got) != 0 {
		t.Errorf("删掉的还在最近打开里：%v", got)
	}
	if got := find("env"); len(got) != 1 || p.Items[0].Kind != ItemSearch {
		t.Errorf("删掉的还找得到：%v", got)
	}
}

// ">" 里没有对得上的命令时，只剩“在终端运行”，不预选；">term " 写出默认的 shell 是哪一个。
func TestPaletteNoCommand(t *testing.T) {
	_, _, ws := paletteRepos(t)
	a, _ := newTestApp(t, ws)
	p := &a.Ws.Palette
	a.Palette().OpenPalette(">zzqx")
	a.Palette().UpdatePalette()
	if len(p.Items) != 1 || p.Items[0].Kind != ItemTerm || p.Sel != -1 {
		t.Errorf(">zzqx：%v sel=%d", itemTexts(p.Items), p.Sel)
	}
	t.Setenv("SHELL", "/bin/zsh")
	a.Palette().OpenPalette(">term ")
	a.Palette().UpdatePalette()
	if len(p.Items) == 0 || p.Items[0].Detail != strings.Join(workspace.DefaultShellCommand("/bin/zsh"), " ") {
		t.Errorf(">term：%+v", p.Items)
	}
}

// 文件列表、本地历史还在读，符号索引还在建时，说明前面转圈；读完了不转。
func TestPaletteReading(t *testing.T) {
	_, _, ws := paletteRepos(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	p := &a.Ws.Palette
	ask := func(q string) {
		a.Palette().OpenPalette(q)
		a.Palette().UpdatePalette()
	}
	if ask("zzqx"); p.Note != "正在读文件列表…" || !p.Reading() {
		t.Errorf("文件列表没读完：%q %v", p.Note, p.Reading())
	}
	wait("读文件列表", func() bool { return FilesOf(a.Ws.Repos[0]).Loaded && FilesOf(a.Ws.Repos[1]).Loaded })
	if a.Palette().UpdatePalette(); p.Reading() {
		t.Errorf("读完了还在转：%q", p.Note)
	}
	for q, note := range map[string]string{"#zzqx": "没有匹配的符号", ">restore ": "本地历史里没有删掉的文件"} {
		if ask(q); !p.Reading() {
			t.Errorf("%q 没读完该转：%q", q, p.Note)
		}
		wait(q, func() bool { a.Palette().UpdatePalette(); return p.Note == note })
		if p.Reading() {
			t.Errorf("%q 读完了还在转", q)
		}
	}
}
