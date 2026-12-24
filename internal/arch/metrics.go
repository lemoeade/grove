package arch

import (
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"slices"
	"strings"
)

const mygoUI = mygoPath + "/ui"

// Checked 是 Measure 要从源码类型检查的包；WithTests 里的连同包内测试一起查。
var (
	Checked = append(AppPkgs(), "internal/ui", "internal/docs", "internal/ged", "internal/files", "internal/repo",
		"internal/text", "internal/keys", "internal/fonts", "internal/render") // 后四个：分层表要看它们用了 mygo ui 的什么
	WithTests = map[string]bool{"internal/ui": true}
)

// Metric 是一个指标的定义：名字、说明、怎么量。
type Metric struct {
	Name string
	Doc  string
	Of   func(p *Program) int
}

// Metrics 是拦着的指标：哪个都不许比 baseline.json 里的大（TestRatchet）。顺序就是报告里的顺序。名字一旦进了
// baseline.json 就别改。
var Metrics = []Metric{
	{"app/go-stmts", "internal/app（连同拆出来的模块包，下面说 app 的都是）里的 go 语句（不只是 go func）", goStmts},
	{"gen-fields", "app / app/langclient / docs / files / repo 里手写的代际计数字段（名字以 gen / seq 结尾、有地方 ++ / += 的整数字段；只存一份副本的不算）", genFields},
	{"pkg-vars-written/app", "app 里在 init 以外被写的包级变量（可变全局）", pkgVarsWritten(AppPkgs()...)},
	{"pkg-vars-written/ui", "ui 里（连同包内测试）在 init 以外被写的包级变量", pkgVarsWritten("internal/ui")},
	{"ui/app-param-funcs", "internal/ui 里参数有 *app.App 的函数和方法", uiAppParamFuncs},
	{"ui/wide-param-funcs", "internal/ui 里参数超过 8 个的函数：一片界面的函数共用的那些放进它的结构体（gitPanel、fileTree、histPage……）（ARCH_DEBUG=1 列出）", uiWideParamFuncs},
	{"ui/state-writes", "internal/ui 写 app 包和 repo 包里声明的字段（赋值、++/--、取地址；链上任一段都算；ARCH_DEBUG=1 列出）", uiStateWrites(append(appPaths(), repoPath)...)},
	{"ui/settings-writes", "internal/ui 写 workspace 包里声明的字段（设置、布局；画的函数拿 *workspace.Settings / *workspace.Panels 以后靠它看着：改设置走 workspace 设置表的 Get/Set 或有名字的方法）", uiStateWrites(Module + "/internal/workspace")},
	{"ui/docs-writes", "internal/ui 写 docs 包里声明的字段（同上：改标签走有名字的方法）", uiStateWrites(Module + "/internal/docs")},
	{"docs/payload-files", "app / ui / docs 里碰几种标签各自内容（Doc 的 Replace、Search、Compare、Side、TermText、Rebase 字段或它们的类型）的文件数：只该是开它的模块和画它的界面", payloadFiles},
	{"app/big-structs", "App、Window、Workspace、Repo 和它们直接挂着的 app / repo 包结构体（模块状态、分组、仓库上的挂件）里字段超过 25 个的个数（ARCH_DEBUG=1 列出）", bigStructs},
	{"modules/cross-refs", "internal/app 里在模块外面碰模块状态字段（modules.go 的 AppModules）的次数：模块之间经过门面的方法", crossRefs},
	{"modules/unlisted-state", "声明在模块文件里、挂在 Workspace 上或仓库上的 app 结构体，却不在那个模块 State 列表里的个数：漏登记的状态 modules/cross-refs 看不见（ARCH_DEBUG=1 列出）", unlistedState},
	{"modules/foreign-state-calls", "internal/app 里一个模块的代码调别的模块文件里声明的类型（模块状态、挂件、它们里面的结构体、交出去的值）的方法或读写它的字段的次数：模块之间只调门面的方法；门面、拼装层和别的包里的类型、复合字面量不算（ARCH_DEBUG=1 列出）", foreignStateCalls},
	{"kind-files", "app / ui 里用到 docs.Kind（类型或常量）的文件数", kindFiles},
	{"layers", "违反分层表（layers.go）的地方：没登记的包、认了不该认的层、特意分开的（Apart）、没列出来的 mygo 包、不该造部件的层里造了部件（报告里列出）", layerViolations},
	{"uitest/app-field-refs", "ui 测试直接读写 app 包和 repo 包里声明的字段的次数（迁到 uitest 驱动后降；ARCH_DEBUG=1 列出）", uiTestFieldRefs(append(appPaths(), repoPath)...)},
	{"uitest/docs-field-refs", "ui 测试直接读写 docs 包里声明的字段的次数（ARCH_DEBUG=1 列出）", uiTestFieldRefs(Module + "/internal/docs")},
}

