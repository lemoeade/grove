package arch

import (
	"go/ast"
	"go/types"
	"path/filepath"
	"slices"
)

// AppModule 是 internal/app 里的一个模块：它的文件和它的状态类型（挂在 Workspace / Repo 上的那个结构体）。
// 状态类型的字段只有模块自己的文件碰，别的文件经过方法（测试不算）。新模块按 docs/refactor-plan.md 阶段 6 的顺序加在后面。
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
