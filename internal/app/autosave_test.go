package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// TestAutoSaveFailureNotRepeated 验证自动保存失败后同一版本不无限每 1 秒重试弹错，
// 再次编辑后恢复自动保存，且连打时停掉旧计时器。
func TestAutoSaveFailureNotRepeated(t *testing.T) {
	r := testutil.NewRepo(t, "as")
	r.Write("sub/a.txt", "orig\n")
	r.Commit("init")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	rp := a.Ws.Repos[0]

	d := a.Ed().OpenFile(rp, "sub/a.txt", true)
	wait("读文件", func() bool { return !d.Loading && d.Buf != nil })

	// 将文件设为只读 0444，制造确定性的写盘失败（WriteAtomic 对 0444 原地走 os.WriteFile 并报权限错）
	filePath := filepath.Join(r.Root, "sub", "a.txt")
	if err := os.Chmod(filePath, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filePath, 0o644) })

	a.W.Shared.Settings.AutoSave = "delay"
	d.Buf.Set("edit 1\n")
	a.Ed().AutoSaveTick()
	t1 := a.Ws.Editor.autoAux.timers[d]
	if t1 == nil {
		t.Fatal("首次编辑应启动计时器")
	}

	// 再次编辑应替换并停掉旧计时器
	d.Buf.Set("edit 2\n")
	a.Ed().AutoSaveTick()
	t2 := a.Ws.Editor.autoAux.timers[d]
	if t2 == nil || t2 == t1 {
		t.Fatal("二次编辑应换成新计时器")
	}

	// 触发到期自动保存 -> 失败一次、弹错并记下失败版本
	a.Ws.Editor.autoVer[d] = autoSave{d.Buf.Version(), time.Now().Add(-AutoSaveDelay)}
	a.Ed().AutoSaveTick()
	if a.Win().Alerting() == nil {
		t.Fatal("写盘失败应弹一次出错提示")
	}
	a.Win().Dismiss(a.Win().Alerting())

	// 同一版本再次 tick：既不重排计时器也不再弹错
	for range 5 {
		a.Ed().AutoSaveTick()
	}
	if a.Win().Alerting() != nil {
		t.Fatal("同一版本失败后不应继续弹错刷屏")
	}
	if _, armed := a.Ws.Editor.autoVer[d]; armed {
		t.Fatal("同一版本失败后不应再次重排自动保存计时器")
	}

	// 恢复文件写权限并再次编辑：版本号变了，应重新计时并成功保存
	if err := os.Chmod(filePath, 0o644); err != nil {
		t.Fatal(err)
	}
	d.Buf.Set("edit 3\n")
	a.Ed().AutoSaveTick()
	if _, armed := a.Ws.Editor.autoVer[d]; !armed {
		t.Fatal("重新编辑后应重新排队自动保存")
	}
	a.Ws.Editor.autoVer[d] = autoSave{d.Buf.Version(), time.Now().Add(-AutoSaveDelay)}
	a.Ed().AutoSaveTick()
	got, err := os.ReadFile(filePath)
	if err != nil || string(got) != "edit 3\n" {
		t.Fatalf("恢复权限后自动保存失败：%q %v", got, err)
	}
}

// 改了没存的文件移到废纸篓（或被切分支、别的程序删掉）以后，自动保存不把它写回来：标签和没存的字留着，⌘S 才重新建。
func TestAutoSaveSkipsDeletedFile(t *testing.T) {
	r := testutil.NewRepo(t, "asdel")
	r.Write("a.txt", "orig\n")
	r.Commit("init")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	trash, moved := fakeTrash(t)
	a.W.Host.Trash = trash
	rp := a.Ws.Repos[0]
	d := a.Ed().OpenFile(rp, "a.txt", true)
	wait("读文件", func() bool { return !d.Loading && d.Buf != nil })
	d.Buf.Set("没存的\n")
	a.Tree().TrashPath(rp, "a.txt", false)
	a.Win().Accept()
	wait("挪走", func() bool { return len(moved()) == 1 && idle(rp)() })

	abs := filepath.Join(r.Root, "a.txt")
	gone := func(what string) {
		t.Helper()
		if _, err := os.Lstat(abs); !os.IsNotExist(err) || !d.Modified() || a.Ed().GroupOf(d) == nil {
			t.Fatalf("%s：移到废纸篓的文件又写回来了（%v），modified=%v", what, err, d.Modified())
		}
	}
	a.W.Shared.Settings.AutoSave = "blur"
	a.Prefs().OnBlur()
	gone("切走时")
	a.W.Shared.Settings.AutoSave = "delay"
	a.Ed().AutoSaveTick()
	a.Ws.Editor.autoVer[d] = autoSave{d.Buf.Version(), time.Now().Add(-AutoSaveDelay)}
	a.Ed().AutoSaveTick()
	gone("停手后")
	a.Ed().Save(d)
	if got := testutil.ReadFile(t, abs); got != "没存的\n" || d.Modified() {
		t.Fatalf("⌘S 该重新建：%q", got)
	}
}

// 文件连同它的目录一起没了（切到没有这个目录的分支、整个文件夹移到废纸篓）：⌘S 照样重新建，自动保存照样不写回来；
// 仓库自己不在了的不建，报错、字留着。
func TestSaveRemakesDeletedFolder(t *testing.T) {
	root, a, r, wait, _ := undoApp(t)
	p := filepath.Join(root, "pkg", "deep", "x.txt")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := a.Ed().OpenFile(r, "pkg/deep/x.txt", true)
	wait("读好", func() bool { return d.Buf != nil })
	d.Buf.Set("mine\n")
	if err := os.RemoveAll(filepath.Join(root, "pkg")); err != nil {
		t.Fatal(err)
	}
	if canAutoSave(d) {
		t.Error("自动保存不该把删掉的写回来")
	}
	a.Ed().Save(d)
	if got, _ := os.ReadFile(p); string(got) != "mine\n" || d.Modified() || a.Win().Alerting() != nil {
		t.Fatalf("⌘S 该连目录一起重新建：%q，提示 %+v", got, a.Win().Alerting())
	}
	wait("树里回来", func() bool { return idle(r)() && hasFile(r, "pkg/deep/x.txt") })

	d.Buf.Set("again\n")
	if err := os.Rename(root, root+"-moved"); err != nil {
		t.Fatal(err)
	}
	a.Ed().Save(d)
	if _, err := os.Stat(root); err == nil || !d.Modified() || a.Win().Alerting() == nil {
		t.Errorf("仓库不在了：不该在原处建空壳（stat %v，改过 %v）", err, d.Modified())
	}
}
