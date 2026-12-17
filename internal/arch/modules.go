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
// 它不认 app / ui 由 inversions 管；别的模块用它照样经过自己声明的消费者接口。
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
	{Name: "terminals", Facade: "TermMod", Files: []string{"terminals.go", "termeditor.go", "termjobs.go", "termhist.go", "termd.go", "termtext.go", "agents.go", "agentnotify.go", "termcommands.go", "tasks.go"},
		State: []string{"Terminals", "RepoTerms"}},
	{Name: "search", Facade: "SearchMod", Files: []string{"search.go", "searchdoc.go", "searchfollow.go", "replace.go", "replacepreview.go", "replaceundo.go",
		"searchcommands.go"},
		State: []string{"SearchState"}},
	{Name: "history", Facade: "HistMod", Files: []string{"history.go", "histload.go", "histfilter.go", "histquery.go", "histref.go", "localhist.go", "compare.go", "blame.go", "histcommands.go"},
		State: []string{"HistPanel", "History"}},
	{Name: "palette", Facade: "PaletteMod", Files: []string{"palette.go", "palettesym.go", "palettecommands.go"},
		State: []string{"PaletteState", "olCache"}},
	{Name: "filetree", Facade: "TreeMod", Files: []string{"chosen.go", "dirtip.go", "emptylazy.go", "exclude.go", "filecompare.go", "fileops.go", "fileundo.go", "tree.go", "treeclip.go", "treediff.go", "treedrag.go", "treeload.go", "treecommands.go"},
		State: []string{"TreeState", "RepoTree"}},
	{Name: "gitpanel", Facade: "GitMod", Files: []string{"changes.go", "gitchosen.go", "untracked.go", "wtstate.go", "stash.go", "commit.go", "gitcommands.go"},
		State: []string{"GitPanel", "RepoPanel"}},
	{Name: "editors", Facade: "EdMod", Files: []string{"tabs.go", "docload.go", "groups.go", "tabswitch.go", "openeditors.go", "mirror.go", "held.go", "mdside.go", "peek.go", "autosave.go", "edsession.go"},
		State: []string{"EditorState"}},
	{Name: "repos", Facade: "ReposMod", Files: []string{"repos.go", "watch.go", "repoload.go", "ready.go", "wtwatch.go", "docstatus.go"}},
	{Name: "gitops", Facade: "OpsMod", Files: []string{"ops.go", "gitrefs.go", "conflicts.go", "queue.go", "rebase.go", "clone.go", "gitdaily.go", "submodules.go",
		"askpass.go", "gitwhy.go", "ongoing.go", "hunks.go", "lines.go", "diffedit.go", "diffnav.go"},
		State: []string{"NetJobs", "repoRebase"}},
	{Name: "worktrees", Facade: "WtMod", Files: []string{"worktrees.go"}},
	{Name: "workspaces", Facade: "SpaceMod", Files: []string{"workspaces.go", "session.go", "openarg.go", "windows.go", "allopen.go", "updates.go"},
		State: []string{"QuitState"}},
	{Name: "settings", Facade: "PrefsMod", Files: []string{"settingsfile.go", "settings.go", "keybind.go"}},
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

// facadeModule 是 t 作为模块门面属于哪个模块（nil 为 t 不是门面）。
func facadeModule(t types.Type) *AppModule {
	if !isFacade(t) {
		return nil
	}
	return moduleOfFacade(t.(*types.Named))
}

// eachModuleFunc 对 internal/app 每个非测试文件里属于某个模块的函数声明调 fn（拼装层的跳过）。
func eachModuleFunc(p *Program, fn func(pk *Package, base string, fd *ast.FuncDecl, m *AppModule)) {
	eachFile(p, []string{"internal/app"}, func(pk *Package, f *ast.File) {
		base := filepath.Base(p.Fset.File(f.Pos()).Name())
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			if m := callerModule(pk, base, fd); m != nil {
				fn(pk, base, fd, m)
			}
		}
	})
}

// eachModuleCode 对 internal/app 里属于某个模块的代码调 fn：函数声明（fd 为它，归属同 eachModuleFunc），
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

// ForeignCalls 是 internal/app 里一个模块的代码直接调别的模块门面（具体的 XMod 类型）的方法的地方，去重成
// "调用的模块 → 被调的模块.方法"。模块的代码是它门面上的方法，加上它文件里的别的函数（自由函数、
// 别的类型的方法、命令表的闭包），所以把调用挪进自由函数躲不开它。App 自己的方法和拼装层文件（拼装层）不算。
// 模块之间该经过调用方声明的消费者接口（见 ConsumerIfaces）。
func ForeignCalls(p *Program) []string {
	seen := map[string]bool{}
	eachModuleCode(p, func(pk *Package, n ast.Node, _ *ast.FuncDecl, from *AppModule) {
		ast.Inspect(n, func(x ast.Node) bool {
			se, ok := x.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			s := pk.Info.Selections[se]
			if s == nil || (s.Kind() != types.MethodVal && s.Kind() != types.MethodExpr) {
				return true
			}
			if to := facadeModule(s.Recv()); to != nil && to != from {
				seen[from.Name+" → "+to.Name+"."+se.Sel.Name] = true
			}
			return true
		})
	})
	var out []string
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ConsumerIface 是一个模块向另一个模块要的消费者接口：调用方门面上一个不带参数、只有一句
// return x.a.Y() 的访问器（如 func (em EdMod) term() edTermDeps { return em.a.Term() }）的结果类型。
type ConsumerIface struct {
	Name     string     // 接口类型名
	Caller   *AppModule // 声明访问器的模块
	Provider *AppModule // 访问器交出去的门面的模块
	Methods  int        // 方法数（连同嵌入的）
	File     string     // 接口声明所在的文件
}

// depsAccessor 说 fd 是不是模块 m 的消费者访问器；是的话返回它交出去的门面调用和接口类型。
func depsAccessor(pk *Package, fd *ast.FuncDecl, m *AppModule) (*ast.CallExpr, *types.Named) {
	if fd.Recv == nil || fd.Type.Params.NumFields() != 0 || fd.Type.Results.NumFields() != 1 || len(fd.Body.List) != 1 {
		return nil, nil
	}
	if fm := facadeModule(pk.Info.TypeOf(fd.Recv.List[0].Type)); fm != m {
		return nil, nil
	}
	ret, ok := fd.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return nil, nil
	}
	call, ok := ret.Results[0].(*ast.CallExpr)
	if !ok {
		return nil, nil
	}
	if to := facadeModule(pk.Info.TypeOf(call)); to == nil || to == m {
		return nil, nil
	}
	nt, ok := pk.Info.TypeOf(fd.Type.Results.List[0].Type).(*types.Named)
	if !ok || objPkg(nt.Obj()) != appPath {
		return nil, nil
	}
	if _, ok := nt.Underlying().(*types.Interface); !ok {
		return nil, nil
	}
	return call, nt
}

