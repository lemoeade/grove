package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/testutil"
)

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
	sync := func(base bool) func() { return func() { a.Ed().syncFile(r, d, base) } }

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
