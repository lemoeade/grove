package arch

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"sort"
)

// AppModule 是 internal/app 里的一个模块：名字、门面类型（type XMod struct{ a *App }）、它的文件和它的状态类型
// （挂在 Workspace 上的结构体，或挂在仓库上的挂件 repo.Ext）。
// 状态类型的字段只有模块自己的文件碰，别的文件经过方法（测试不算）。门面的方法不管在哪个文件都算门面的模块；
// 别的函数（不挂在门面上的方法、自由函数、命令表里的闭包）算它所在文件的模块，不在任何模块文件里的是拼装层。
// 拆成自己的包的模块（Pkg 不为空，app 的子包）没有文件和状态两列：门面是那个包的 Mod，字段碰不碰得到由编译器管，
// 它不认 app / ui 由分层表（layers.go 的 Apart）管；别的模块直接调它的门面方法。
// 新模块加在后面（见 docs/architecture/app.md）。
type AppModule struct {
	Name   string
	Facade string
	Files  []string
	State  []string
	Pkg    string
}

var AppModules = []AppModule{
	{Name: "problems", Facade: "Mod", Pkg: "internal/app/problems"},
	{Name: "langclient", Facade: "Mod", Pkg: "internal/app/langclient"},
	{Name: "terminals", Facade: "TermMod", Files: []string{"terminals.go", "termeditor.go", "termhist.go", "termd.go", "termtext.go", "agents.go", "termcommands.go", "tasks.go"},
		State: []string{"Terminals", "RepoTerms"}},
	{Name: "search", Facade: "SearchMod", Files: []string{"search.go", "searchdoc.go", "searchfollow.go", "searchhits.go", "places.go", "searchrecent.go", "replace.go", "replacepreview.go", "replaceundo.go", "replacechanged.go",
		"searchcommands.go"},
		State: []string{"SearchPages", "SearchState", "placesState"}},
	{Name: "history", Facade: "HistMod", Files: []string{"history.go", "histrows.go", "histload.go", "histfilter.go", "histquery.go", "histref.go", "localhist.go", "compare.go", "blame.go", "histcommands.go"},
		State: []string{"HistPanel", "History", "commitTitles"}},
	{Name: "palette", Facade: "PaletteMod", Files: []string{"palette.go", "palettefind.go", "palettemix.go", "palettenames.go", "palettepeek.go", "palettequery.go", "palettesym.go", "palettecommands.go"},
		State: []string{"PaletteState", "olCache"}},
	{Name: "filetree", Facade: "TreeMod", Files: []string{"tree.go", "chosen.go", "dirtip.go", "emptylazy.go", "exclude.go", "filecompare.go", "fileops.go", "fileundo.go", "treeclip.go", "treediff.go", "treedrag.go", "treeload.go", "treecommands.go"},
		State: []string{"TreeState", "RepoTree"}},
	{Name: "gitpanel", Facade: "GitMod", Files: []string{"changes.go", "gitchosen.go", "untracked.go", "wtstate.go", "stash.go", "stashing.go", "commit.go", "gitcommands.go"},
		State: []string{"GitPanel", "RepoPanel"}},
	{Name: "editors", Facade: "EdMod", Files: []string{"tabs.go", "docload.go", "groups.go", "tabswitch.go", "openeditors.go", "mirror.go", "held.go", "mdside.go", "mdplace.go", "peek.go", "autosave.go", "hotexit.go", "editorconfig.go", "cliwait.go", "edsession.go", "lastedit.go"},
		State: []string{"EditorState"}},
	{Name: "repos", Facade: "ReposMod", Files: []string{"repos.go", "watch.go", "repoload.go", "ready.go", "wtwatch.go", "docstatus.go"}},
	{Name: "gitops", Facade: "OpsMod", Files: []string{"ops.go", "gitrefs.go", "conflicts.go", "conflictwhole.go", "queue.go", "ending.go", "landed.go", "putback.go", "rebase.go", "clone.go", "gitdaily.go", "submodules.go",
		"askpass.go", "gitwhy.go", "ongoing.go", "hunks.go", "lines.go", "changeops.go", "diffedit.go", "diffnav.go"},
		State: []string{"NetJobs", "repoRebase", "putBack", "wtMerge"}},
	{Name: "worktrees", Facade: "WtMod", Files: []string{"worktrees.go"}},
	{Name: "workspaces", Facade: "SpaceMod", Files: []string{"workspaces.go", "session.go", "openarg.go", "windows.go", "recentws.go", "emptyws.go", "savews.go", "allopen.go", "updates.go", "clitool.go"},
		State: []string{"QuitState", "SpaceState"}},
	{Name: "settings", Facade: "PrefsMod", Files: []string{"settings.go", "settingsfile.go", "keybind.go"}},
	{Name: "markdown", Facade: "MDMod", Files: []string{"markdown.go", "mdimages.go", "mdimagenet.go", "render.go", "image.go", "links.go"}},
	{Name: "window", Facade: "WinMod", Files: []string{"dialogs.go", "focus.go", "lists.go", "zen.go", "bottommax.go"},
		State: []string{"ZenMode"}},
}

