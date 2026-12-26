package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/backup"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
)

// hotOpen 在 stateDir 上开一次工作区 ws，放回标签；同一个测试里先后开几次就是退出再启动。
func hotOpen(t *testing.T, ws, stateDir string) (*App, func(string, func() bool)) {
	t.Helper()
	a, wait := newTestAppIn(t, ws, stateDir)
	t.Cleanup(a.Close)
	a.Space().restoreTabs()
	wait("标签读好", func() bool {
		for _, d := range a.Ed().LiveDocs() {
			if d.Loading {
				return false
			}
		}
		return true
	})
	return a, wait
}

// hotFiles 是状态目录里有几份备份。
func hotFiles(t *testing.T, stateDir string) int {
	t.Helper()
	es, err := os.ReadDir(filepath.Join(stateDir, "backup"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return len(es)
}

func hotRepo(t *testing.T) (*testutil.Repo, string) {
	t.Helper()
	r := testutil.NewRepo(t, "hot")
	r.Write("a.txt", "一\r\n二\n三\n")
	r.Write("b.txt", "b\n")
	r.Commit("init")
	return r, testutil.Workspace(t, r.Root)
}

func docAt(a *App, rel string) *docs.Doc {
	for _, d := range a.Ed().LiveDocs() {
		if d.Rel == rel {
			return d
		}
	}
	return nil
}

// 改了没存就退出：不问，磁盘上的文件不动；下次打开还在标签里、还算没保存，撤销回到磁盘上的，每行的换行照旧；存了备份就没了。
func TestHotExit(t *testing.T) {
	r, ws := hotRepo(t)
	state := t.TempDir()
	a, wait := hotOpen(t, ws, state)
	d := a.Ed().OpenFile(a.Ws.Repos[0], "a.txt", true)
	wait("读文件", func() bool { return d.Buf != nil })
	d.Buf.Edit(text.Edit{Text: "零\n"})
	raw, err := d.Encoded()
	if err != nil {
		t.Fatal(err)
	}
	if a.Space().mustAsk(true) {
		t.Fatal("备份得好的不该问")
	}
	a.Flush()
	a.Close()
	if got := readFile(t, r.Root, "a.txt"); got != "一\r\n二\n三\n" {
		t.Fatalf("动了用户的文件：%q", got)
	}

	b, wait := hotOpen(t, ws, state)
	d = docAt(b, "a.txt")
	if d == nil || !d.Modified() || d.Conflict {
		t.Fatalf("没放回来：%+v", d)
	}
	if got, _ := d.Encoded(); string(got) != string(raw) {
		t.Fatalf("放回来的不一样：%q，原来 %q", got, raw)
	}
	d.Buf.Undo()
	if d.Modified() || d.Buf.String() != "一\n二\n三\n" {
		t.Fatalf("撤销没回到磁盘上的：%q", d.Buf.String())
	}
	d.Buf.Redo()
	if err := b.Ed().WriteDoc(d, true); err != nil {
		t.Fatal(err)
	}
	b.Ed().hotTick()
	wait("存了就不留备份", func() bool { return hotFiles(t, state) == 0 })
	if got := readFile(t, r.Root, "a.txt"); got != string(raw) {
		t.Fatalf("存的不对：%q", got)
	}
}

// 停手 HotDelay 以后在后台备份（不用等退出：崩溃了也在）；一直不停手也会备份；撤回去了、关掉不保存的删掉；
// 会话还没记下标签的也开出来。
func TestHotCrash(t *testing.T) {
	_, ws := hotRepo(t)
	state := t.TempDir()
	a, wait := hotOpen(t, ws, state)
	d := a.Ed().OpenFile(a.Ws.Repos[0], "a.txt", true)
	wait("读文件", func() bool { return d.Buf != nil })
	d.Buf.Set("改 1\n")
	a.Ed().hotTick()
	if hotFiles(t, state) != 0 || a.Ws.Editor.hot.timer == nil {
		t.Fatal("还没停手就写了，或者没排计时")
	}
	wait("停手后备份", func() bool { a.Ed().hotTick(); return a.Ws.Editor.hot.kept[d.Abs].done })
	if hotFiles(t, state) != 1 {
		t.Fatal("没写出来")
	}
	// 一直在打字
	w := hotWait{since: time.Now().Add(-hotMost)}
	d.Buf.Set("改 2\n")
	a.Ws.Editor.hot.soon = map[string]hotWait{d.Abs: w}
	a.Ed().hotTick()
	if a.Ws.Editor.hot.kept[d.Abs].ver != d.Buf.Version() {
		t.Fatal("一直不停手的没备份")
	}
	wait("写完", func() bool { return a.Ws.Editor.hot.kept[d.Abs].done })

	// 崩溃：没有 Flush、没有 Close。会话里没有这个标签
	a.Ws.Editor.hot.timer = nil
	a.W.Proc.shared.hot.owner = map[string]*Workspace{}
	b, wait := newTestAppIn(t, ws, copyState(t, state))
	t.Cleanup(b.Close)
	b.Ws.Space.saved = nil
	b.Space().restoreTabs()
	wait("开出来", func() bool { d := docAt(b, "a.txt"); return d != nil && d.Buf != nil })
	d = docAt(b, "a.txt")
	if d.Buf.String() != "改 2\n" || !d.Modified() {
		t.Fatalf("崩溃后拿回来的 %q", d.Buf.String())
	}
	d.Buf.Undo()
	b.Ed().hotTick()
	wait("撤回去就不留", func() bool { return hotFiles(t, b.W.StateDir) == 0 })
	d.Buf.Redo()
	if left := b.Ed().hotKeep(true); len(left) != 0 || hotFiles(t, b.W.StateDir) != 1 {
		t.Fatalf("没备份上：%v", left)
	}
	b.Ed().RemoveDoc(d) // 问过、选了不保存
	b.Ed().hotTick()
	wait("关掉不保存就不留", func() bool { return hotFiles(t, b.W.StateDir) == 0 })
}

func copyState(t *testing.T, dir string) string {
	t.Helper()
	to := t.TempDir()
	if err := os.CopyFS(to, os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	return to
}

// 关着的时候磁盘上变了：冲突条亮着、保存前要问，不悄悄盖掉；磁盘上变成一样的了就不算改过；文件没了的字还在，⌘S 重新建。
func TestHotConflict(t *testing.T) {
	r, ws := hotRepo(t)
	state := t.TempDir()
	a, wait := hotOpen(t, ws, state)
	edit := func(rel, s string) {
		d := a.Ed().OpenFile(a.Ws.Repos[0], rel, true)
		wait("读 "+rel, func() bool { return d.Buf != nil })
		d.Buf.Set(s)
	}
	r.Write("gone.txt", "g\n")
	edit("a.txt", "我的\n")
	edit("b.txt", "一样\n")
	edit("gone.txt", "还在\n")
	if left := a.Ed().hotKeep(true); len(left) != 0 {
		t.Fatalf("留不住 %v", left)
	}
	a.Flush()
	a.Close()
	r.Write("a.txt", "别处改的，长度也不同\n")
	r.Write("b.txt", "一样\n")
	if err := os.Remove(filepath.Join(r.Root, "gone.txt")); err != nil {
		t.Fatal(err)
	}

	b, wait := hotOpen(t, ws, state)
	d := docAt(b, "a.txt")
	if d == nil || !d.Conflict || !d.NeedsOverwrite() || d.Buf.String() != "我的\n" {
		t.Fatalf("该是冲突：%+v", d)
	}
	if d := docAt(b, "b.txt"); d == nil || d.Modified() || d.Conflict {
		t.Fatalf("和磁盘上一样的不算改过：%+v", d)
	}
	d.KeepMine()
	if left := b.Ed().hotKeep(true); len(left) != 0 {
		t.Fatal("留不住")
	}
	if c, _ := b.Ed().backups().Get(b.Space().sessionKey(), d.Abs); !c.ModTime().Equal(d.Mtime) {
		t.Fatal("选了保留我的，备份该换成对着现在这版")
	}
	g := docAt(b, "gone.txt")
	if g == nil || g.Conflict || !g.Modified() || g.Buf.String() != "还在\n" {
		t.Fatalf("文件没了的没放回来：%+v", g)
	}
	if err := b.Ed().WriteDoc(g, true); err != nil || readFile(t, r.Root, "gone.txt") != "还在\n" {
		t.Fatalf("⌘S 没重新建：%v", err)
	}
	b.Ed().hotTick()
	wait("只剩 a.txt 的", func() bool { return hotFiles(t, state) == 1 })
}

// 留不住的照旧问：设置关着、写不进去、不在工作区里又不是退出；选了不保存的，备份也没了。
func TestHotAsks(t *testing.T) {
	_, ws := hotRepo(t)
	state := t.TempDir()
	a, wait := hotOpen(t, ws, state)
	d := a.Ed().OpenFile(a.Ws.Repos[0], "a.txt", true)
	wait("读文件", func() bool { return d.Buf != nil })
	d.Buf.Set("改\n")
	if a.Space().mustAsk(false) || hotFiles(t, state) != 1 {
		t.Fatal("有工作区的关窗口也留得住")
	}
	a.W.Shared.Settings.NoKeepUnsaved = true
	a.Ed().hotTick()
	wait("关了设置就清掉", func() bool { return hotFiles(t, state) == 0 })
	if !a.Space().mustAsk(true) {
		t.Fatal("关着设置该问")
	}
	a.W.Shared.Settings.NoKeepUnsaved = false
	if err := os.RemoveAll(filepath.Join(state, "backup")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "backup"), nil, 0o600); err != nil { // 目录建不出来
		t.Fatal(err)
	}
	if !a.Space().mustAsk(true) {
		t.Fatal("没写成的该问")
	}
	if err := os.Remove(filepath.Join(state, "backup")); err != nil {
		t.Fatal(err)
	}
	if left := a.Ed().hotKeep(false); len(left) != 1 {
		t.Fatal("回不来的该问")
	}
	if left := a.Ed().hotKeep(true); len(left) != 0 {
		t.Fatal("又写得进去了")
	}
	a.Ed().hotForget([]*docs.Doc{d})
	if hotFiles(t, state) != 0 || len(a.Ed().hotKeep(true)) != 0 {
		t.Fatal("选了不保存的不该再备份、再问")
	}
	a.Ed().hotTick()
	if len(a.Ws.Editor.hot.soon) != 0 {
		t.Fatal("又排上了")
	}
	a.Ed().hotRemember()
	if len(a.Ed().hotKeep(true)) != 0 || hotFiles(t, state) != 1 {
		t.Fatal("没走成的接着备份")
	}
}

// 换工作区不问，没保存的留在原来那边，换回来还在；改名以后备份跟着新名字。
func TestHotSwitch(t *testing.T) {
	r, ws := hotRepo(t)
	other := testutil.NewRepo(t, "other")
	other.Write("o.txt", "o\n")
	other.Commit("o")
	wsB := testutil.NamedWorkspace(t, "乙", other.Root)
	a, wait := hotOpen(t, ws, t.TempDir())
	rp := a.Ws.Repos[0]
	d := a.Ed().OpenFile(rp, "a.txt", true)
	wait("读文件", func() bool { return d.Buf != nil })
	d.Buf.Set("留着\n")
	a.Ed().hotKeep(true)
	if err := os.Rename(filepath.Join(r.Root, "a.txt"), filepath.Join(r.Root, "新.txt")); err != nil {
		t.Fatal(err)
	}
	a.Ed().followMove(rp.Root, "a.txt", "新.txt")
	a.Ed().hotTick()
	wait("原来名字的删掉", func() bool { return hotFiles(t, a.W.StateDir) == 0 })
	a.Space().RequestLeave(wsB)
	if a.Ws.Quit.Leave != nil || a.Space().sessionKey() != wsB {
		t.Fatalf("该不问就换过去：%+v", a.Ws.Quit.Leave)
	}
	if n := len(a.Ed().LiveDocs()); n != 0 {
		t.Fatalf("乙里不该有标签：%d", n)
	}
	a.Space().RequestLeave(ws)
	wait("换回来", func() bool { d := docAt(a, "新.txt"); return d != nil && d.Buf != nil })
	if d := docAt(a, "新.txt"); d.Buf.String() != "留着\n" || !d.Modified() {
		t.Fatalf("换回来不在了：%q", d.Buf.String())
	}
}

// 两个窗口都改着同一个空工作区的文件：后来的不盖前面的，它的要问。
func TestHotOwner(t *testing.T) {
	f := filepath.Join(t.TempDir(), "x.txt")
	if err := os.WriteFile(f, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	a, waitA := hotOpen(t, "", state)
	b, waitB := newTestAppIn(t, "", state)
	t.Cleanup(b.Close)
	b.W.Proc.shared = a.W.Proc.shared
	da, db := a.Ed().OpenPath(f), b.Ed().OpenPath(f)
	waitA("甲", func() bool { return da.Buf != nil })
	waitB("乙", func() bool { return db.Buf != nil })
	da.Buf.Set("甲\n")
	db.Buf.Set("乙\n")
	if l := a.Ed().hotKeep(true); len(l) != 0 {
		t.Fatal("甲留得住")
	}
	if l := b.Ed().hotKeep(true); len(l) != 1 {
		t.Fatal("乙该问")
	}
	data, err := os.ReadFile(filepath.Join(state, "backup", backup.Key("", da.Abs)))
	if err != nil || !strings.HasSuffix(string(data), "\n甲\n") {
		t.Fatalf("%q %v", data, err)
	}
}
