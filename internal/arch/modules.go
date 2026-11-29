package arch

import (
	"fmt"
	"go/ast"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"sort"
)

// AppModule 是 internal/app 里的一个模块：它的文件和它的状态类型（挂在 Workspace 上的结构体，或挂在仓库上的挂件 repo.Ext）。
// 状态类型的字段只有模块自己的文件碰，别的文件经过方法（测试不算）。新模块加在后面（见 docs/architecture/app.md）。
type AppModule struct {
	Name  string
	Files []string
	State []string
}

var AppModules = []AppModule{
	{"terminals", []string{"terminals.go", "termeditor.go", "termjobs.go", "termhist.go", "termd.go", "termtext.go", "agents.go", "termcommands.go"}, []string{"Terminals", "RepoTerms"}},
	{"lspclient", []string{"lsp.go", "lspaction.go", "lspcomplete.go", "lspcustom.go", "lspedit.go", "lspformat.go", "lspmem.go",
		"lsporphan.go", "lsprename.go", "lspsig.go", "lspsym.go", "lspwatch.go", "hover.go", "definition.go", "references.go",
		"symindex.go", "wordcomplete.go", "snippets.go", "lspcommands.go", "format.go"}, []string{"lspState"}},
	{"search", []string{"search.go", "searchdoc.go", "searchfollow.go", "replace.go", "replacepreview.go", "replaceundo.go",
		"searchcommands.go"}, []string{"SearchState"}},
	{"history", []string{"history.go", "histfilter.go", "histquery.go", "histref.go", "localhist.go", "compare.go", "blame.go", "histcommands.go"},
		[]string{"HistPanel", "History"}},
	{"problems", []string{"lint.go", "probcommands.go"}, []string{"Problems"}},
	{"palette", []string{"palette.go", "palettesym.go", "palettecommands.go"}, []string{"PaletteState", "olCache"}},
	{"filetree", []string{"chosen.go", "dirtip.go", "exclude.go", "filecompare.go", "fileops.go", "fileundo.go", "tree.go", "treeclip.go", "treediff.go", "treedrag.go", "treecommands.go"}, []string{"TreeState"}},
	{"gitpanel", []string{"changes.go", "gitchosen.go", "untracked.go", "wtstate.go", "stash.go", "commit.go", "gitcommands.go"}, []string{"GitPanel", "RepoPanel"}},
	{"editors", []string{"tabs.go", "groups.go", "tabswitch.go", "openeditors.go", "mirror.go", "mdside.go", "peek.go", "autosave.go"}, []string{"EditorState"}},
}

// moduleOfState 是状态类型 name 属于哪个模块（nil 为不是模块的状态）。
func moduleOfState(name string) *AppModule {
	for i := range AppModules {
		if slices.Contains(AppModules[i].State, name) {
			return &AppModules[i]
		}
	}
	return nil
}

// CrossRefs 是 internal/app 里在模块外面碰模块状态字段的地方（文件:行 模块.字段）。
func CrossRefs(p *Program) []string {
	var out []string
	eachFile(p, []string{"internal/app"}, func(pk *Package, f *ast.File) {
		base := filepath.Base(p.Fset.File(f.Pos()).Name())
		ast.Inspect(f, func(x ast.Node) bool {
			se, ok := x.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			s := pk.Info.Selections[se]
			if s == nil || s.Kind() != types.FieldVal {
				return true
			}
			r := s.Recv()
			if pt, ok := r.(*types.Pointer); ok {
				r = pt.Elem()
			}
			nt, ok := r.(*types.Named)
			if !ok || objPkg(nt.Obj()) != appPath {
				return true
			}
			if m := moduleOfState(nt.Obj().Name()); m != nil && !slices.Contains(m.Files, base) {
				out = append(out, p.Fset.Position(se.Pos()).String()+" "+m.Name+"."+se.Sel.Name)
			}
			return true
		})
	})
	return out
}

func crossRefs(p *Program) int { return len(CrossRefs(p)) }

