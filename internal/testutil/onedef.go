package testutil

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// OneDef 是一条"只在一个地方写"的规矩：别处的源码里出现 Re，就该换成 Use。
type OneDef struct {
	Re  *regexp.Regexp
	Use string
}

// OneDefinition 扫整个仓库的 Go 源码（测试文件、testdata、testutil 自己不算），rules 里的写法在 home（写着唯一那份的包，如 "internal/git"）
// 之外出现就失败。只在 internal 下隔一层的包的测试里调。
func OneDefinition(t *testing.T, home string, rules ...OneDef) {
	t.Helper()
	root := filepath.Join("..", "..")
	self, files := filepath.Join(root, filepath.FromSlash(home)), 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && (path == self || d.Name() == "testdata" || d.Name() == "testutil" || path != root && strings.HasPrefix(d.Name(), ".")):
			return filepath.SkipDir
		case d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go"):
			return nil
		}
		files++
		src, err := os.ReadFile(path)
		for _, r := range rules {
			for _, at := range r.Re.FindAllIndex(src, -1) {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s:%d：自己写了一份，用 %s", rel, 1+strings.Count(string(src[:at[0]]), "\n"), r.Use)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 300 {
		t.Errorf("只扫到 %d 个文件，扫描是不是坏了", files)
	}
}
