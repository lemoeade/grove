package arch

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"os"
	"slices"
	"sort"
	"strings"
)

const (
	mygoEditor   = "github.com/egoist/mygo/ui/editor"
	mygoMarkdown = "github.com/egoist/mygo/ui/markdown"
	mygoUI       = "github.com/egoist/mygo/ui"
)

// Checked 是 Measure 要从源码类型检查的包；WithTests 里的连同包内测试一起查。
var (
	Checked   = append(AppPkgs(), "internal/ui", "internal/docs", "internal/ged", "internal/files", "internal/repo", "internal/text")
	WithTests = map[string]bool{"internal/ui": true}
)

// Metric 是一个指标的定义：名字、说明、怎么量。
type Metric struct {
	Name string
	Doc  string
	Of   func(p *Program) int
}

// Metrics 是全部指标，顺序就是报告里的顺序。名字一旦进了 baseline.json 就别改。
var Metrics = []Metric{
	{"fields/app.App", "App 的字段数（嵌入算一个）", fieldsOf("internal/app", "App")},
	{"fields/app.Window", "Window（跟着窗口走的那部分 App）的字段数", fieldsOf("internal/app", "Window")},
	{"fields/app.Workspace", "Workspace（跟着工作区走的那部分 App）的字段数", fieldsOf("internal/app", "Workspace")},
	{"fields/app.Repo", "Repo 的字段数（app.Repo 是 repo.Repo 的别名，量的是 repo.Repo；各模块按仓库记的挂件不算）", fieldsOf("internal/app", "Repo")},
	{"fields/docs.Doc", "docs.Doc 的字段数", fieldsOf("internal/docs", "Doc")},
	{"fields/ged.Diff", "ged.Diff 的字段数", fieldsOf("internal/ged", "Diff")},
	{"fields/ged.diffLayer", "ged.Diff 的 diff 层（比的内容）的字段数", fieldsOf("internal/ged", "diffLayer")},
	{"fields/ged.viewCore", "ged.Diff 的视图层（画、滚、指针）的字段数", fieldsOf("internal/ged", "viewCore")},
	{"fields/ged.editLayer", "ged.Diff 的编辑层（光标、撤销、查找）的字段数", fieldsOf("internal/ged", "editLayer")},
	{"methods/app.App", "App 上声明的方法数（值和指针接收者）", methodsOf("internal/app", "App")},
	{"methods/ged.Diff", "ged.Diff 上声明的方法数（跨层的；只用一层的挂在那一层上）", methodsOf("internal/ged", "Diff")},
	{"app/go-stmts", "internal/app（连同拆出来的模块包，下面说 app 的都是）里的 go 语句（不只是 go func）", goStmts},
	{"app/struct-copy", "整个 App 按值赋值（*a = *n）的次数", appStructCopy},
	{"gen-fields", "app / app/langclient / docs / files / repo 里手写的代际计数字段（名字以 gen / seq 结尾、有地方 ++ / += 的整数字段；只存一份副本的不算）", genFields},
	{"pkg-vars/app", "internal/app 的包级 var", pkgVars("internal/app")},
	{"pkg-vars/langclient", "internal/app/langclient 的包级 var（从 pkg-vars/app 里分出来的）", pkgVars("internal/app/langclient")},
	{"pkg-vars/ui", "internal/ui 的包级 var", pkgVars("internal/ui")},
	{"pkg-vars-written/app", "app 里在 init 以外被写的包级变量（可变全局，阶段 2 的退出条件看它）", pkgVarsWritten(AppPkgs()...)},
	{"pkg-vars-written/ui", "ui 里（连同包内测试）在 init 以外被写的包级变量", pkgVarsWritten("internal/ui")},
	{"ui/app-param-funcs", "internal/ui 里参数有 *app.App 的函数和方法", uiAppParamFuncs},
	{"ui/narrowable-app-funcs", "internal/ui 里还拿 *app.App、可它连同传下去的函数一共只用到 ≤8 个 App 方法、≤4 份状态（a.W.X / a.Ws.X 各算一份）的函数：这种该拿那几份状态和一个 ≤8 个方法的接口（阶段 7 的门槛，ARCH_DEBUG=1 列出）", uiNarrowableAppFuncs},
	{"ui/wide-param-funcs", "internal/ui 里参数超过 8 个的函数：一片界面的函数共用的那些放进它的结构体（gitPanel、fileTree、histPage……）（ARCH_DEBUG=1 列出）", uiWideParamFuncs},
	{"ui/state-writes", "internal/ui 写 app 包和 repo 包里声明的字段（赋值、++/--、取地址；链上任一段都算；ARCH_DEBUG=1 列出）", uiStateWrites(append(appPaths(), repoPath)...)},
	{"ui/settings-writes", "internal/ui 写 workspace 包里声明的字段（设置、布局；画的函数拿 *workspace.Settings / *workspace.Panels 以后靠它看着：改设置走 workspace 设置表的 Get/Set 或有名字的方法）", uiStateWrites(Module + "/internal/workspace")},
	{"ui/docs-writes", "internal/ui 写 docs 包里声明的字段（同上；Tab 的视图附件和 St 在 5b / 4 里搬走或删掉）", uiStateWrites(Module + "/internal/docs")},
	{"docs/payload-files", "app / ui / docs 里碰几种标签各自内容（Doc 的 Replace、Search、Compare、Side、TermText、Rebase 字段或它们的类型）的文件数：只该是开它的模块和画它的界面", payloadFiles},
	{"app/big-structs", "App、Window、Workspace、Repo 和它们直接挂着的 app / repo 包结构体（模块状态、分组、仓库上的挂件）里字段超过 25 个的个数（ARCH_DEBUG=1 列出）", bigStructs},
	{"modules/cross-refs", "internal/app 里在模块外面碰模块状态字段（modules.go 的 AppModules）的次数：模块之间经过方法", crossRefs},
	{"modules/unlisted-state", "声明在模块文件里、挂在 Workspace 上或仓库上的 app 结构体，却不在那个模块 State 列表里的个数：漏登记的状态 modules/cross-refs 看不见（ARCH_DEBUG=1 列出）", unlistedState},
	{"modules/foreign-calls", "internal/app 里一个模块的代码（门面方法，和它文件里的别的函数）直接调别的模块门面（具体 XMod 类型）的方法：不同的（调用的模块, 被调的模块.方法）对数；该经过消费者接口（ARCH_DEBUG=1 列出）", foreignCalls},
	{"modules/foreign-handles", "internal/app 里一个模块的代码拿到别的模块的具体门面：x.a.Y() 不在消费者访问器里，或写出别的门面类型名（参数、变量、转换、断言）的次数（ARCH_DEBUG=1 列出）", foreignHandles},
	{"modules/foreign-state-calls", "internal/app 里一个模块的代码调别的模块文件里声明的类型（模块状态、挂件、它们里面的结构体、交出去的值）的方法或读写它的字段的次数；门面、调用方自己声明的接口、拼装层和别的包里的类型、复合字面量不算（ARCH_DEBUG=1 列出）", foreignStateCalls},
	{"modules/consumer-ifaces-over-8", "消费者接口（模块访问别的模块用的、调用方声明的接口）里方法超过 8 个或一个也没有的个数（ARCH_DEBUG=1 列出）", consumerSizes},
	{"modules/consumer-ifaces-elsewhere", "声明在调用方模块文件以外（别的模块、拼装层，或被几个模块共用）的消费者接口个数（ARCH_DEBUG=1 列出）", misplacedIfaces},
	{"kind-files", "app / ui 里用到 docs.Kind（类型或常量）的文件数", kindFiles},
	{"mygo-editor/buf-calls", "app / ui 里调 mygo editor.Buffer 方法的次数", bufCalls},
	{"mygo-editor/uses", "app / ui 里引用 mygo ui/editor 包里任何东西的次数", mygoEditorUses},
	{"mygo-editor/text-types", "app / ui / docs 里绕过 internal/text 直接引用 mygo editor 包级名字（text 里有别名的）的次数", mygoTextTypes},
	{"mygo-widgets", "app / ui / docs 里用 mygo editor.View / DiffView / DiffState / State、markdown.View 的次数", mygoWidgets},
	{"docs/st-refs", "app / ui 里碰 docs.Doc.St（mygo 的 editor.State）的次数：编辑模型经过 Doc 的方法（docs/editing.go），5b 结束时为 0", stRefs},
	{"ui/useGedEditor-conds", "useGedEditor 里 && 连起来的条件个数", useGedEditorConds},
	{"ui/resting-calls", "restingEditor / restingDiff 的调用点", restingCalls},
	{"env-fallbacks", "WORKBENCH_GED / WORKBENCH_GMD / WORKBENCH_GED_EDITOR 回退开关的字符串字面量", envFallbacks},
	{"inversions", "反向依赖：docs→ged/gmd/mygo ui，search→docs，workspace→lsp，uikit→app/docs/workspace/ui，repo→app/ui/mygo ui，app 拆出来的模块包（app/problems、app/langclient）→app/ui", inversions},
	{"app/embeds", "App 的嵌入字段数（靠提升用 Window / Workspace 的字段；拆掉后为 0）", appEmbeds},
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

func fieldsOf(pkg, name string) func(p *Program) int {
	return func(p *Program) int {
		n := named(p, pkg, name)
		if n == nil {
			return 0
		}
		if s, ok := n.Underlying().(*types.Struct); ok {
			return s.NumFields()
		}
		return 0
	}
}

func methodsOf(pkg, name string) func(p *Program) int {
	return func(p *Program) int {
		if n := named(p, pkg, name); n != nil {
			return n.NumMethods()
		}
		return 0
	}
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

func isAppStruct(t types.Type) bool {
	n, ok := t.(*types.Named)
	return ok && n.Obj().Name() == "App" && objPkg(n.Obj()) == appPath
}

func appStructCopy(p *Program) int {
	n := 0
	eachFile(p, Checked, func(pk *Package, f *ast.File) {
		ast.Inspect(f, func(x ast.Node) bool {
			as, ok := x.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for _, l := range as.Lhs {
				if tv, ok := pk.Info.Types[l]; ok && isAppStruct(tv.Type) {
					n++
				}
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

func pkgVars(pkg string) func(p *Program) int {
	return func(p *Program) int {
		n := 0
		eachFile(p, []string{pkg}, func(_ *Package, f *ast.File) {
			for _, d := range f.Decls {
				g, ok := d.(*ast.GenDecl)
				if !ok || g.Tok != token.VAR {
					continue
				}
				for _, s := range g.Specs {
					for _, id := range s.(*ast.ValueSpec).Names {
						if id.Name != "_" {
							n++
						}
					}
				}
			}
		})
		return n
	}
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
	return ok && isAppStruct(ptr.Elem())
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

// 窄化门槛：拿 *app.App 的函数要是一共只用到这么多，就该拿接口和那几份状态。
const (
	narrowMaxActs  = 8
	narrowMaxState = 4
)

// appNeed 是一个拿 *app.App 的函数连同它把 a 传下去的函数一共用到的：App 方法、状态（a.W.X / a.Ws.X），
// 以及 a 有没有被拿去做别的（存起来、传给 ui 以外的函数……），那样就只能整个拿 App。
type appNeed struct {
	acts, state map[string]bool
	whole       bool
	calls       []types.Object // 把 a 传下去的 ui 函数
}

// uiNarrowableAppFuncs 数 internal/ui 里拿 *app.App、却一共只用到 ≤narrowMaxActs 个方法、≤narrowMaxState 份状态的函数。
// 超过的是拼装层（菜单、整栏、根视图）：它们照样拿 *app.App，不另造一个聚合的 Env 去装它（见 docs/architecture/ui.md）。
func uiNarrowableAppFuncs(p *Program) int {
	needs, decls := uiAppNeeds(p)
	n := 0
	debug := os.Getenv("ARCH_DEBUG") != ""
	var hits []string
	for obj, nd := range needs {
		if uiStateKeys[obj.Name()] || nd.whole || len(nd.acts) > narrowMaxActs || len(nd.state) > narrowMaxState {
			continue
		}
		n++
		if debug {
			hits = append(hits, p.Fset.Position(decls[obj].Pos()).String()+" "+obj.Name()+" acts="+strings.Join(sortedKeys(nd.acts), ",")+" state="+strings.Join(sortedKeys(nd.state), ","))
		}
	}
	sort.Strings(hits)
	for _, h := range hits {
		println("narrowable:", h)
	}
	return n
}

// uiAppNeeds 是 internal/ui 里每个拿 *app.App 的函数连同传下去的函数一共要的（到不动点）。
func uiAppNeeds(p *Program) (map[types.Object]*appNeed, map[types.Object]*ast.FuncDecl) {
	pk := p.Pkgs["internal/ui"]
	parent := map[ast.Node]ast.Node{}
	needs := map[types.Object]*appNeed{}
	decls := map[types.Object]*ast.FuncDecl{}
	for _, f := range pk.Files {
		if pk.IsTest(f) {
			continue
		}
		var stack []ast.Node
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			if len(stack) > 0 {
				parent[n] = stack[len(stack)-1]
			}
			stack = append(stack, n)
			return true
		})
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			var pv types.Object
			for _, fl := range fd.Type.Params.List {
				if tv, ok := pk.Info.Types[fl.Type]; ok && isAppPtr(tv.Type) {
					if len(fl.Names) == 1 {
						pv = pk.Info.Defs[fl.Names[0]]
					}
					break
				}
			}
			if pv == nil {
				continue
			}
			obj := pk.Info.Defs[fd.Name]
			decls[obj] = fd
			needs[obj] = &appNeed{acts: map[string]bool{}, state: map[string]bool{}, whole: pv.Name() == "_"}
			needs[obj].collect(pk, parent, fd, pv)
		}
	}
	// 传下去的函数的需要并进来，到不动点
	for changed := true; changed; {
		changed = false
		for _, nd := range needs {
			for _, c := range nd.calls {
				cn := needs[c]
				if cn == nil {
					if !nd.whole {
						nd.whole, changed = true, true
					}
					continue
				}
				if cn.whole && !nd.whole {
					nd.whole, changed = true, true
				}
				for k := range cn.acts {
					if !nd.acts[k] {
						nd.acts[k], changed = true, true
					}
				}
				for k := range cn.state {
					if !nd.state[k] {
						nd.state[k], changed = true, true
					}
				}
			}
		}
	}
	return needs, decls
}

// uiStateKeys 是按 a.W.View / a.Ws 认窗口、工作区的两个函数：只有它们得拿整个 App（工作区换了它们要知道）。
var uiStateKeys = map[string]bool{"winOf": true, "wsOf": true}

// collect 记下 fd 体里 a（pv）的每个用处。
func (nd *appNeed) collect(pk *Package, parent map[ast.Node]ast.Node, fd *ast.FuncDecl, pv types.Object) {
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok || pk.Info.Uses[id] != pv {
			return true
		}
		switch par := parent[id].(type) {
		case *ast.SelectorExpr:
			sel := pk.Info.Selections[par]
			if sel == nil {
				nd.whole = true
				return true
			}
			if sel.Kind() != types.FieldVal {
				// a.Ed() 这种访问器拿到的是模块门面：算的是门面上用到的方法（a.Ed().Save 算 Ed.Save），访问器本身不算
				if call, ok := parent[par].(*ast.CallExpr); ok && call.Fun == par && isFacade(pk.Info.TypeOf(call)) {
					if !nd.facadeUse(pk, parent, call, par.Sel.Name) {
						nd.whole = true
					}
					return true
				}
				nd.acts[par.Sel.Name] = true
				return true
			}
			// a.W / a.Ws 再往下一段算一份状态；整个 a.W / a.Ws 拿走也是一份
			key := par.Sel.Name
			if gp, ok := parent[par].(*ast.SelectorExpr); ok && gp.X == par {
				key += "." + gp.Sel.Name
			}
			nd.state[key] = true
		case *ast.CallExpr:
			callee := calleeObj(pk.Info, par.Fun)
			sig, _ := pk.Info.TypeOf(par.Fun).(*types.Signature)
			if sig == nil || callee == nil {
				nd.whole = true
				return true
			}
			// winOf / wsOf 是界面按窗口、工作区挂自己状态的地方：拿它们结果的函数改拿 *winState / *wsView，算一份状态
			if callee.Pkg() == pk.Types && uiStateKeys[callee.Name()] {
				nd.state[callee.Name()] = true
				return true
			}
			for i, arg := range par.Args {
				if arg != ast.Expr(id) {
					continue
				}
				pt := sig.Params().At(min(i, sig.Params().Len()-1)).Type()
				if iface, ok := pt.Underlying().(*types.Interface); ok && !isAppPtr(pt) {
					for j := 0; j < iface.NumMethods(); j++ {
						nd.acts[iface.Method(j).Name()] = true
					}
					continue
				}
				if callee.Pkg() == pk.Types {
					nd.calls = append(nd.calls, callee)
				} else {
					nd.whole = true
				}
			}
		default:
			nd.whole = true
		}
		return true
	})
}

// isFacade 说 t 是不是 app 的模块门面（type XMod struct{ a *App }，或拆出来的模块包的 Mod；从 App 的访问器拿）。
func isFacade(t types.Type) bool {
	nt, ok := t.(*types.Named)
	return ok && slices.Contains(appPaths(), objPkg(nt.Obj())) && strings.HasSuffix(nt.Obj().Name(), "Mod")
}

// facadeUse 记下门面 call（a.Acc()）的用处：调它的方法、拿方法值算一个方法，传给接口参数算那个接口的方法；
// 别的用处（存起来、传给具体类型）报 false，调用方当整个拿 App 算。
func (nd *appNeed) facadeUse(pk *Package, parent map[ast.Node]ast.Node, call *ast.CallExpr, acc string) bool {
	switch gp := parent[call].(type) {
	case *ast.SelectorExpr:
		nd.acts[acc+"."+gp.Sel.Name] = true
		return true
	case *ast.CallExpr:
		sig, _ := pk.Info.TypeOf(gp.Fun).(*types.Signature)
		if sig == nil {
			return false
		}
		for i, arg := range gp.Args {
			if arg != ast.Expr(call) {
				continue
			}
			pt := sig.Params().At(min(i, sig.Params().Len()-1)).Type()
			iface, ok := pt.Underlying().(*types.Interface)
			if !ok {
				return false
			}
			for j := 0; j < iface.NumMethods(); j++ {
				nd.acts[acc+"."+iface.Method(j).Name()] = true
			}
		}
		return true
	}
	return false
}

func calleeObj(info *types.Info, fun ast.Expr) types.Object {
	switch f := fun.(type) {
	case *ast.Ident:
		return info.Uses[f]
	case *ast.SelectorExpr:
		return info.Uses[f.Sel]
	case *ast.IndexExpr:
		return calleeObj(info, f.X)
	case *ast.ParenExpr:
		return calleeObj(info, f.X)
	}
	return nil
}

func sortedKeys(m map[string]bool) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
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

func bufCalls(p *Program) int {
	n := 0
	eachFile(p, append(AppPkgs(), "internal/ui"), func(pk *Package, f *ast.File) {
		ast.Inspect(f, func(x ast.Node) bool {
			call, ok := x.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			s, ok := pk.Info.Selections[sel]
			if !ok || s.Kind() != types.MethodVal {
				return true
			}
			recv := types.Unalias(s.Recv()) // 经过 text 里的别名叫到的也算
			if ptr, ok := recv.(*types.Pointer); ok {
				recv = types.Unalias(ptr.Elem())
			}
			if nt, ok := recv.(*types.Named); ok && nt.Obj().Name() == "Buffer" && objPkg(nt.Obj()) == mygoEditor {
				n++
			}
			return true
		})
	})
	return n
}

func usesIn(p *Program, pkgs []string, match func(o types.Object) bool) int {
	n := 0
	eachFile(p, pkgs, func(pk *Package, f *ast.File) {
		ast.Inspect(f, func(x ast.Node) bool {
			if id, ok := x.(*ast.Ident); ok {
				if o := pk.Info.Uses[id]; o != nil && match(o) {
					n++
				}
			}
			return true
		})
	})
	return n
}

func mygoEditorUses(p *Program) int {
	return usesIn(p, append(AppPkgs(), "internal/ui"), func(o types.Object) bool { return objPkg(o) == mygoEditor })
}

// mygoTextTypes 数 app / ui / docs 里直接用 mygo editor 包级名字、而 internal/text 里有同名别名的地方（该经过 text）。
func mygoTextTypes(p *Program) int {
	tp := p.Pkgs["internal/text"]
	if tp == nil {
		// 没查 internal/text 就没有别名表可比：返回 0 会让这条永远过（以前就是这样），不如直接挂
		panic("mygo-editor/text-types：internal/text 不在 Checked 里")
	}
	sc := tp.Types.Scope()
	return usesIn(p, append(AppPkgs(), "internal/ui", "internal/docs"), func(o types.Object) bool {
		if _, ok := o.(*types.PkgName); ok || objPkg(o) != mygoEditor || o.Parent() != o.Pkg().Scope() {
			return false
		}
		return sc.Lookup(o.Name()) != nil
	})
}

func mygoWidgets(p *Program) int {
	return usesIn(p, append(AppPkgs(), "internal/ui", "internal/docs"), func(o types.Object) bool {
		if _, ok := o.(*types.PkgName); ok {
			return false
		}
		switch objPkg(o) {
		case mygoEditor:
			if o.Parent() != o.Pkg().Scope() {
				return false // 方法、字段不算，只算包级的类型和函数
			}
			switch o.Name() {
			case "View", "DiffView", "DiffState", "State":
				return true
			}
		case mygoMarkdown:
			return o.Name() == "View" && o.Parent() == o.Pkg().Scope()
		}
		return false
	})
}

func funcDecl(p *Program, pkg, name string) *ast.FuncDecl {
	var found *ast.FuncDecl
	eachFile(p, []string{pkg}, func(_ *Package, f *ast.File) {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil && fd.Name.Name == name {
				found = fd
			}
		}
	})
	if found == nil { // 同 named：记下
		p.noteMissing(pkg, name)
	}
	return found
}

func useGedEditorConds(p *Program) int {
	fd := funcDecl(p, "internal/ui", "useGedEditor")
	if fd == nil {
		return 0
	}
	n := 0
	var count func(e ast.Expr)
	count = func(e ast.Expr) {
		if pe, ok := e.(*ast.ParenExpr); ok {
			e = pe.X
		}
		if be, ok := e.(*ast.BinaryExpr); ok && be.Op == token.LAND {
			count(be.X)
			count(be.Y)
			return
		}
		n++
	}
	ast.Inspect(fd.Body, func(x ast.Node) bool {
		if r, ok := x.(*ast.ReturnStmt); ok {
			for _, e := range r.Results {
				count(e)
			}
		}
		return true
	})
	return n
}

func restingCalls(p *Program) int {
	return usesIn(p, []string{"internal/ui"}, func(o types.Object) bool {
		_, fn := o.(*types.Func)
		return fn && objPkg(o) == Module+"/internal/ui" && (o.Name() == "restingEditor" || o.Name() == "restingDiff")
	})
}

func envFallbacks(p *Program) int {
	n := 0
	eachFile(p, Checked, func(pk *Package, f *ast.File) {
		ast.Inspect(f, func(x ast.Node) bool {
			if bl, ok := x.(*ast.BasicLit); ok && bl.Kind == token.STRING {
				if tv, ok := pk.Info.Types[bl]; ok && tv.Value != nil {
					switch constant.StringVal(tv.Value) {
					case "WORKBENCH_GED", "WORKBENCH_GMD", "WORKBENCH_GED_EDITOR":
						n++
					}
				}
			}
			return true
		})
	})
	return n
}

// InversionEdges 列出现存的反向依赖边（"docs → internal/ged" 这样），给报告用。
func InversionEdges(p *Program) []string {
	bad := map[string][]string{
		"internal/docs":      {Module + "/internal/ged", Module + "/internal/gmd", mygoUI},
		"internal/search":    {Module + "/internal/docs"},
		"internal/workspace": {Module + "/internal/lsp"},
		// uikit 是界面共用的小部件：只认 mygo 和叶子包，不认应用状态，也不认 ui
		"internal/uikit": {appPath, Module + "/internal/docs", Module + "/internal/workspace", Module + "/internal/ui"},
		// repo 是仓库的领域模型：怎么读、怎么跑、怎么画在 app / ui，它不认它们
		"internal/repo": {appPath, Module + "/internal/ui", mygoUI},
	}
	// 从 app 里拆出来的模块：要的东西经过它自己的 Host，不认 app，也不认 ui
	for _, m := range AppModules {
		if m.Pkg != "" {
			bad[m.Pkg] = []string{appPath, Module + "/internal/ui"}
		}
	}
	var out []string
	for from, tos := range bad {
		for _, imp := range p.Imports[from] {
			for _, to := range tos {
				// mygo ui 的子包（editor、markdown……）也算
				if imp == to || (to == mygoUI && strings.HasPrefix(imp, mygoUI+"/")) {
					out = append(out, from+" → "+imp)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func inversions(p *Program) int { return len(InversionEdges(p)) }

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

// appEmbeds 是 App 的嵌入字段数：阶段 2 的嵌入（字段靠提升）拆掉以后为 0，用的地方写明 a.W / a.Ws。
func appEmbeds(p *Program) int {
	st := named(p, "internal/app", "App").Underlying().(*types.Struct)
	n := 0
	for i := range st.NumFields() {
		if st.Field(i).Embedded() {
			n++
		}
	}
	return n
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

// stRefs 数 app / ui 里用 docs.Doc 的 St 字段的地方（ui 连同包内测试）。
func stRefs(p *Program) int {
	return usesIn(p, append(AppPkgs(), "internal/ui"), func(o types.Object) bool {
		v, ok := o.(*types.Var)
		return ok && v.IsField() && v.Name() == "St" && objPkg(o) == Module+"/internal/docs"
	})
}
