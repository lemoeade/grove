package git

import (
	"context"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// Author 读仓库配置里的作者：后写的算，author.* 先于 user.*；没设的是空的。
func TestAuthor(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	repo, _ := testutil.TempRepo(t)
	check := func(root, name, email string) {
		t.Helper()
		if n, e := Author(context.Background(), root); n != name || e != email {
			t.Errorf("%q：%q、%q，要 %q、%q", root, n, e, name, email)
		}
	}
	unset := func(key string) { _, _ = Run(repo, "config", "--unset-all", key) }
	unset("user.name")
	unset("user.email")
	check(repo, "", "")
	set := func(args ...string) {
		t.Helper()
		if _, err := Run(repo, append([]string{"config"}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	set("user.name", "甲 乙")
	check(repo, "甲 乙", "")
	set("--add", "user.name", "丙")
	set("user.email", "c@example.com")
	check(repo, "丙", "c@example.com")
	set("author.name", "丁")
	check(repo, "丁", "c@example.com")
	check("", "", "")
}
