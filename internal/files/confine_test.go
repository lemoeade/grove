package files

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestHasDotGit(t *testing.T) {
	for _, c := range []struct {
		rel  string
		want bool
	}{
		{"", false},
		{".gitignore", false},
		{".github/workflows/ci.yml", false},
		{"foo.git", false},
		{"a/b/.gitmodules", false},
		{".git", true},
		{".GIT", true},
		{".Git/config", true},
		{"a/.git/hooks/pre-commit", true},
		{`a\.git\HEAD`, true},
		{`\.GIT\config`, true},
		{"sub/.git/../safe.txt", true},
	} {
		if got := HasDotGit(c.rel); got != c.want {
			t.Errorf("HasDotGit(%q) = %v，要 %v", c.rel, got, c.want)
		}
	}
}

func TestConfinedPath(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "repo")
	outside := filepath.Join(base, "outside")
	for _, d := range []string{
		filepath.Join(root, "src"),
		filepath.Join(root, ".git"),
		filepath.Join(outside, "deep"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "src", "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "config"), []byte("[core]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 几种符号链接：仓内、指向仓外、指向仓外不存在文件的断链、指向 .git、父目录外链叠加相对断链
	mustSymlink := func(target, link string) {
		t.Helper()
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	mustSymlink("src/a.go", filepath.Join(root, "in_link.go"))
	mustSymlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "out_link.txt"))
	mustSymlink(filepath.Join(outside, "missing_new.txt"), filepath.Join(root, "broken_out.txt"))
	mustSymlink(".git/config", filepath.Join(root, "git_link"))
	mustSymlink(filepath.Join(outside, "deep"), filepath.Join(root, "sub_out"))
	mustSymlink("../missing_secret.txt", filepath.Join(outside, "deep", "rel_broken"))

	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}

	// 合法路径：已有文件、尚未创建的多级新文件、仓内符号链接、根目录本身
	for _, c := range []struct {
		target  string
		wantRel string
	}{
		{"src/a.go", "src/a.go"},
		{filepath.Join(root, "src", "a.go"), "src/a.go"},
		{"src/newdir/newfile.go", "src/newdir/newfile.go"},
		{"in_link.go", "src/a.go"},
		{".", ""},
		{root, ""},
	} {
		realPath, rel, err := ConfinedPath(root, c.target)
		if err != nil {
			t.Errorf("ConfinedPath(%q) 报错：%v", c.target, err)
			continue
		}
		if rel != c.wantRel {
			t.Errorf("ConfinedPath(%q) rel=%q，要 %q", c.target, rel, c.wantRel)
		}
		wantReal := realRoot
		if c.wantRel != "" {
			wantReal = filepath.Join(realRoot, filepath.FromSlash(c.wantRel))
		}
		if realPath != wantReal {
			t.Errorf("ConfinedPath(%q) real=%q，要 %q", c.target, realPath, wantReal)
		}
	}

	// 越界路径必须返回 ErrOutsideRoot
	for _, target := range []string{
		"../outside/secret.txt",
		filepath.Join(outside, "secret.txt"),
		"out_link.txt",
		"broken_out.txt",
		"broken_out.txt/sub",
		"sub_out/rel_broken", // 父目录指向仓外、子断链用 ..，不能被 filepath.Join 语法抵消回仓内
		"",
	} {
		if realPath, rel, err := ConfinedPath(root, target); !errors.Is(err, ErrOutsideRoot) {
			t.Errorf("越界 %q：real=%q rel=%q err=%v，要 ErrOutsideRoot", target, realPath, rel, err)
		}
	}

	// .git 路径（原始路径、大小写、穿越写法、符号链接解析后）必须返回 ErrDotGit
	for _, target := range []string{
		".git",
		".git/config",
		".GIT/config",
		".git/../src/a.go",
		filepath.Join(root, ".git") + "/../src/a.go",
		"git_link",
	} {
		if realPath, rel, err := ConfinedPath(root, target); !errors.Is(err, ErrDotGit) {
			t.Errorf(".git %q：real=%q rel=%q err=%v，要 ErrDotGit", target, realPath, rel, err)
		}
	}
}