const (
	appPath  = Module + "/internal/app"
	repoPath = Module + "/internal/repo" // app.Repo 的领域模型：app 里的别名指向它，量 app 的状态时连它一起算
)

// Measure 量全部指标。
func Measure(p *Program) map[string]int {
	m := map[string]int{}
	p.lost = map[string][]string{}
	for _, x := range Metrics {
		p.missing = nil
		m[x.Name] = x.Of(p)
		if len(p.missing) > 0 {
			p.lost[x.Name] = p.missing
		}
	}
	p.missing = nil
	return m
}

// --- 工具 ---

// eachFile 对 pkgs 里每个非测试文件调 fn。
func eachFile(p *Program, pkgs []string, fn func(pk *Package, f *ast.File)) {
	for _, path := range pkgs {
		pk := p.Pkgs[path]
		for _, f := range pk.Files {
			if !pk.IsTest(f) {
				fn(pk, f)
			}
		}
	}
}

// named 是 pkg 里叫 name 的类型；找不到（包、类型改了名）时记下（见 Program.Lost），返回 nil。
func named(p *Program, pkg, name string) *types.Named {
	var obj types.Object
	if pk := p.Pkgs[pkg]; pk != nil && pk.Types != nil {
		obj = pk.Types.Scope().Lookup(name)
	}
	n, _ := types.Unalias(typeOf(obj)).(*types.Named) // 别名（app.Repo = repo.Repo）量它指向的类型
	if n == nil {
		p.noteMissing(pkg, name)
	}
	return n
}

func typeOf(o types.Object) types.Type {
	if o == nil {
		return nil
	}
	return o.Type()
}

func objPkg(o types.Object) string {
	if o == nil || o.Pkg() == nil {
		return ""
	}
	return o.Pkg().Path()
}

// --- 指标 ---

func goStmts(p *Program) int {
	n := 0
	eachFile(p, AppPkgs(), func(_ *Package, f *ast.File) {
		ast.Inspect(f, func(x ast.Node) bool {
			if _, ok := x.(*ast.GoStmt); ok {
				n++
			}
			return true
		})
	})
	return n
}

func genFields(p *Program) int {
	// app/problems 不在里面：它的 absGen 是锚点的版本号，不是代际计数（搬出 app 时这条就没量它）
	pkgs := []string{"internal/app", "internal/app/langclient", "internal/docs", "internal/files", "internal/repo"}
	cand := map[types.Object]bool{}
	eachFile(p, pkgs, func(pk *Package, f *ast.File) {
		ast.Inspect(f, func(x ast.Node) bool {
			st, ok := x.(*ast.StructType)
			if !ok {
				return true
			}
			for _, fl := range st.Fields.List {
				for _, id := range fl.Names {
					low := strings.ToLower(id.Name)
					if !strings.HasSuffix(low, "gen") && !strings.HasSuffix(low, "seq") {
						continue
					}
					obj := pk.Info.Defs[id]
					if b, ok := obj.Type().Underlying().(*types.Basic); ok && b.Info()&types.IsInteger != 0 {
						cand[obj] = true
					}
				}
			}
			return true
		})
	})
	bumped := map[types.Object]bool{}
	mark := func(pk *Package, e ast.Expr) {
		if sel, ok := e.(*ast.SelectorExpr); ok {
			if s, ok := pk.Info.Selections[sel]; ok && cand[s.Obj()] {
				bumped[s.Obj()] = true
			}
		}
	}
	eachFile(p, append(pkgs, "internal/ui"), func(pk *Package, f *ast.File) {
		ast.Inspect(f, func(x ast.Node) bool {
			switch x := x.(type) {
			case *ast.IncDecStmt:
				mark(pk, x.X)
			case *ast.AssignStmt:
				if x.Tok == token.ADD_ASSIGN || x.Tok == token.SUB_ASSIGN {
					for _, l := range x.Lhs {
						mark(pk, l)
					}
				}
			}
			return true
		})
	})
	return len(bumped)
}

// pkgVarsWritten 是 pkgs 里在 init 以外被写的包级变量（赋值、++/--、取地址）：真正的可变全局。只读的表、正则、
// 一次算好的默认值不算。写在包内测试里的（换掉接缝）也算，测试要是装进来了的话。ARCH_DEBUG=1 时列出是哪些。
func pkgVarsWritten(pkgs ...string) func(p *Program) int {
	return func(p *Program) int {
		n := 0
		for _, pkg := range pkgs {
			n += len(writtenVars(p, pkg))
		}
		return n
	}
}

