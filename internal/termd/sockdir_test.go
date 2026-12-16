//go:build darwin || linux

package termd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSockFallbackDir：SockPath 过长回退时优先采纳已校验 0700 的 $XDG_RUNTIME_DIR，
// 拒绝权限过宽或符号链接的目录，否则在临时目录下建 0700 且属主为当前用户的 grove-<uid> 子目录。
func TestSockFallbackDir(t *testing.T) {
	long := filepath.Join(t.TempDir(), strings.Repeat("x", 80))

	// 1. 合法 0700 的 XDG_RUNTIME_DIR 直接采纳
	xdg := filepath.Join(t.TempDir(), "xdg")
	if err := os.Mkdir(xdg, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", xdg)
	if p := SockPath(long); filepath.Dir(p) != xdg {
		t.Errorf("合法 XDG_RUNTIME_DIR 未被使用：%q（要位于 %q）", p, xdg)
	}

	// 2. 权限过宽（0755）的 XDG_RUNTIME_DIR 必须被拒绝
	wide := filepath.Join(t.TempDir(), "wide")
	if err := os.Mkdir(wide, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(wide, 0o755)
	t.Setenv("XDG_RUNTIME_DIR", wide)
	if p := SockPath(long); filepath.Dir(p) == wide {
		t.Errorf("0755 的 XDG_RUNTIME_DIR 不应被采纳：%q", p)
	}

	// 3. 符号链接的 XDG_RUNTIME_DIR 必须被拒绝
	link := filepath.Join(t.TempDir(), "xdg-link")
	if err := os.Symlink(xdg, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", link)
	if p := SockPath(long); filepath.Dir(p) == link {
		t.Errorf("符号链接 XDG_RUNTIME_DIR 不应被采纳：%q", p)
	}

	// 4. 无 XDG_RUNTIME_DIR 时在临时目录下建 0700 且非符号链接的 grove-<uid> 子目录
	t.Setenv("XDG_RUNTIME_DIR", "")
	p := SockPath(long)
	dir := filepath.Dir(p)
	fi, err := os.Lstat(dir)
	if err != nil {
		t.Fatalf("Lstat(%q) 失败：%v", dir, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Errorf("回退目录属性不安全：%q mode=%v", dir, fi.Mode())
	}
	if !strings.HasPrefix(filepath.Base(dir), "grove-") {
		t.Errorf("回退目录应为专属 grove-<uid> 子目录，得 %q", dir)
	}

	// 5. 临时目录下的 grove-<uid> 被别人抢占（这里用符号链接模拟）：退到用户自己缓存目录下的 grove-sock，
	// 而且每次算出同一个路径（app 多处重算 SockPath 去连、去起 termd），不建随机目录、不落回共享的临时目录
	tmp, home := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	if err := os.Symlink(t.TempDir(), filepath.Join(tmp, fmt.Sprintf("grove-%d", os.Geteuid()))); err != nil {
		t.Fatal(err)
	}
	p1, p2 := SockPath(long), SockPath(long)
	if p1 != p2 {
		t.Errorf("同一个状态目录两次得到不同的套接字：%q / %q", p1, p2)
	}
	cache, _ := os.UserCacheDir()
	if want := filepath.Join(cache, "grove-sock"); filepath.Dir(p1) != want {
		t.Errorf("抢占后该退到 %q，得 %q", want, p1)
	}
	if fi, err := os.Lstat(filepath.Dir(p1)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("缓存目录下的回退目录不是 0700：%v %v", fi, err)
	}
	if ents, _ := os.ReadDir(tmp); len(ents) != 1 {
		t.Errorf("临时目录里多建了目录：%d 项", len(ents))
	}
}
