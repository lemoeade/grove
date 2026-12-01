package git

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// 工作区那边的 diff 读符号链接本身（git 记的是它指向哪里），不读指向的文件；FIFO 这类不读（读了会一直卡着）。临时仓库。
func TestWorkFileKinds(t *testing.T) {
	r := testutil.NewRepo(t, "kinds")
	r.Write("a.txt", "AAA\n")
	r.Write("b.txt", "BBB\n")
	if err := os.Symlink("a.txt", filepath.Join(r.Root, "link")); err != nil {
		t.Fatal(err)
	}
	r.Commit("init")
	// 改指向：git diff 看到的是 a.txt → b.txt
	os.Remove(filepath.Join(r.Root, "link"))
	if err := os.Symlink("b.txt", filepath.Join(r.Root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/zero", filepath.Join(r.Root, "zero")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(r.Root, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}

	load := func(ch Change) (DiffContent, error) {
		t.Helper()
		type res struct {
			d   DiffContent
			err error
		}
		done := make(chan res, 1)
		go func() {
			d, err := LoadDiffContentMax(context.Background(), r.Root, ch, 4096)
			done <- res{d, err}
		}()
		select {
		case x := <-done:
			return x.d, x.err
		case <-time.After(testutil.Budget(5 * time.Second)):
			t.Fatalf("%s 读卡住了", ch.Path)
			return DiffContent{}, nil
		}
	}
	d, err := load(Change{Kind: Unstaged, Code: 'M', Path: "link"})
	if err != nil || string(d.Old) != "a.txt" || string(d.New) != "b.txt" {
		t.Errorf("改了指向的链接：%q → %q，%v", d.Old, d.New, err)
	}
	d, err = load(Change{Kind: Untracked, Code: '?', Path: "zero"})
	if err != nil || string(d.New) != "/dev/zero" || d.TooLarge {
		t.Errorf("指向 /dev/zero 的链接：%q TooLarge=%v，%v", d.New, d.TooLarge, err)
	}
	d, err = load(Change{Kind: Untracked, Code: '?', Path: "pipe"})
	if err != nil || d.New != nil || d.Note == "" {
		t.Errorf("FIFO：%q Note=%q，%v", d.New, d.Note, err)
	}
	os.Mkdir(filepath.Join(r.Root, "dir"), 0o755)
	d, err = load(Change{Kind: Untracked, Code: '?', Path: "dir/"})
	if err != nil || d.Note == "" {
		t.Errorf("未跟踪目录：Note=%q，%v", d.Note, err)
	}
}