func writtenVars(p *Program, pkg string) map[types.Object]bool {
	pk := p.Pkgs[pkg]
	scope := pk.Types.Scope()
	written := map[types.Object]bool{}
	mark := func(e ast.Expr) {
		for {
			switch x := e.(type) {
			case *ast.ParenExpr:
				e = x.X
				continue
			case *ast.IndexExpr:
				e = x.X
				continue
			case *ast.SelectorExpr:
				if _, ok := pk.Info.Selections[x]; ok {
					e = x.X
					continue
				}
			case *ast.StarExpr:
				e = x.X
				continue
			case *ast.Ident:
				if o, ok := pk.Info.Uses[x].(*types.Var); ok && o.Parent() == scope {
					written[o] = true
				}
			}
			return
		}
	}
	for _, f := range pk.Files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil || fd.Recv == nil && fd.Name.Name == "init" {
				continue
			}
			ast.Inspect(fd.Body, func(x ast.Node) bool {
				switch s := x.(type) {
				case *ast.AssignStmt:
					for _, l := range s.Lhs {
						mark(l)
					}
				case *ast.IncDecStmt:
					mark(s.X)
				case *ast.UnaryExpr:
					if s.Op == token.AND {
						mark(s.X)
					}
				}
				return true
			})
		}
	}
	if os.Getenv("ARCH_DEBUG") != "" {
		for o := range written {
			println(pkg, o.Name(), p.Fset.Position(o.Pos()).String())
		}
	}
	return written
}

func isAppPtr(t types.Type) bool {
	ptr, ok := t.(*types.Pointer)
	if !ok {
		return false
	}
	n, ok := ptr.Elem().(*types.Named)
	return ok && n.Obj().Name() == "App" && objPkg(n.Obj()) == appPath
}

func uiAppParamFuncs(p *Program) int {
	n := 0
	eachFile(p, []string{"internal/ui"}, func(pk *Package, f *ast.File) {
		ast.Inspect(f, func(x ast.Node) bool {
			var ft *ast.FuncType
			switch d := x.(type) {
			case *ast.FuncDecl:
				ft = d.Type
			case *ast.FuncLit:
				ft = d.Type
			default:
				return true
			}
			for _, fl := range ft.Params.List {
				if tv, ok := pk.Info.Types[fl.Type]; ok && isAppPtr(tv.Type) {
					n++
					break
				}
			}
			return true
		})
	})
	return n
}

// maxParams 是 internal/ui 的函数最多几个参数。
const maxParams = 8

func uiWideParamFuncs(p *Program) int {
	n := 0
	eachFile(p, []string{"internal/ui"}, func(_ *Package, f *ast.File) {
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Type.Params.NumFields() > maxParams {
				if os.Getenv("ARCH_DEBUG") != "" {
					println(fn.Name.Name, fn.Type.Params.NumFields())
				}
				n++
			}
		}
	})
	return n
}

// writesState 说 e（赋值的左边、取地址的对象）是不是落在 pkgs 里某个包声明的字段上（链上任一段）。
func writesState(info *types.Info, e ast.Expr, pkgs []string) bool {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.StarExpr:
			e = x.X
		case *ast.SelectorExpr:
			if s, ok := info.Selections[x]; ok && s.Kind() == types.FieldVal {
				if slices.Contains(pkgs, objPkg(s.Obj())) {
					return true
				}
			}
			e = x.X
		default:
			return false
		}
	}
}

func uiStateWrites(pkgs ...string) func(p *Program) int {
	return func(p *Program) int {
		n := 0
		debug := os.Getenv("ARCH_DEBUG") != ""
		hit := func(pk *Package, e ast.Expr) {
			n++
			if debug {
				println(strings.Join(pkgs, ","), p.Fset.Position(e.Pos()).String(), types.ExprString(e))
			}
		}
		eachFile(p, []string{"internal/ui"}, func(pk *Package, f *ast.File) {
			ast.Inspect(f, func(x ast.Node) bool {
				switch s := x.(type) {
				case *ast.AssignStmt:
					if s.Tok == token.DEFINE {
						return true
					}
					for _, l := range s.Lhs {
						if writesState(pk.Info, l, pkgs) {
							hit(pk, l)
						}
					}
				case *ast.IncDecStmt:
					if writesState(pk.Info, s.X, pkgs) {
						hit(pk, s.X)
					}
				case *ast.UnaryExpr:
					if s.Op == token.AND && writesState(pk.Info, s.X, pkgs) {
						hit(pk, s.X)
					}
				}
				return true
			})
		})
		return n
	}
}

