package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/outline"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/watch"
)

// 文件树里的符号链接：整棵读时已跟踪的看索引（mode 120000）、未跟踪的看磁盘，指向目录的在树里也是文件；
// 增量刷新新加的链接也认出来、删了的去掉，普通文件和链接互换也认得出，都不整棵读；悬停提示第一段是"→ 目标"。
func TestTreeLinks(t *testing.T) {
	r0 := testutil.NewRepo(t, "links")
	r0.Write("a.txt", "a\n")
	r0.Write("src/b.go", "package src\n")
	link := func(target, p string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(r0.Root, filepath.FromSlash(p))); err != nil {
			t.Fatal(err)
		}
	}
	link("a.txt", "l")
	link("src", "dl")
	link("nope", "bad")
	r0.Commit("初始")
	link("../a.txt", "src/ul") // 未跟踪
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	r := a.Ws.Repos[0]
	var calls atomic.Int32
	old := a.W.Proc.LsFiles
	a.W.Proc.LsFiles = func(ctx context.Context, root string) (git.Listing, error) { calls.Add(1); return old(ctx, root) }
	t.Cleanup(func() { a.W.Proc.LsFiles = old })
	a.Repos().RefreshRepo(r, WhyManual)
	a.Tree().EnsureFiles(r)
	wait("读文件树", func() bool { return idle(r)() && hasFile(r, "src/ul") })
	want := map[string]files.Link{"l": {Target: "a.txt"}, "dl": {Target: "src", Dir: true}, "bad": {Target: "nope", Broken: true}, "src/ul": {Target: "../a.txt"}}
	if len(FilesOf(r).Links) != len(want) {
		t.Fatalf("Links %v，要 %v", FilesOf(r).Links, want)
	}
	for p, l := range want {
		if FilesOf(r).Links[p] != l {
			t.Errorf("%s：%v，要 %v", p, FilesOf(r).Links[p], l)
		}
	}
	if !FilesOf(r).Has("dl") || FilesOf(r).Dir("dl") != nil {
		t.Error("指向目录的链接在树里该是一个文件")
	}
	rowFor := func(p string) TreeRow {
		for _, tr := range a.Tree().TreeRows() {
			if tr.Path == p {
				return tr
			}
		}
		t.Fatalf("树里没有 %s", p)
		return TreeRow{}
	}
	if tip := a.Tree().RowTip(rowFor("bad")); tip != "→ nope（目标不存在） · 没有改动" { // 断了的 stat 不到，没有大小和时间
		t.Errorf("断了的链接提示 %q", tip)
	}
	if tip := a.Tree().RowTip(rowFor("l")); !strings.HasPrefix(tip, "→ a.txt · ") {
		t.Errorf("链接提示 %q", tip)
	}

	n := calls.Load()
	src := watch.Change{Files: true, Dirs: []string{"src"}}
	link("b.go", "src/nl")
	a.Repos().watchChanged(r, src)
	wait("新建链接", func() bool { return idle(r)() && !FilesOf(r).Loading && hasFile(r, "src/nl") })
	if FilesOf(r).Links["src/nl"] != (files.Link{Target: "b.go"}) {
		t.Errorf("增量加的链接 %v", FilesOf(r).Links)
	}
	os.Remove(filepath.Join(r0.Root, "src/ul"))
	a.Repos().watchChanged(r, src)
	wait("删链接", func() bool { return idle(r)() && !FilesOf(r).Loading && !FilesOf(r).Has("src/ul") })
	if _, ok := FilesOf(r).Links["src/ul"]; ok {
		t.Error("删了的链接还在 Links 里")
	}
	// 已跟踪的普通文件删掉、同名换成链接：增量刷新认出来，有链接图标；再换回普通文件，图标没了
	os.Remove(filepath.Join(r0.Root, "src/b.go"))
	link("../a.txt", "src/b.go")
	a.Repos().watchChanged(r, src)
	wait("文件换成链接", func() bool {
		return idle(r)() && !FilesOf(r).Loading && FilesOf(r).Links["src/b.go"] == (files.Link{Target: "../a.txt"})
	})
	if !FilesOf(r).Has("src/b.go") {
		t.Error("换成链接的文件不在树里了")
	}
	os.Remove(filepath.Join(r0.Root, "src/b.go"))
	os.WriteFile(filepath.Join(r0.Root, "src/b.go"), []byte("package src\n"), 0o644)
	a.Repos().watchChanged(r, src)
	wait("链接换回文件", func() bool { _, ok := FilesOf(r).Links["src/b.go"]; return idle(r)() && !FilesOf(r).Loading && !ok })
	if !FilesOf(r).Has("src/b.go") || FilesOf(r).Links["src/nl"] != (files.Link{Target: "b.go"}) {
		t.Errorf("换回文件后：在树里 %v，Links %v", FilesOf(r).Has("src/b.go"), FilesOf(r).Links)
	}
	if got := calls.Load() - n; got != 0 {
		t.Errorf("增量刷新整棵读了 %d 次", got)
	}
}