// 回归测试：<symlink>/.. 不得在解析符号链接前被词法 Clean/Join 抵消而绕过越界或 .git 限制。
func TestConfinedPathNameiBypass(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "repo")
	outsideSub := filepath.Join(base, "outside", "sub")
	for _, d := range []string{
		filepath.Join(root, "a"),
		filepath.Join(root, ".git", "hooks"),
		outsideSub,
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustSymlink := func(target, link string) {
		t.Helper()
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	// 1) escape -> a/b/.. 且 a/b -> /outside/sub（POSIX 下落在 /outside，必须判越界）
	mustSymlink(outsideSub, filepath.Join(root, "a", "b"))
	mustSymlink("a/b/..", filepath.Join(root, "escape"))
	// 2) escape_git -> sub_git/../config_new 且 sub_git -> .git/hooks（POSIX 下落在 .git/config_new，必须拦 .git）
	mustSymlink(".git/hooks", filepath.Join(root, "sub_git"))
	mustSymlink("sub_git/../config_new", filepath.Join(root, "escape_git"))
	// 3) sub_out -> /outside/sub，输入 sub_out/../file.txt（POSIX 下落在 /outside/file.txt，必须判越界）
	mustSymlink(outsideSub, filepath.Join(root, "sub_out"))
	// 4) missing_dir/../sub_out/file.txt：退回已存在前缀后仍必须 Lstat 检查符号链接
	// 5) 循环符号链接不死循环
	mustSymlink("loop_b", filepath.Join(root, "loop_a"))
	mustSymlink("loop_a", filepath.Join(root, "loop_b"))

	for _, target := range []string{
		"escape",
		"escape/file.txt",
		"sub_out/../file.txt",
		filepath.Join(root, "sub_out") + "/../file.txt",
		"missing_dir/../sub_out/file.txt",
	} {
		if realPath, rel, err := ConfinedPath(root, target); !errors.Is(err, ErrOutsideRoot) {
			t.Errorf("符号链接逃逸 %q：real=%q rel=%q err=%v，要 ErrOutsideRoot", target, realPath, rel, err)
		}
	}

	for _, target := range []string{
		"escape_git",
		"sub_git/../config_new",
		filepath.Join(root, "sub_git") + "/../config_new",
	} {
		if realPath, rel, err := ConfinedPath(root, target); !errors.Is(err, ErrDotGit) {
			t.Errorf("符号链接穿越 .git %q：real=%q rel=%q err=%v，要 ErrDotGit", target, realPath, rel, err)
		}
	}

	if _, _, err := ConfinedPath(root, "loop_a"); err == nil {
		t.Error("循环符号链接必须报错")
	}
}

func TestOpenRegularBasic(t *testing.T) {
	dir := t.TempDir()
	reg := filepath.Join(dir, "hello.txt")
	if err := os.WriteFile(reg, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, fi, err := OpenRegular(reg)
	if err != nil {
		t.Fatalf("OpenRegular(普通文件) 失败：%v", err)
	}
	f.Close()
	if !fi.Mode().IsRegular() || fi.Size() != 5 {
		t.Errorf("fi 不对：mode=%v size=%d", fi.Mode(), fi.Size())
	}
	if f, _, err := OpenRegular(dir); !errors.Is(err, ErrNotRegular) {
		if f != nil {
			f.Close()
		}
		t.Errorf("OpenRegular(目录) err=%v，要 ErrNotRegular", err)
	}
}

// 回归测试：Unix 上 '\' 是合法文件名字符而非分隔符，含反斜杠的符号链接不能绕过 Lstat/Readlink，
// 含反斜杠的仓库根也能正常访问。
func TestConfinedPathUnixBackslash(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix 反斜杠文件名测试")
	}
	base := t.TempDir()
	root := filepath.Join(base, `repo\with\slash`)
	outside := filepath.Join(base, "outside")
	for _, d := range []string{
		filepath.Join(root, "src"),
		filepath.Join(root, ".git"),
		outside,
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "src", "ok.go"), []byte("package ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, `dir\escape`)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".git", filepath.Join(root, `dir\escape_git`)); err != nil {
		t.Fatal(err)
	}

	// 1) 含反斜杠的仓库根本身及其内部合法文件正常解析
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	gotReal, gotRel, err := ConfinedPath(root, "src/ok.go")
	if err != nil || gotRel != "src/ok.go" || gotReal != filepath.Join(realRoot, "src", "ok.go") {
		t.Fatalf("含反斜杠仓库根的合法文件失败：real=%q rel=%q err=%v", gotReal, gotRel, err)
	}
	gotReal, gotRel, err = ConfinedPath(root, filepath.Join(root, "src", "ok.go"))
	if err != nil || gotRel != "src/ok.go" || gotReal != filepath.Join(realRoot, "src", "ok.go") {
		t.Fatalf("含反斜杠仓库根的绝对路径失败：real=%q rel=%q err=%v", gotReal, gotRel, err)
	}
	if _, _, err := ConfinedPath(root, filepath.Join(root, ".git")+"/../src/ok.go"); !errors.Is(err, ErrDotGit) {
		t.Fatalf("含反斜杠仓库根的 .git 穿越未拦住：err=%v", err)
	}

	// 2) 名字里带反斜杠的符号链接指向仓外：必须被 Lstat/Readlink 捕获并返回 ErrOutsideRoot
	for _, target := range []string{`dir\escape`, `dir\escape/secret.txt`, `dir\escape/new.txt`} {
		if r, rel, err := ConfinedPath(root, target); !errors.Is(err, ErrOutsideRoot) {
			t.Errorf("Unix 反斜杠逃逸 %q：real=%q rel=%q err=%v，要 ErrOutsideRoot", target, r, rel, err)
		}
	}

	// 3) 名字里带反斜杠的符号链接指向 .git：必须返回 ErrDotGit
	for _, target := range []string{`dir\escape_git`, `dir\escape_git/config`} {
		if r, rel, err := ConfinedPath(root, target); !errors.Is(err, ErrDotGit) {
			t.Errorf("Unix 反斜杠 .git 逃逸 %q：real=%q rel=%q err=%v，要 ErrDotGit", target, r, rel, err)
		}
	}
}

// 仓库根是符号链接、大小写写得不一样（macOS）的绝对路径也认得出里面的 .git。
func TestConfinedPathRootAlias(t *testing.T) {
	base := t.TempDir()
	root, alias := filepath.Join(base, "repo"), filepath.Join(base, "alias")
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	names := []string{root, alias}
	if up := filepath.Join(base, "REPO"); exists(up) {
		names = append(names, up)
	}
	for _, r := range []string{root, alias} {
		for _, name := range names {
			if _, _, err := ConfinedPath(r, name+"/.git/../new.txt"); !errors.Is(err, ErrDotGit) {
				t.Errorf("仓库 %s，%s/.git/../new.txt：%v，要 ErrDotGit", r, name, err)
			}
			if _, rel, err := ConfinedPath(r, name+"/new.txt"); err != nil || rel != "new.txt" {
				t.Errorf("仓库 %s，%s/new.txt：%q, %v", r, name, rel, err)
			}
			if _, _, err := ConfinedPath(r, name+`2/new.txt`); !errors.Is(err, ErrOutsideRoot) {
				t.Errorf("仓库 %s，%s2/new.txt：%v，要 ErrOutsideRoot", r, name, err)
			}
		}
	}
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// 没清理过的路径怎么拆：Unix 上反斜杠是名字里的字；Windows 的 UNC 共享根放行，C:foo 不收，
// 没写盘符的（\repo\ok.txt）留在现在的盘，不切回仓库的盘。
func TestRawSegs(t *testing.T) {
	for _, c := range []struct {
		goos, p, vol, curVol string
		start                string
		segs                 []string
		err                  error
	}{
		{"linux", "/a//b/../c/", "", "", "/", []string{"a", "b", "..", "c"}, nil},
		{"darwin", `x\.git/./y`, "", "", "", []string{`x\.git`, ".", "y"}, nil},
		{"windows", `a/b\..\c`, "", "D:", "", []string{"a", "b", "..", "c"}, nil},
		{"windows", `\\server\share`, `\\server\share`, "D:", `\\server\share\`, nil, nil},
		{"windows", `\\server\share\repo\a.go`, `\\server\share`, "D:", `\\server\share\`, []string{"repo", "a.go"}, nil},
		{"windows", `C:\outside\b`, "C:", "D:", `C:\`, []string{"outside", "b"}, nil},
		{"windows", `\repo\ok.txt`, "", "C:", `C:\`, []string{"repo", "ok.txt"}, nil},
		{"windows", "C:", "C:", "D:", "", nil, ErrOutsideRoot},
		{"windows", `C:relative\file.txt`, "C:", "D:", "", nil, ErrOutsideRoot},
	} {
		start, segs, err := rawSegs(c.p, c.vol, c.curVol, c.goos)
		if start != c.start || !slices.Equal(segs, c.segs) || !errors.Is(err, c.err) {
			t.Errorf("%s %q：%q %q %v，要 %q %q %v", c.goos, c.p, start, segs, err, c.start, c.segs, c.err)
		}
	}
}