// path 是模块所在的包（全路径）。
func (m *AppModule) path() string {
	if m.Pkg != "" {
		return Module + "/" + m.Pkg
	}
	return appPath
}

// AppPkgs 是 internal/app 和从它拆出来的模块包（短名）：量“app 里……”的指标在这些包里一起量，
// 免得代码一搬进子包就从计数里消失。
func AppPkgs() []string {
	out := []string{"internal/app"}
	for _, m := range AppModules {
		if m.Pkg != "" {
			out = append(out, m.Pkg)
		}
	}
	return out
}

// appPaths 是 AppPkgs 的全路径。
func appPaths() []string {
	var out []string
	for _, pkg := range AppPkgs() {
		out = append(out, Module+"/"+pkg)
	}
	return out
}

// moduleOfFacade 是门面类型 nt 属于哪个模块（nil 为不是门面）。
func moduleOfFacade(nt *types.Named) *AppModule {
	for i := range AppModules {
		if m := &AppModules[i]; m.Facade == nt.Obj().Name() && m.path() == objPkg(nt.Obj()) {
			return m
		}
	}
	return nil
}

// CoreFiles 是 internal/app 里不属于任何模块的文件——拼装层：命令表和 Exec、确认、帧的几个阶段、菜单栏、进程级的状态，
// 和几个模块共用、不认 App 的小工具。app 里每个文件不是某个模块的就得列在这里（TestAppFiles）：新文件放哪是加的时候定的，
// 落在拼装层的代码模块的规矩管不到，不能是漏登记落进来的。
var CoreFiles = []string{"app.go", "feedback.go", "menu.go", "frame.go", "commands.go", "bind.go", "datadrop.go", "splittree.go", "process.go", "procstate.go",
	"paletteitem.go", "rowcache.go", "debounce.go", "memtrim.go", "probhost.go", "langhost.go", "probcommands.go", "lspcommands.go",
	"filelog.go", "windowstate.go", "chords.go"}

