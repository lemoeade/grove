package shellrun

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// Windows 版编进去的每个 exec.Command / CommandContext / exec.Cmd{}，所在的函数都要设过不弹控制台窗口：
// 漏一个，Windows 上每跑一次就闪一个黑窗口，而在 macOS 上看不出来。
func TestNoConsoleWindow(t *testing.T) {
	hide := map[string]bool{"HideConsole": true, "SetProcGroup": true, "setProcAttr": true, "setEnvProcAttr": true, "setDaemonProcAttr": true}
	// 只给测试和开发工具用的包，不进应用
	skip := map[string]bool{"testutil": true, "arch": true, "lsptest": true, "uitest": true, "testdata": true}
	win := build.Default
	win.GOOS, win.GOARCH, win.CgoEnabled = "windows", "amd64", false
	found := 0
	check := func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skip[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		if ok, err := win.MatchFile(filepath.Dir(path), d.Name()); err != nil || !ok {
			return err
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		for _, decl := range f.Decls {
			var starts []token.Pos
			hidden := false
			ast.Inspect(decl, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					switch fn := n.Fun.(type) {
					case *ast.Ident:
						hidden = hidden || hide[fn.Name]
					case *ast.SelectorExpr:
						hidden = hidden || hide[fn.Sel.Name]
						if isExec(fn, "Command", "CommandContext") {
							starts = append(starts, n.Pos())
						}
					}
				case *ast.CompositeLit:
					if s, ok := n.Type.(*ast.SelectorExpr); ok && isExec(s, "Cmd") {
						starts = append(starts, n.Pos())
					}
				}
				return true
			})
			found += len(starts)
			if !hidden {
				for _, p := range starts {
					t.Errorf("%s：起的进程在 Windows 上会弹控制台窗口，用 shellrun.SetProcGroup 或 shellrun.HideConsole", fset.Position(p))
				}
			}
		}
		return nil
	}
	for _, dir := range []string{"..", "../../cmd"} {
		if err := filepath.WalkDir(dir, check); err != nil {
			t.Fatal(err)
		}
	}
	if found < 8 {
		t.Errorf("只扫到 %d 处起进程的地方，扫描是不是坏了", found)
	}
}

func isExec(s *ast.SelectorExpr, names ...string) bool {
	x, ok := s.X.(*ast.Ident)
	if !ok || x.Name != "exec" {
		return false
	}
	for _, n := range names {
		if s.Sel.Name == n {
			return true
		}
	}
	return false
}
