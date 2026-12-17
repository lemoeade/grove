package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// 磁盘上变了的文件在后台重读，读的时候打了字：读到的不盖上去（以前清掉刚打的字和撤销栈、标成已保存），
// 改成冲突条；没在读的时候打字的照常重读。
func TestReloadKeepsTyping(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()
	abs := filepath.Join(root, "README.md")
	d := a.Ed().OpenFile(r, "README.md", true)
	wait("读文件", func() bool { return !d.Loading })
	outside := func(s string) {
		t.Helper()
		if err := os.WriteFile(abs, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		later := d.Mtime.Add(time.Second)
		os.Chtimes(abs, later, later)
	}

	// 没打字：照常换成磁盘上的
	outside("外面改的\n")
	a.Ed().loadDoc(d)
	wait("重读", func() bool { return d.Buf.String() == "外面改的\n" })
	if d.Conflict || d.Modified() {
		t.Fatalf("没打字的重读：conflict=%v modified=%v", d.Conflict, d.Modified())
	}

	// 重读的时候换了换行（内容版本不变）：不换回磁盘上的
	outside("外面改的\n第二行\n")
	a.Ed().loadDoc(d)
	d.SetEOL("\r\n")
	wait("冲突条亮起", func() bool { return !d.Loading && d.Conflict })
	if d.Buf.String() != "外面改的\n" || !d.Modified() {
		t.Errorf("换了的换行没了：%q modified=%v", d.Buf.String(), d.Modified())
	}
	a.Ed().Reload(d) // 改过的也能重读（冲突条上的"重新载入"）
	wait("重读", func() bool { return !d.Loading && d.Buf.String() == "外面改的\n第二行\n" && !d.Modified() })

	// 开始重读之后、读到的放上之前打了字（主线程还没处理后台的结果）
	outside("外面又改了\n")
	a.Ed().loadDoc(d)
	d.Buf.Set("我打的\n")
	wait("冲突条亮起", func() bool { return d.Conflict })
	if d.Buf.String() != "我打的\n" || !d.Modified() || !d.Buf.CanUndo() {
		t.Errorf("打的字没了：%q modified=%v", d.Buf.String(), d.Modified())
	}
}