// moduleOfFile 是 app 的文件 base 属于哪个模块（nil 为拼装层：app.go、commands.go、frame.go……）。
func moduleOfFile(base string) *AppModule {
	for i := range AppModules {
		if slices.Contains(AppModules[i].Files, base) {
			return &AppModules[i]
		}
	}
	return nil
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

// UnlistedState 是声明在某个模块文件里、直接挂在 Workspace 上（字段）或挂在仓库上（repo.ExtKey[T] 的 T）的
// app 结构体，却不在那个模块的 State 列表里的（类型名 模块）。漏登记的状态 CrossRefs 看不见：
// 别的模块碰它的字段也不算数，modules/cross-refs 的 0 就是漏出来的。
func UnlistedState(p *Program) []string {
	var cands []*types.Named
	if ws := named(p, "internal/app", "Workspace"); ws != nil {
		if st, ok := ws.Underlying().(*types.Struct); ok {
			for i := range st.NumFields() {
				if nt, ok := st.Field(i).Type().(*types.Named); ok {
					cands = append(cands, nt)
				}
			}
		}
	}
	cands = append(cands, repoAttachments(p)...)
	var out []string
	for _, nt := range cands {
		obj := nt.Obj()
		if objPkg(obj) != appPath {
			continue
		}
		if _, ok := nt.Underlying().(*types.Struct); !ok {
			continue
		}
		m := moduleOfFile(filepath.Base(p.Fset.Position(obj.Pos()).Filename))
		if m != nil && !slices.Contains(m.State, obj.Name()) {
			out = append(out, obj.Name()+" "+m.Name)
		}
	}
	sort.Strings(out)
	return slices.Compact(out)
}

func unlistedState(p *Program) int {
	out := UnlistedState(p)
	if os.Getenv("ARCH_DEBUG") != "" {
		for _, s := range out {
			fmt.Println("unlisted state:", s)
		}
	}
	return len(out)
}

// MaxStructFields 是 App 的根和挂在上面的每个结构体最多几个字段（超过就该拆成更小的结构体）。
const MaxStructFields = 25

// BigStructs 是 App、Window、Workspace、Repo 和它们的字段里直接是 app（连同拆出来的模块包）/ repo 包结构体（值或指针）的那些，
// 以及 app 挂在仓库上的挂件（repo.ExtKey[T] 的 T：Git 栏的段、历史、文件树、终端……，原来是 Repo 的字段）中，
// 字段数超过 MaxStructFields 的（类型名 字段数）。
func BigStructs(p *Program) []string {
	var out []string
	seen := map[*types.Named]bool{}
	ours := func(n *types.Named) bool { return slices.Contains(append(appPaths(), repoPath), objPkg(n.Obj())) }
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

// callerModule 是 internal/app 里的函数声明 fd（在文件 base 里）属于哪个模块：门面的方法算门面的模块，
// App 的方法是拼装层（nil），别的函数（别的类型的方法、自由函数）算所在文件的模块，拼装层的文件为 nil。
func callerModule(pk *Package, base string, fd *ast.FuncDecl) *AppModule {
	if fd.Recv != nil && len(fd.Recv.List) > 0 {
		t := pk.Info.TypeOf(fd.Recv.List[0].Type)
		if pt, ok := t.(*types.Pointer); ok {
			t = pt.Elem()
		}
		if nt, ok := t.(*types.Named); ok && objPkg(nt.Obj()) == appPath {
			if m := moduleOfFacade(nt); m != nil {
				return m
			}
			if nt.Obj().Name() == "App" {
				return nil
			}
		}
	}
	return moduleOfFile(base)
}

// eachModuleCode 对 internal/app 里属于某个模块的代码调 fn：函数声明（fd 为它，归属见 callerModule），
// 以及模块文件里的包级声明（var、const、type；fd 为 nil），免得把调用挪进包级变量的初始值躲开。
func eachModuleCode(p *Program, fn func(pk *Package, n ast.Node, fd *ast.FuncDecl, m *AppModule)) {
	eachFile(p, []string{"internal/app"}, func(pk *Package, f *ast.File) {
		base := filepath.Base(p.Fset.File(f.Pos()).Name())
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if m := callerModule(pk, base, d); m != nil && d.Body != nil {
					fn(pk, d, d, m)
				}
			case *ast.GenDecl:
				if m := moduleOfFile(base); m != nil && d.Tok != token.IMPORT {
					fn(pk, d, nil, m)
				}
			}
		}
	})
}

func debugList(name string, out []string) int {
	if os.Getenv("ARCH_DEBUG") != "" {
		for _, s := range out {
			fmt.Println(name+":", s)
		}
	}
	return len(out)
}
