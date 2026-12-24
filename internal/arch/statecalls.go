package arch

import (
	"go/ast"
	"go/types"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// declModule 是具名类型 nt 声明在哪个模块的文件里：nil 为不是 app 包的类型，或声明在拼装层的文件里
// （App、Window、Workspace、Command、Process……，大家共用的词汇）。
func declModule(p *Program, nt *types.Named) *AppModule {
	if nt == nil || objPkg(nt.Obj()) != appPath {
		return nil
	}
	return moduleOfFile(filepath.Base(p.Fset.Position(nt.Obj().Pos()).Filename))
}

func deref(t types.Type) types.Type {
	if pt, ok := t.(*types.Pointer); ok {
		return pt.Elem()
	}
	return t
}

// selOwner 是选择 s 选中的方法或字段属于哪个具名类型：方法看声明它的接收者（提升来的算被嵌入的那个类型，
// 接口的方法算接口），字段沿嵌入链走到它真正所在的结构体。
func selOwner(s *types.Selection) (*types.Named, string) {
	switch s.Kind() {
	case types.MethodVal, types.MethodExpr:
		fn, ok := s.Obj().(*types.Func)
		if !ok {
			return nil, ""
		}
		recv := fn.Type().(*types.Signature).Recv()
		if recv == nil {
			return nil, ""
		}
		if nt, ok := deref(recv.Type()).(*types.Named); ok {
			return nt, "method"
		}
		nt, _ := deref(s.Recv()).(*types.Named) // 接口的方法：接收者是接口本身
		return nt, "method"
	case types.FieldVal:
		r := deref(s.Recv())
		idx := s.Index()
		for _, i := range idx[:len(idx)-1] {
			st, ok := r.Underlying().(*types.Struct)
			if !ok {
				return nil, ""
			}
			r = deref(st.Field(i).Type())
		}
		nt, _ := r.(*types.Named)
		return nt, "field"
	}
	return nil, ""
}

// ForeignStateCalls 是 internal/app 里一个模块的代码（门面方法，和它文件里的别的函数、包级声明，见 callerModule）
// 调别的模块的类型的方法、读写它的字段的地方（文件:行 调用的模块 → 类型的模块 method|field 类型.名字）。
// 类型算声明它的文件所在的模块：模块的状态（PanelOf(r) 的 RepoPanel、Workspace.Tree 的 TreeState……）、
// 挂件、它里面的结构体和它交出去的值都在内。不算的：门面（模块之间就是直接调门面的方法：a.Term().X()）、
// 拼装层文件和别的包里声明的类型（App、Window、Workspace、Repo、Command 这些大家共用的词汇），
// 以及复合字面量（造一个值交给它的模块，比如 FocusReq{…}，是参数）。
// 拼装层（App 的方法、不属于模块的文件）用别的模块的类型不算。
func ForeignStateCalls(p *Program) []string {
	var out []string
	eachModuleCode(p, func(pk *Package, n ast.Node, _ *ast.FuncDecl, from *AppModule) {
		ast.Inspect(n, func(x ast.Node) bool {
			se, ok := x.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			s := pk.Info.Selections[se]
			if s == nil {
				return true
			}
			nt, kind := selOwner(s)
			if nt == nil || isFacade(nt) {
				return true
			}
			if to := declModule(p, nt); to != nil && to != from {
				out = append(out, p.Fset.Position(se.Pos()).String()+" "+from.Name+" → "+to.Name+" "+kind+" "+nt.Obj().Name()+"."+se.Sel.Name)
			}
			return true
		})
	})
	sort.Strings(out)
	return out
}

func foreignStateCalls(p *Program) int { return debugList("foreign state call", ForeignStateCalls(p)) }

// isFacade 说 t 是不是 app 的模块门面（type XMod struct{ a *App }，或拆出来的模块包的 Mod；从 App 的访问器拿）。
func isFacade(t types.Type) bool {
	nt, ok := t.(*types.Named)
	return ok && slices.Contains(appPaths(), objPkg(nt.Obj())) && strings.HasSuffix(nt.Obj().Name(), "Mod")
}
