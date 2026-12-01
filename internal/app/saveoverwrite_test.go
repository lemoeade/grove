package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// 磁盘上的文件被别处改过（冲突条亮着）：⌘S、⌥⌘S、退出前的"全部保存"、关标签问话里的"保存"、自动保存都不悄悄覆盖。
// 前四个先红色确认，取消就不写；自动保存不写。
func TestSaveOverwriteAsks(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Current()
	abs := filepath.Join(root, "README.md")
	d := a.Ed().OpenFile(r, "README.md", true)
	wait("读文件", func() bool { return !d.Loading })
	disk := func() string { b, _ := os.ReadFile(abs); return string(b) }
	outside := func(s string) {
		t.Helper()
		if err := os.WriteFile(abs, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		later := d.Mtime.Add(time.Second)
		os.Chtimes(abs, later, later)
		a.Repos().RefreshRepo(r, WhyWatchFiles)
		wait("冲突条亮起", func() bool { return d.Conflict })
	}
	asked := func(what string) {
		t.Helper()
		q := a.Win().Confirming()
		if q == nil || !q.Danger || q.Button != "覆盖" {
			t.Fatalf("%s：没先问要不要覆盖（%+v）", what, q)
		}
		if disk() != "外面改的\n" {
			t.Fatalf("%s：没确认就写了 %q", what, disk())
		}
		a.Win().Cancel()
		if disk() != "外面改的\n" || !d.Modified() {
			t.Fatalf("%s：取消后磁盘 %q modified=%v", what, disk(), d.Modified())
		}
	}

	d.Buf.Set("我的\n")
	outside("外面改的\n")
	if !d.NeedsOverwrite() {
		t.Fatal("冲突条亮着也要算磁盘被改过")
	}

	a.Ed().Save(d)
	asked("⌘S")
	a.LSP().SaveEach()
	asked("⌥⌘S")
	a.Ed().SaveAll()
	asked("全部保存")

	a.Ed().CloseDoc(d)
	q := a.Win().CloseAsking()
	if q == nil {
		t.Fatal("关改过的标签没问存不存")
	}
	a.Win().AnswerClose(q, 2)
	asked("关标签时保存")
	if a.Ed().GroupOf(d) == nil {
		t.Fatal("没覆盖却把标签关了")
	}

	a.W.Shared.Settings.AutoSave = "blur"
	a.Prefs().OnBlur()
	if disk() != "外面改的\n" {
		t.Fatal("自动保存覆盖了冲突的文件")
	}

	// 确认"覆盖"才写；全部保存写完接着存
	a.Ed().SaveAll()
	a.Win().Accept()
	if disk() != "我的\n" || d.Modified() || a.Win().Confirming() != nil {
		t.Fatalf("确认覆盖后磁盘 %q modified=%v", disk(), d.Modified())
	}
}
