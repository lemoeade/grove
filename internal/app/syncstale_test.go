package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
)

// 读不到的文件标签（切到没有它的分支时 ⇧⌘T、重读时正好被删了重建）：磁盘上又有了就跟着读出来，不用关掉重开。
// 太大、打不开的没变就不反复读。
func TestMissingFileComesBack(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyOpen)
	wait("读状态", idle(r))
	abs := filepath.Join(root, "README.md")
	fi, err := os.Stat(abs)
	if err != nil {
		t.Fatal(err)
	}
	raw := testutil.ReadFile(t, abs)
	read := a.Ed().OpenFile(r, "README.md", true) // 读好过的
	wait("读文件", func() bool { return read.Buf != nil && !read.Loading })
	os.Remove(abs)
	never := a.Ed().OpenFile(r, "gone/b.txt", true) // 从来没读到过的
	a.Ed().Reload(read)
	wait("读不到", func() bool { return read.Info != "" && never.Info != "" })

	// 内容、修改时间都和原来一样地回来（挪走又挪回来）
	if err := os.WriteFile(abs, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(abs, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(root, "gone"), 0o755)
	os.WriteFile(filepath.Join(root, "gone", "b.txt"), []byte("b\n"), 0o644)
	a.Repos().RefreshRepo(r, WhyWatchFiles)
	wait("跟着读出来", func() bool {
		return read.Info == "" && read.Buf != nil && read.Buf.String() == raw && never.Info == "" && never.Buf != nil && never.Buf.String() == "b\n"
	})

	big := filepath.Join(root, "big.bin")
	if err := os.WriteFile(big, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, docs.MaxViewBytes+1); err != nil { // 稀疏文件，不占盘
		t.Fatal(err)
	}
	b := a.Ed().OpenFile(r, "big.bin", true)
	wait("太大", func() bool { return b.Info != "" && !b.Loading })
	gen := b.Gen.Count()
	a.Repos().RefreshRepo(r, WhyWatchFiles)
	wait("读状态", idle(r))
	time.Sleep(50 * time.Millisecond)
	wait("没再读", func() bool { return true })
	if b.Gen.Count() != gen {
		t.Error("太大的没变也重读了")
	}
	os.WriteFile(big, []byte("小了\n"), 0o644)
	a.Repos().RefreshRepo(r, WhyWatchFiles)
	wait("变小了就打开", func() bool { return b.Info == "" && b.Buf != nil && b.Buf.String() == "小了\n" })
}

// 后台看完磁盘、结果还没回到主线程时这里又存了盘：看到的是存之前的，不能当成别处改了去重读（清掉撤销记录）
// 或亮冲突条；别处真改了的照样重读。
func TestSyncAfterSave(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyOpen)
	wait("读状态", idle(r))
	abs := filepath.Join(root, "README.md")
	d := a.Ed().OpenFile(r, "README.md", true)
	wait("读文件", func() bool { return !d.Loading && !d.BasePending })

	// hold 跑 start，把它起的后台那次的结果扣下来，返回的函数在主线程上放它
	hold := func(start func()) func() {
		t.Helper()
		got, up := make(chan func(), 1), a.W.Update
		a.W.Update = func(f func()) { got <- f }
		start()
		a.W.Update = up
		select {
		case f := <-got:
			return f
		case <-time.After(15 * time.Second):
			t.Fatal("后台那次没回来")
			return nil
		}
	}
	outside := func(s string) {
		t.Helper()
		if err := os.WriteFile(abs, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		later := d.Mtime.Add(time.Second)
		if err := os.Chtimes(abs, later, later); err != nil {
			t.Fatal(err)
		}
	}
	save := func(s string) {
		t.Helper()
		d.Buf.Set(s)
		if err := a.Ed().WriteDoc(d, false); err != nil {
			t.Fatal(err)
		}
	}
	// kept 是存的、打的字和撤销都还在，也没说有冲突
	kept := func(what, want, undo string) {
		t.Helper()
		wait("读状态", idle(r))
		if got := d.Buf.String(); got != want || d.Conflict {
			t.Fatalf("%s：%q conflict=%v，应为 %q", what, got, d.Conflict, want)
		}
		if d.Buf.Undo(); d.Buf.String() != undo {
			t.Fatalf("%s：撤销得到 %q，应为 %q", what, d.Buf.String(), undo)
		}
		d.Buf.Redo()
	}
	sync := func(base bool) func() { return func() { a.Ed().syncFile(d, base) } }

	// 看到的是上一版，存的盖过了它
	save("一\n")
	outside("中间的一版\n")
	apply := hold(sync(false))
	save("二\n")
	apply()
	kept("看完又存了", "二\n", "一\n")

	// 又接着打了字没存：不是冲突
	outside("又一版\n")
	apply = hold(sync(false))
	save("三\n")
	d.Buf.Set("三、没存\n")
	apply()
	kept("存完又打了字", "三、没存\n", "三\n")
	save("三\n")
	wait("读状态", idle(r))

	// 磁盘上没变、只是 HEAD 变了要换基准：基准照换，不重读
	d.BaseSum = docs.Sum{}
	apply = hold(sync(true))
	save("四\n")
	apply()
	if d.BaseSum == (docs.Sum{}) {
		t.Fatal("HEAD 里的基准没换上")
	}
	kept("换基准时存了", "四\n", "三\n")

	// 正重读着，又打字又存了：读到的是存之前的
	outside("第三版\n")
	apply = hold(func() { a.Ed().loadDoc(d) })
	save("五\n")
	apply()
	kept("重读时存了", "五\n", "四\n")

	// 没在这里存过：别处改的照样跟上
	outside("外面改的\n")
	hold(sync(false))()
	wait("跟着重读", func() bool { return d.Buf.String() == "外面改的\n" })
	if d.Conflict || d.Modified() {
		t.Fatalf("没改过的跟着重读：conflict=%v modified=%v", d.Conflict, d.Modified())
	}
}

// 仓库外的文件没有监听：切回窗口、⌘R 时看一遍，没改过的重读，改过的亮冲突条；没变的不重读。
func TestSyncOutsideFiles(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	dir := t.TempDir()
	var ds []*docs.Doc
	for _, name := range []string{"clean.txt", "dirty.txt", "same.txt"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("原来的\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		ds = append(ds, a.Ed().OpenPath(p))
	}
	clean, dirty, same := ds[0], ds[1], ds[2]
	wait("读好", func() bool { return clean.Buf != nil && dirty.Buf != nil && same.Buf != nil && !same.Loading })
	dirty.Buf.Set("没保存的\n")
	gen := same.Gen.Count()
	for _, d := range ds[:2] {
		if err := os.WriteFile(d.Abs, []byte("别处改的，长一些\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a.Repos().RefreshOnFocus()
	wait("没改过的重读、改过的亮冲突条", func() bool { return clean.Buf.String() == "别处改的，长一些\n" && dirty.Conflict })
	if dirty.Buf.String() != "没保存的\n" || same.Gen.Count() != gen || same.Conflict {
		t.Errorf("改过的 %q；没变的重读了 %v", dirty.Buf, same.Gen.Count() != gen)
	}

	if err := os.WriteFile(clean.Abs, []byte("又改了\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Repos().RefreshAll(WhyManual)
	wait("⌘R 也看", func() bool { return clean.Buf.String() == "又改了\n" })
}