// 指向目录的链接：画成目录行，展开看到里面（Linked、没有状态字母），打开用穿过链接的路径；悬停说"（目录）"，
// 指向上层的是文件行；里面的不能重命名、删、创建副本（说一声），粘贴 / 新建放到链接外面；移动不接，按着 ⌥ 复制出来可以。
func TestDirLinkRows(t *testing.T) {
	r0 := testutil.NewRepo(t, "dirlinks")
	r0.Write("a.txt", "a\n")
	r0.Write("src/b.go", "package src\n")
	for p, target := range map[string]string{"dl": "src", "src/self": "."} {
		if err := os.Symlink(target, filepath.Join(r0.Root, filepath.FromSlash(p))); err != nil {
			t.Fatal(err)
		}
	}
	r0.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	a.Tree().EnsureFiles(r)
	wait("读文件树", func() bool { return idle(r)() && hasFile(r, "dl") && FilesOf(r).Links["dl"].Dir })
	_, dl := treeRow(t, a, "dl")
	if !dl.Dir || !dl.DirLink() || dl.Linked || dl.Open {
		t.Fatalf("链接目录那行 %+v", dl)
	}
	if tip := a.Tree().RowTip(dl); tip != "→ src（目录） · 没有改动" {
		t.Errorf("链接目录提示 %q", tip)
	}
	a.Tree().ToggleDir(r, "src")
	if _, self := treeRow(t, a, "src/self"); self.Dir || a.Tree().RowTip(self) != "→ .（指向上层目录，不展开） · 没有改动" {
		t.Errorf("指向上层的 %+v，提示 %q", self, a.Tree().RowTip(self))
	}
	a.Tree().ToggleDir(r, "dl")
	_, in := treeRow(t, a, "dl/b.go")
	if !in.Linked || in.Code != 0 || in.Dir {
		t.Fatalf("链接里面的 %+v", in)
	}
	if _, self := treeRow(t, a, "dl/self"); !self.Linked || self.Dir {
		t.Errorf("链接里面指向上层的 %+v", self)
	}
	d := a.Ed().OpenFile(r, "dl/b.go", true)
	wait("打开链接里面的", func() bool { return d.Buf != nil && !d.Loading })
	if d.Rel != "dl/b.go" || d.Buf.String() != "package src\n" {
		t.Errorf("打开的 %q：%q", d.Rel, d.Buf.String())
	}
	a.Tree().TrashRows([]TreeRow{in})
	if a.Win().Confirming() != nil || a.Ws.Toast != "链接目录里面的只能打开、复制路径、在访达中显示" {
		t.Errorf("删链接里面的：confirm=%v toast=%q", a.Win().Confirming() != nil, a.Ws.Toast)
	}
	a.Ws.Toast = ""
	a.Tree().DuplicateRows([]TreeRow{in})
	if a.Ws.Toast == "" {
		t.Error("创建副本没说一声")
	}
	if PasteDir(in) != "" || PasteDir(dl) != "" || CanIgnore([]TreeRow{in}) {
		t.Errorf("粘贴到 %q / %q，能忽略 %v", PasteDir(in), PasteDir(dl), CanIgnore([]TreeRow{in}))
	}
	drag := a.Tree().TreeDragOf(in)
	if !drag.Linked() || len(drag.FileRows()) != 1 {
		t.Fatalf("拖着的 %+v", drag)
	}
	a.Ws.Toast = ""
	a.Tree().DropTree(drag, r, "", false)
	if a.Ws.Toast != "链接目录里面的不能移动，按着 ⌥ 拖是复制" || !exists(filepath.Join(r0.Root, "src", "b.go")) {
		t.Fatalf("移动链接里面的：toast=%q", a.Ws.Toast)
	}
	a.Tree().DropTree(drag, r, "", true)
	wait("⌥ 复制出来", func() bool { return idle(r)() && hasFile(r, "b.go") })
	if !exists(filepath.Join(r0.Root, "src", "b.go")) {
		t.Error("复制出来把原来的拿走了")
	}
}

