// Package arch 用 go/types 量代码结构（字段数、方法数、谁写了谁的字段、谁 import 了谁……），
// 给重构的棘轮测试用：指标只许降不许升（见 docs/architecture.md 的 Architecture ratchet 一节）。
// 不进 app：只有 arch 自己的测试和 cmd 工具用它。
package arch

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Module 是本仓库的 module path。
const Module = "github.com/lemoeade/grove"

// Package 是从源码类型检查过的一个包。
type Package struct {
	Path  string // import path（不带 [x.test] 后缀）
	Files []*ast.File
	Info  *types.Info
	Types *types.Package
	test  map[*ast.File]bool // 包内的 _test.go
}

// IsTest 说 f 是不是 _test.go。
func (p *Package) IsTest(f *ast.File) bool { return p.test[f] }

// Program 是一次加载的结果。
type Program struct {
	Fset    *token.FileSet
	Pkgs    map[string]*Package // 按 import path（短名，如 "internal/app"）
	Imports map[string][]string // 每个本 module 包（短名）直接 import 的包（全路径），不含测试
	missing []string            // 正在量的指标点了名却找不到的对象（"包.名字"），Measure 收进 lost
	lost    map[string][]string // 指标名 → 它要量却找不到的对象，见 Lost
}

// Lost 是上一次 Measure 里每个指标点了名、在源码里却找不到的类型和函数（"internal/app.Workspace"）：多半是改了名、
// 挪了地方而 metrics.go 里的名字没跟上。这时那个指标量出来是 0，看着像降了，-update 一收紧就永远失效，
// 所以 TestRatchet 对基线不是 0 的报错。
func (p *Program) Lost() map[string][]string { return p.lost }

// noteMissing 记下找不到的 pkg.name。
func (p *Program) noteMissing(pkg, name string) {
	if s := pkg + "." + name; !slices.Contains(p.missing, s) {
		p.missing = append(p.missing, s)
	}
}

type listed struct {
	ImportPath  string
	Dir         string
	Export      string
	GoFiles     []string
	TestGoFiles []string
	Imports     []string
	TestImports []string
	Standard    bool
	Error       *struct{ Err string }
}

// goList 在 root 下 go list -export -deps 这几个包（连同它们依赖的），编出导出数据。
func goList(root string, pkgs ...string) ([]listed, error) {
	args := append([]string{"list", "-e", "-export", "-deps", "-json=ImportPath,Dir,Export,GoFiles,TestGoFiles,Imports,TestImports,Standard,Error"}, pkgs...)
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %v: %s", err, stderr.String())
	}
	var ls []listed
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var l listed
		if err := dec.Decode(&l); err == io.EOF {
			return ls, nil
		} else if err != nil {
			return nil, err
		}
		if l.Error != nil && strings.HasPrefix(l.ImportPath, Module) {
			return nil, fmt.Errorf("%s: %s", l.ImportPath, l.Error.Err)
		}
		ls = append(ls, l)
	}
}

// Short 把本 module 的全路径换成 "internal/app" 这样的短名；别的原样返回。
func Short(path string) string {
	return strings.TrimPrefix(path, Module+"/")
}

// Load 在 root（仓库根）下用 go list 拿到依赖的导出数据，再从源码类型检查 check 里的包（短名）。
// withTests 里的包连同包内 _test.go 一起检查（外部测试包 x_test 不算）。
func Load(root string, check []string, withTests map[string]bool) (*Program, error) {
	// 不带 -test：带了的话 go list 要把每个包连它的测试再编一遍（internal/ui、internal/app 的测试各几万行），
	// 这里用的却只是不带测试的那份导出数据。测试自己多 import 的包（testing、别的标准库）下面单独再要一趟。
	ls, err := goList(root, Module+"/...")
	if err != nil {
		return nil, err
	}
	exports := map[string]string{}
	pkgs := map[string]listed{}
	note := func(ls []listed) {
		for _, l := range ls {
			if l.Export != "" {
				exports[l.ImportPath] = l.Export
			}
			if _, ok := pkgs[l.ImportPath]; !ok {
				pkgs[l.ImportPath] = l
			}
		}
	}
	note(ls)
	var more []string
	for _, short := range check {
		if !withTests[short] {
			continue
		}
		for _, imp := range pkgs[Module+"/"+short].TestImports {
			if _, ok := pkgs[imp]; !ok && imp != "C" && !slices.Contains(more, imp) {
				more = append(more, imp)
			}
		}
	}
	if len(more) > 0 {
		ls, err := goList(root, more...)
		if err != nil {
			return nil, err
		}
		note(ls)
	}

	prog := &Program{Fset: token.NewFileSet(), Pkgs: map[string]*Package{}, Imports: map[string][]string{}}
	for path, l := range pkgs {
		if strings.HasPrefix(path, Module+"/") {
			prog.Imports[Short(path)] = l.Imports
		}
	}
	imp := importer.ForCompiler(prog.Fset, "gc", func(path string) (io.ReadCloser, error) {
		f, ok := exports[path]
		if !ok {
			return nil, fmt.Errorf("没有 %s 的导出数据", path)
		}
		return os.Open(f)
	})
	for _, short := range check {
		l, ok := pkgs[Module+"/"+short]
		if !ok {
			return nil, fmt.Errorf("go list 里没有 %s", short)
		}
		p := &Package{Path: short, test: map[*ast.File]bool{}}
		names := append([]string(nil), l.GoFiles...)
		if withTests[short] {
			names = append(names, l.TestGoFiles...)
		}
		for i, name := range names {
			f, err := parser.ParseFile(prog.Fset, filepath.Join(l.Dir, name), nil, parser.ParseComments|parser.SkipObjectResolution)
			if err != nil {
				return nil, err
			}
			p.Files = append(p.Files, f)
			if i >= len(l.GoFiles) {
				p.test[f] = true
			}
		}
		p.Info = &types.Info{
			Types:      map[ast.Expr]types.TypeAndValue{},
			Defs:       map[*ast.Ident]types.Object{},
			Uses:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
			Instances:  map[*ast.Ident]types.Instance{}, // 泛型的实例化（repo.ExtKey[T] 认挂件用）
		}
		conf := types.Config{Importer: imp, FakeImportC: true}
		tp, err := conf.Check(Module+"/"+short, prog.Fset, p.Files, p.Info)
		if err != nil {
			return nil, fmt.Errorf("类型检查 %s: %v", short, err)
		}
		p.Types = tp
		prog.Pkgs[short] = p
	}
	return prog, nil
}