func isKind(t types.Type) bool {
	n, ok := t.(*types.Named)
	return ok && n.Obj().Name() == "Kind" && objPkg(n.Obj()) == Module+"/internal/docs"
}

func kindFiles(p *Program) int {
	n := 0
	eachFile(p, append(AppPkgs(), "internal/ui"), func(pk *Package, f *ast.File) {
		found := false
		ast.Inspect(f, func(x ast.Node) bool {
			id, ok := x.(*ast.Ident)
			if !ok || found {
				return !found
			}
			if o := pk.Info.Uses[id]; o != nil && (isKind(o.Type()) || (o.Name() == "Kind" && objPkg(o) == Module+"/internal/docs")) {
				found = true
			}
			return true
		})
		if found {
			n++
		}
	})
	return n
}

// payloadFields、payloadTypes 是 docs 里按标签种类分的内容（docs/payload.go 和变基的计划）。
var (
	payloadFields = map[string]bool{"Replace": true, "Search": true, "Compare": true, "Side": true, "TermText": true, "Rebase": true}
	payloadTypes  = map[string]bool{"ReplaceInfo": true, "SearchInfo": true, "CompareInfo": true, "SidePreview": true, "TermTextInfo": true, "RebasePlan": true}
)

func payloadFiles(p *Program) int {
	docsPath := Module + "/internal/docs"
	n := 0
	eachFile(p, append(AppPkgs(), "internal/ui", "internal/docs"), func(pk *Package, f *ast.File) {
		found := false
		ast.Inspect(f, func(x ast.Node) bool {
			id, ok := x.(*ast.Ident)
			if !ok || found {
				return !found
			}
			switch o := pk.Info.Uses[id].(type) {
			case *types.TypeName:
				found = payloadTypes[o.Name()] && objPkg(o) == docsPath
			case *types.Var:
				// 只算 Doc 上的那几个：字段的类型是上面的内容类型（别的类型也可能有叫 Search 之类的字段）
				if o.IsField() && payloadFields[o.Name()] && objPkg(o) == docsPath {
					t := o.Type()
					if pt, ok := t.(*types.Pointer); ok {
						t = pt.Elem()
					}
					nt, ok := t.(*types.Named)
					found = ok && payloadTypes[nt.Obj().Name()]
				}
			}
			return true
		})
		if found {
			n++
		}
	})
	return n
}

// seam 是 app.Process（连同嵌进去的 langclient.Env）的字段或 Window.Proc 本身：那是给测试换的口子
// （剪贴板、取图、termd、语言服务器的进程…），不算读写内部状态。
func seam(s *types.Selection) bool {
	isProc := func(t types.Type) bool {
		if p, ok := t.(*types.Pointer); ok {
			t = p.Elem()
		}
		n, ok := t.(*types.Named)
		return ok && (n.Obj().Name() == "Process" && objPkg(n.Obj()) == appPath || n.Obj().Name() == "Env" && objPkg(n.Obj()) == appPath+"/langclient")
	}
	return isProc(s.Recv()) || isProc(s.Obj().Type())
}

// appPart 说 s 是不是 App 的 W / Ws：那只是写明走哪一份（窗口的还是工作区的），不算读写字段，
// 算的是后面那一跳。
func appPart(s *types.Selection) bool {
	t := s.Recv()
	if pt, ok := t.(*types.Pointer); ok {
		t = pt.Elem()
	}
	n, ok := t.(*types.Named)
	return ok && n.Obj().Name() == "App" && objPkg(n.Obj()) == appPath && (s.Obj().Name() == "W" || s.Obj().Name() == "Ws")
}

// uiTestFieldRefs 数 ui 测试里直接读写 declPkgs 里声明的字段的次数（ARCH_DEBUG=1 列出）。
func uiTestFieldRefs(declPkgs ...string) func(p *Program) int {
	return func(p *Program) int {
		pk := p.Pkgs["internal/ui"]
		n := 0
		debug := os.Getenv("ARCH_DEBUG") != ""
		for _, f := range pk.Files {
			if !pk.IsTest(f) {
				continue
			}
			ast.Inspect(f, func(x ast.Node) bool {
				if sel, ok := x.(*ast.SelectorExpr); ok {
					if s, ok := pk.Info.Selections[sel]; ok && s.Kind() == types.FieldVal && slices.Contains(declPkgs, objPkg(s.Obj())) && !seam(s) && !appPart(s) {
						n++
						if debug {
							println("uitest-field:", objPkg(s.Obj())[len(Module)+1:], p.Fset.Position(sel.Pos()).String(), types.ExprString(sel))
						}
					}
				}
				return true
			})
		}
		return n
	}
}