// replacepreview / localhist / hover / palettesym / peek / treedrag / mdimages：拒绝 FIFO 且不阻塞，上限受控。
func TestFIFOsDoNotHang(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	alpha.Write("base.go", "package a\n\nfunc Hello() {}\n")
	alpha.Write("tracked.txt", "line1\nline2\n")
	alpha.Commit("init")
	alpha.Write("tracked.txt", "line1\nchanged\n")

	fifo := filepath.Join(alpha.Root, "fifo.go")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("Mkfifo: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(alpha.Root, "esc.txt")); err != nil {
		t.Fatal(err)
	}

	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws, stateDir)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]

	mustFinish := func(name string, fn func()) {
		t.Helper()
		done := make(chan struct{})
		go func() {
			defer close(done)
			fn()
		}()
		select {
		case <-done:
		case <-time.After(testutil.Budget(2 * time.Second)):
			t.Fatalf("%s 在 FIFO 上阻塞超时", name)
		}
	}

	// 5a. replacepreview.textNow：FIFO、越界符号链接、超大文件均被拒绝且不阻塞
	mustFinish("replacepreview.textNow(FIFO)", func() {
		if _, err := a.Search().textNow(r.Root, "fifo.go"); err == nil {
			t.Error("textNow 应拒绝 FIFO")
		}
	})
	if _, err := a.Search().textNow(r.Root, "esc.txt"); err == nil {
		t.Error("textNow 应拒绝指向仓库外的符号链接")
	}
	if _, err := a.Search().textNow(r.Root, "../../outside"); err == nil {
		t.Error("textNow 应拒绝路径穿越")
	}

	// 5b. localhist.recordLocal：FIFO 与超大文件立刻返回，不阻塞、不写历史
	mustFinish("localhist.recordLocal(FIFO)", func() {
		a.Hist().recordLocal(fifo, history.WhySave)
	})
	if es := a.Hist().LocalHist().Load(fifo).Entries; len(es) != 0 {
		t.Fatalf("FIFO 不应记录本地历史：%d", len(es))
	}

	// 5c. hover.readAround：FIFO 立刻返回 nil；超长单行受限于单行上限
	mustFinish("hover.readAround(FIFO)", func() {
		if lines, _ := readAround(fifo, 0); lines != nil {
			t.Errorf("readAround FIFO 应返回 nil，实际 %v", lines)
		}
	})
	longLinePath := filepath.Join(r.Root, "longline.go")
	if err := os.WriteFile(longLinePath, []byte(strings.Repeat("x", 400<<10)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, at := readAround(longLinePath, 0)
	if len(lines) < 1 || at != 0 || len(lines[0]) > 256<<10 {
		t.Fatalf("readAround 超长单行未封顶：len(lines)=%d at=%d lineLen=%d", len(lines), at, len(lines[0]))
	}

	// 5d. docs.ReadOutline：FIFO 与超大文件立刻返回 nil
	mustFinish("docs.ReadOutline(FIFO)", func() {
		if tree := docs.ReadOutline(fifo, "fifo.go"); tree != nil {
			t.Error("ReadOutline FIFO 应返回 nil")
		}
	})
	bigOutline := filepath.Join(r.Root, "big_outline.go")
	if err := os.WriteFile(bigOutline, make([]byte, outline.MaxBytes+32), 0o644); err != nil {
		t.Fatal(err)
	}
	if tree := docs.ReadOutline(bigOutline, "big_outline.go"); tree != nil {
		t.Error("ReadOutline 超大文件应返回 nil")
	}

	// 5e. peek.PeekStage：磁盘文件被换成 FIFO 时立刻报错，不阻塞
	d := a.Ed().OpenFile(r, "tracked.txt", true)
	wait("读 tracked.txt", func() bool { return d.Buf != nil && d.Base != nil && !d.Loading })
	if !a.Ed().TogglePeek(d, 1) {
		t.Fatal("应能打开第 1 块改动卡")
	}
	trackedAbs := filepath.Join(r.Root, "tracked.txt")
	if err := os.Remove(trackedAbs); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(trackedAbs, 0o600); err != nil {
		t.Fatal(err)
	}
	a.Ed().PeekStage()
	wait("PeekStage FIFO 失败提示", func() bool { return a.Win().Alerting() != nil })
	if al := a.Win().Alerting(); !strings.Contains(al.Msg, files.ErrNotRegular.Error()) {
		t.Fatalf("PeekStage FIFO 错误信息不对：%+v", al)
	}
	a.Win().Dismiss(a.Win().Alerting())

	// 5f. treedrag.copyNode：伪造过期 regular FileInfo 模拟 TOCTOU 换成 FIFO 或符号链接，均拒绝不阻塞
	regFile := filepath.Join(r.Root, "reg.txt")
	if err := os.WriteFile(regFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	staleRegFi, err := os.Lstat(regFile)
	if err != nil {
		t.Fatal(err)
	}
	dst1 := filepath.Join(t.TempDir(), "copied1.txt")
	mustFinish("treedrag.copyNode(FIFO TOCTOU)", func() {
		if err := copyNode(fifo, dst1, staleRegFi); err == nil {
			t.Error("copyNode 遇到 FIFO TOCTOU 应拒绝")
		}
	})
	dst2 := filepath.Join(t.TempDir(), "copied2.txt")
	if err := copyNode(filepath.Join(r.Root, "esc.txt"), dst2, staleRegFi); err == nil {
		t.Error("copyNode 遇到符号链接 TOCTOU 应拒绝")
	}
	if _, err := os.Stat(dst2); !os.IsNotExist(err) {
		t.Fatal("copyNode 符号链接 TOCTOU 不应写出目标文件")
	}

	// 5g. mdimages.readLocalImage：FIFO 立刻返回 ErrNotRegular，不阻塞
	mustFinish("mdimages.readLocalImage(FIFO)", func() {
		if _, err := readLocalImage(r.Root, r.Root, "fifo.go"); !errors.Is(err, files.ErrNotRegular) {
			t.Errorf("readLocalImage FIFO 应返回 ErrNotRegular，实际 %v", err)
		}
	})
}