// ConsumerIfaces 是 internal/app 里全部的消费者接口，按名字排。
func ConsumerIfaces(p *Program) []ConsumerIface {
	var out []ConsumerIface
	seen := map[string]bool{}
	eachModuleFunc(p, func(pk *Package, _ string, fd *ast.FuncDecl, m *AppModule) {
		call, nt := depsAccessor(pk, fd, m)
		if nt == nil {
			return
		}
		key := m.Name + "/" + nt.Obj().Name()
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, ConsumerIface{
			Name:     nt.Obj().Name(),
			Caller:   m,
			Provider: facadeModule(pk.Info.TypeOf(call)),
			Methods:  nt.Underlying().(*types.Interface).NumMethods(),
			File:     filepath.Base(p.Fset.Position(nt.Obj().Pos()).Filename),
		})
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// MaxConsumerMethods 是一个消费者接口最多几个方法：要得更多就按用途拆，或者把方法挪到拥有数据的模块。
const MaxConsumerMethods = 8

// BadConsumerSizes 是方法超过 MaxConsumerMethods 的消费者接口，以及没有方法的（那等于 any，用的时候得断言回门面）。
func BadConsumerSizes(p *Program) []string {
	var out []string
	for _, c := range ConsumerIfaces(p) {
		if c.Methods == 0 || c.Methods > MaxConsumerMethods {
			out = append(out, fmt.Sprintf("%s (%s → %s) %d", c.Name, c.Caller.Name, c.Provider.Name, c.Methods))
		}
	}
	return out
}

// MisplacedConsumers 是声明在调用方模块文件以外的消费者接口（别的模块的文件、拼装层），
// 包括被几个模块共用的那种：接口是调用方要什么，跟着调用方走。
func MisplacedConsumers(p *Program) []string {
	var out []string
	for _, c := range ConsumerIfaces(p) {
		if !slices.Contains(c.Caller.Files, c.File) {
			out = append(out, fmt.Sprintf("%s (%s) declared in %s", c.Name, c.Caller.Name, c.File))
		}
	}
	return out
}

// ForeignHandles 是一个模块的代码拿到别的模块门面的地方：得到别的门面值的调用（x.a.Term()）不是消费者访问器
// 的那一句 return，以及写出别的门面类型名的地方（变量、参数、转换、断言、类型 switch 的分支、复合字面量）。
// 这些都是绕过消费者接口的路：拿着具体门面就能调它的全部方法。
func ForeignHandles(p *Program) []string {
	var out []string
	eachModuleCode(p, func(pk *Package, n ast.Node, fd *ast.FuncDecl, m *AppModule) {
		var allowed *ast.CallExpr
		if fd != nil {
			allowed, _ = depsAccessor(pk, fd, m)
		}
		check := func(n ast.Node) bool {
			e, ok := n.(ast.Expr)
			if !ok {
				return true
			}
			tv, ok := pk.Info.Types[e]
			if !ok {
				return true
			}
			to := facadeModule(tv.Type)
			if to == nil || to == m {
				return true
			}
			switch {
			case tv.IsType():
				out = append(out, p.Fset.Position(e.Pos()).String()+" "+m.Name+" names "+to.Facade)
				return false
			case !tv.IsValue():
				return true
			}
			if call, ok := e.(*ast.CallExpr); ok && call != allowed {
				out = append(out, p.Fset.Position(e.Pos()).String()+" "+m.Name+" takes "+to.Facade)
			}
			return true
		}
		ast.Inspect(n, check)
	})
	sort.Strings(out)
	return out
}

func debugList(name string, out []string) int {
	if os.Getenv("ARCH_DEBUG") != "" {
		for _, s := range out {
			fmt.Println(name+":", s)
		}
	}
	return len(out)
}

func consumerSizes(p *Program) int { return debugList("consumer iface size", BadConsumerSizes(p)) }
func misplacedIfaces(p *Program) int {
	return debugList("misplaced consumer iface", MisplacedConsumers(p))
}
func foreignHandles(p *Program) int { return debugList("foreign handle", ForeignHandles(p)) }

func foreignCalls(p *Program) int {
	out := ForeignCalls(p)
	if os.Getenv("ARCH_DEBUG") != "" {
		for _, s := range out {
			fmt.Println("foreign call:", s)
		}
	}
	return len(out)
}