// MaxStructFields 是 App 的根和挂在上面的每个结构体最多几个字段（超过就该拆成更小的结构体）。
const MaxStructFields = 25

// BigStructs 是 App、Window、Workspace、Repo 和它们的字段里直接是 app / repo 包结构体（值或指针）的那些，
// 以及 app 挂在仓库上的挂件（repo.ExtKey[T] 的 T：Git 栏的段、历史、文件树、终端……，原来是 Repo 的字段）中，
// 字段数超过 MaxStructFields 的（类型名 字段数）。
func BigStructs(p *Program) []string {
	var out []string
	seen := map[*types.Named]bool{}
	ours := func(n *types.Named) bool { pk := objPkg(n.Obj()); return pk == appPath || pk == repoPath }
	var visit func(n *types.Named, depth int)
	visit = func(n *types.Named, depth int) {
		if n == nil || seen[n] {
			return
		}
		seen[n] = true
		s, ok := n.Underlying().(*types.Struct)
		if !ok {
			return
		}
		if s.NumFields() > MaxStructFields {
			out = append(out, fmt.Sprintf("%s %d", n.Obj().Name(), s.NumFields()))
		}
		if depth == 0 {
			return
		}
		for i := range s.NumFields() {
			t := s.Field(i).Type()
			if pt, ok := t.(*types.Pointer); ok {
				t = pt.Elem()
			}
			if nt, ok := t.(*types.Named); ok && ours(nt) {
				visit(nt, depth-1)
			}
		}
	}
	for _, root := range []string{"App", "Window", "Workspace", "Repo"} {
		visit(named(p, "internal/app", root), 1)
	}
	for _, n := range repoAttachments(p) {
		visit(n, 0) // 和原来 Repo 的字段一样深
	}
	sort.Strings(out)
	return out
}

// repoAttachments 是 app 挂在仓库上的挂件类型：app 里实例化 repo.ExtKey[T] 的 T（app 包的结构体）。
func repoAttachments(p *Program) []*types.Named {
	var out []*types.Named
	pk := p.Pkgs["internal/app"]
	for _, inst := range pk.Info.Instances {
		nt, ok := inst.Type.(*types.Named)
		if !ok || nt.Obj().Name() != "ExtKey" || objPkg(nt.Obj()) != repoPath || nt.TypeArgs().Len() != 1 {
			continue
		}
		if t, ok := nt.TypeArgs().At(0).(*types.Named); ok && objPkg(t.Obj()) == appPath && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

func bigStructs(p *Program) int {
	out := BigStructs(p)
	if os.Getenv("ARCH_DEBUG") != "" {
		for _, s := range out {
			fmt.Println("big struct:", s)
		}
	}
	return len(out)
}

// ForeignCalls 是 internal/app 里一个模块门面的方法（接收者是 XMod）调别的模块门面的方法的地方，去重成
// "调用的门面 → 被调的门面.方法"。App 自己的方法（拼装层）调门面不算。
func ForeignCalls(p *Program) []string {
	seen := map[string]bool{}
	eachFile(p, []string{"internal/app"}, func(pk *Package, f *ast.File) {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || fd.Body == nil {
				continue
			}
			from := pk.Info.TypeOf(fd.Recv.List[0].Type)
			if !isFacade(from) {
				continue
			}
			fromName := from.(*types.Named).Obj().Name()
			ast.Inspect(fd.Body, func(x ast.Node) bool {
				se, ok := x.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				s := pk.Info.Selections[se]
				if s == nil || s.Kind() != types.MethodVal || !isFacade(s.Recv()) {
					return true
				}
				to := s.Recv().(*types.Named).Obj().Name()
				if to != fromName {
					seen[fromName+" → "+to+"."+se.Sel.Name] = true
				}
				return true
			})
		}
	})
	var out []string
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func foreignCalls(p *Program) int {
	out := ForeignCalls(p)
	if os.Getenv("ARCH_DEBUG") != "" {
		for _, s := range out {
			fmt.Println("foreign call:", s)
		}
	}
	return len(out)
}
