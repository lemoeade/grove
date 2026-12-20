package shellrun

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// 起子进程的这几条规矩只在这个包里写一遍：没指定时用哪个 shell、给进程组发信号。别处再写出系统自带的 shell 的路径，
// 或者在 kill 那里自己给进程号取负，这里就不过（测试文件、testdata 不算）。
func TestOneDefinition(t *testing.T) {
	rules := []struct {
		re  *regexp.Regexp
		use string
	}{
		{regexp.MustCompile(`"/bin/zsh"|"/bin/bash"|"(?i:cmd\.exe)"`), "shellrun.Default / shellrun.System"},
		{regexp.MustCompile(`\b(syscall|unix)\.Kill\(\s*-`), "shellrun.KillGroup / shellrun.SignalGroup（不到 2 的进程号它不发）"},
	}
	root, self := filepath.Join("..", ".."), filepath.Join("..", "..", "internal", "shellrun")
	files := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && (path == self || d.Name() == "testdata" || path != root && strings.HasPrefix(d.Name(), ".")):
			return filepath.SkipDir
		case d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go"):
			return nil
		}
		files++
		src, err := os.ReadFile(path)
		for _, r := range rules {
			for _, at := range r.re.FindAllIndex(src, -1) {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s:%d：自己写了一份，用 %s", rel, 1+strings.Count(string(src[:at[0]]), "\n"), r.use)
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
