package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/testutil"
)

// .gitignore 的一行：以 / 开头只认这一个，目录带 /，通配符、反斜杠、末尾空格加 \。
func TestIgnoreLine(t *testing.T) {
	for _, c := range []struct {
		rel  string
		dir  bool
		want string
	}{
		{"a.txt", false, "/a.txt"},
		{"build", true, "/build/"},
		{"docs/x y.md", false, "/docs/x y.md"},
		{"*.log", false, `/\*.log`},
		{"a[1]?.txt", false, `/a\[1]\?.txt`},
		{`back\slash`, false, `/back\\slash`},
		{"trail ", false, `/trail\ `},
		{"#note", false, "/#note"},
	} {
		if got := IgnoreLine(c.rel, c.dir); got != c.want {
			t.Errorf("IgnoreLine(%q, %v) = %q，想要 %q", c.rel, c.dir, got, c.want)
		}
	}
}

// 只有全都没跟踪的几行才能"添加到 .gitignore"：跟踪着的写进去 git 也照样跟踪；未跟踪的目录里的
// git status 不单列，也算没跟踪。
func TestCanIgnoreUntracked(t *testing.T) {
	repo := testutil.NewRepo(t, "fresh")
	repo.Write("a.txt", "a\n")
	repo.Commit("first")
	repo.Write("new.txt", "n\n")
	repo.Write("build/out/a.o", "o\n")
	a, wait := newTestApp(t, testutil.Workspace(t, repo.Root))
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读完状态", func() bool { return idle(r)() && r.Status.Untracked == 2 })
	row := func(p string, dir bool) TreeRow {
		return TreeRow{Repo: r, Row: files.Row{Path: p, Name: filepath.Base(p), Dir: dir}}
	}
	fresh, build, in := row("new.txt", false), row("build", true), row("build/out/a.o", false)
	tracked := row("a.txt", false)
	for _, c := range []struct {
		name string
		rows []TreeRow
		want bool
	}{
		{"没选", nil, false},
		{"未跟踪的文件", []TreeRow{fresh}, true},
		{"未跟踪的目录", []TreeRow{build}, true},
		{"未跟踪的目录里的", []TreeRow{in, fresh}, true},
		{"跟踪着的", []TreeRow{tracked}, false},
		{"混着", []TreeRow{fresh, tracked}, false},
		{"名字像它的前一半", []TreeRow{row("buil", true)}, false},
	} {
		if got := CanIgnore(c.rows); got != c.want {
			t.Errorf("%s：CanIgnore = %v", c.name, got)
		}
	}
}

// 名字里带换行的文件不能"添加到 .gitignore"：写进去就是另外几条规则（"x\n*" 会把整个仓库忽略掉）；
// 和别的行一起选中时只加别的，.gitignore 里没有多出来的行。
func TestIgnoreRowsSkipsNewline(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	a, wait := newTestApp(t, ws)
	r := a.Ws.Repos[0]
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读完状态", idle(r))
	bad := TreeRow{Repo: r, Row: files.Row{Path: "x\n*", Name: "x\n*"}}
	cr := TreeRow{Repo: r, Row: files.Row{Path: "y\r", Name: "y\r"}}
	inBad := TreeRow{Repo: r, Row: files.Row{Path: "d\n*/f.txt", Name: "f.txt"}}
	ok := TreeRow{Repo: r, Row: files.Row{Path: "keep.log", Name: "keep.log"}}
	if CanIgnore([]TreeRow{bad, cr, inBad}) {
		t.Error("名字带换行的行不该能添加到 .gitignore")
	}
	if CanIgnore([]TreeRow{bad, ok}) {
		t.Error("选中的里有不能加的，菜单里就不列")
	}
	a.Tree().IgnoreRows([]TreeRow{bad, cr, inBad})
	if _, err := os.Stat(filepath.Join(root, ".gitignore")); err == nil {
		t.Error("只选了带换行的也写了 .gitignore")
	}
	a.Tree().IgnoreRows([]TreeRow{bad, ok, cr, inBad})
	wait("重读完", idle(r))
	if b, _ := os.ReadFile(filepath.Join(root, ".gitignore")); string(b) != "/keep.log\n" {
		t.Fatalf(".gitignore 是 %q", b)
	}
}

