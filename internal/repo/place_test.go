package repo

import (
	"regexp"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

func TestPlace(t *testing.T) {
	one, two := []*Repo{{Name: "web"}}, []*Repo{{Name: "web"}, {Name: "api"}}
	for _, c := range []struct {
		repos                []*Repo
		name, rel, path, dir string
	}{
		{two, "web", "src/a.go", "web/src/a.go", "web · src"},
		{two, "web", "a.go", "web/a.go", "web"},
		{one, "web", "src/a.go", "src/a.go", "src"},
		{one, "web", "a.go", "a.go", ""},
		{one, "api", "src/a.go", "api/src/a.go", "api · src"}, // 搜完以后移走的仓库
		{one, "api", "a.go", "api/a.go", "api"},
	} {
		if p, d := Path(c.repos, c.name, c.rel), Dir(c.repos, c.name, c.rel); p != c.path || d != c.dir {
			t.Errorf("%d 个仓库，%s 里的 %s：%q、%q，要 %q、%q", len(c.repos), c.name, c.rel, p, d, c.path, c.dir)
		}
	}
}

// 列表里文件在哪只经过 Path / Dir：别处自己拼"仓库/路径"的，只有一个仓库时会忘了省掉名字。
func TestOneDefinition(t *testing.T) {
	testutil.OneDefinition(t, "internal/repo",
		testutil.OneDef{Re: regexp.MustCompile(`Loc(:|\s*=).*\.Name\s*\+\s*"/"`), Use: "repo.Path"},
		testutil.OneDef{Re: regexp.MustCompile(`\.Name\s*\+\s*"/"\s*\+\s*(\w+\.)?rel\b`), Use: "repo.Path"},
		testutil.OneDef{Re: regexp.MustCompile(`\.Name\s*\+\s*" · "\s*\+\s*dir\b`), Use: "repo.Dir"})
}