// 粘贴、创建副本的名字：没重名用原名，重名了 "a 副本.txt"、"a 副本 2.txt"；目录和点开头的不拆扩展名。
func TestFreeName(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	src := write("a.txt")
	if got := freeName(t.TempDir(), src); got != "a.txt" {
		t.Errorf("别的目录里没重名：%q", got)
	}
	if got := freeName(dir, src); got != "a 副本.txt" {
		t.Errorf("重名一次：%q", got)
	}
	write("a 副本.txt")
	if got := freeName(dir, src); got != "a 副本 2.txt" {
		t.Errorf("重名两次：%q", got)
	}
	if got := freeName(dir, write(".env")); got != ".env 副本" {
		t.Errorf("点开头的：%q", got)
	}
	sub := filepath.Join(dir, "build.d")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := freeName(dir, sub); got != "build.d 副本" {
		t.Errorf("目录：%q", got)
	}
}

// treeclip.go：appendIgnore 拒绝指向仓库外的符号链接、FIFO 与目录；指向仓库内的符号链接照写目标文件；普通文件原子追加。
func TestAppendIgnorePaths(t *testing.T) {
	alpha, _, _, _ := testutil.ThreeRepos(t)
	outside := filepath.Join(t.TempDir(), "victim.txt")
	if err := os.WriteFile(outside, []byte("keep-outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1a. .gitignore 是指向仓库外文件的符号链接：必须拒绝且不写目标
	ig := filepath.Join(alpha.Root, ".gitignore")
	if err := os.Symlink(outside, ig); err != nil {
		t.Fatal(err)
	}
	if err := appendIgnore(alpha.Root, []string{"/secret.txt"}); !errors.Is(err, files.ErrOutsideRoot) {
		t.Fatalf("符号链接指向仓库外应被拒绝：err=%v", err)
	}
	if got, _ := os.ReadFile(outside); string(got) != "keep-outside\n" {
		t.Fatalf("仓库外目标文件被改动：%q", got)
	}
	_ = os.Remove(ig)

	// 1b. .gitignore 是指向仓库内普通文件的符号链接（常见于共用一份忽略规则）：写到目标文件，符号链接留着
	inside := filepath.Join(alpha.Root, "shared", "ignore")
	if err := os.MkdirAll(filepath.Dir(inside), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inside, []byte("keep-inside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("shared", "ignore"), ig); err != nil {
		t.Fatal(err)
	}
	if err := appendIgnore(alpha.Root, []string{"/a.txt"}); err != nil {
		t.Fatalf("符号链接指向仓库内应照写目标：%v", err)
	}
	if got, _ := os.ReadFile(inside); string(got) != "keep-inside\n/a.txt\n" {
		t.Fatalf("仓库内目标文件没追加上：%q", got)
	}
	if fi, err := os.Lstat(ig); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf(".gitignore 应仍是符号链接：%v %v", fi, err)
	}
	_ = os.Remove(ig)

	// 1b'. 指向 .git 里的文件：拒绝
	if err := os.Symlink(filepath.Join(".git", "description"), ig); err != nil {
		t.Fatal(err)
	}
	if err := appendIgnore(alpha.Root, []string{"/a.txt"}); !errors.Is(err, files.ErrDotGit) {
		t.Fatalf("符号链接指向 .git 应被拒绝：err=%v", err)
	}
	_ = os.Remove(ig)

	// 1c. .gitignore 是 FIFO：必须立刻拒绝而不阻塞
	testutil.Fifo(t, ig)
	done := make(chan error, 1)
	go func() { done <- appendIgnore(alpha.Root, []string{"/fifo.txt"}) }()
	select {
	case err := <-done:
		if !errors.Is(err, files.ErrNotRegular) {
			t.Fatalf("FIFO .gitignore 应返回 ErrNotRegular，实际 %v", err)
		}
	case <-time.After(testutil.Budget(2 * time.Second)):
		t.Fatal("appendIgnore 在 FIFO .gitignore 上阻塞超时")
	}
	_ = os.Remove(ig)

	// 1d. .gitignore 是目录：拒绝
	if err := os.Mkdir(ig, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := appendIgnore(alpha.Root, []string{"/dir.txt"}); !errors.Is(err, files.ErrNotRegular) {
		t.Fatalf("目录 .gitignore 应被拒绝：err=%v", err)
	}
	_ = os.Remove(ig)

	// 1e. 正常追加（先建新文件，再对末尾无换行的文件原子追加）
	if err := os.WriteFile(ig, []byte("/first"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := appendIgnore(alpha.Root, []string{"/second", "/build/"}); err != nil {
		t.Fatalf("正常 appendIgnore 失败：%v", err)
	}
	if got, _ := os.ReadFile(ig); string(got) != "/first\n/second\n/build/\n" {
		t.Fatalf("追加内容不对：%q", got)
	}
}
