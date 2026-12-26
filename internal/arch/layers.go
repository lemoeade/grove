package arch

import (
	"fmt"
	"go/ast"
	"go/types"
	"slices"
	"sort"
	"strings"
)

// 这个文件是分层表：每个包归哪一层、一层能认哪几层、谁能用 mygo 的什么。它是唯一的出处——
// LayerViolations 照它查 import 和类型，docs/architecture.md 里的那张表由它生成（TestLayerDoc -update）。
// 新包不登记进来测试就不过：放哪一层是加包时要做的决定，不是事后看 import 图猜的。

// Layer 是一层。
type Layer struct {
	Name string
	Doc  string   // 一句话（英文，写进文档的表里）
	Pkgs []string // 这一层的包（短名）
	May  []string // 能认的层；同一层里的包互相可以认（要分开的写在 Apart 里）
	// Widgets 说这一层能不能造部件（mygo ui 的 Element、Context）。不能造的层里，一个包能 import 哪些 mygo 包
	// 要在 Mygo 里逐个列出来，而且只当数据类型用（键、位图、字体、剪贴板的数据）。
	Widgets bool
}

// Layers 是全部的层，从下往上。
var Layers = []Layer{
	{Name: "leaf", Doc: "Small seams and pure helpers that know nothing of Grove's domain: the standard library, each other and (where listed) a mygo data type.",
		Pkgs: []string{"internal/appicon", "internal/core", "internal/crash", "internal/css", "internal/emoji", "internal/fonts", "internal/fuzzy",
			"internal/globs", "internal/graph", "internal/highlight", "internal/i18n", "internal/keys", "internal/langserver", "internal/linediff",
			"internal/peer", "internal/procs", "internal/safefile", "internal/shellrun", "internal/text", "internal/textenc", "internal/version",
			"internal/words"}},
	{Name: "logic", Doc: "Domain logic: Git, files, documents, search, language servers, terminals in the background, settings and state. No widgets, no window.",
		Pkgs: []string{"internal/askpass", "internal/backup", "internal/cli", "internal/docs", "internal/editorconfig", "internal/files", "internal/git", "internal/history", "internal/lsp", "internal/mdprep",
			"internal/outline", "internal/render", "internal/repo", "internal/search", "internal/snippets", "internal/tasks", "internal/termd",
			"internal/watch", "internal/workspace"},
		May: []string{"leaf"}},
	{Name: "widget", Doc: "Grove's own widgets on mygo's public API (editor / diff, Markdown preview, small interaction helpers). They take plain data and know nothing of app state.",
		Pkgs: []string{"internal/ged", "internal/gmd", "internal/uikit"},
		May:  []string{"leaf"}, Widgets: true},
	{Name: "app", Doc: "The state machine of one window: state, commands and module facades. Builds no widgets and draws nothing.",
		Pkgs: []string{"internal/app", "internal/app/langclient", "internal/app/problems"},
		May:  []string{"leaf", "logic"}},
	{Name: "ui", Doc: "Views: built once, they read app state on every beat and change it only through commands and facade methods.",
		Pkgs: []string{"internal/ui"},
		May:  []string{"leaf", "logic", "widget", "app"}, Widgets: true},
	{Name: "main", Doc: "The entry point: single instance, subcommands, windows, updates.",
		Pkgs: []string{"cmd/workbench"},
		May:  []string{"leaf", "logic", "app", "ui"}, Widgets: true},
	{Name: "test", Doc: "Test helpers and tools. Only tests import them.",
		Pkgs: []string{"internal/arch", "internal/lsp/lsptest", "internal/testutil", "internal/uitest", "tools/measure", "tools/release"},
		May:  []string{"leaf", "logic", "widget", "app", "ui", "test"}, Widgets: true},
}

const mygoPath = "github.com/egoist/mygo"

// Mygo 是不能造部件的层（leaf、logic、app）里，一个包能 import 的 mygo 包（去掉 github.com/egoist/mygo/ 的路径，
// "" 是 mygo 自己）。没列的包一个 mygo 包都不能 import。
var Mygo = map[string][]string{
	"internal/text":    {"ui", "ui/editor"},                                 // 缓冲区、选区、语言：编辑器数据类型的唯一入口
	"internal/keys":    {"ui"},                                              // 键和修饰键
	"internal/fonts":   {"", "ui"},                                          // 注册随包带的字体
	"internal/render":  {"", "protocol", "ui"},                              // 位图、SVG，和画图用的那个看不见的 WebView
	"internal/watch":   {""},                                                // 文件监听
	"internal/termd":   {"", "plugins/terminal"},                            // 后台进程里的终端
	"internal/outline": {"ui/markdown/parser"},                              // Markdown 的标题
	"internal/mdprep":  {"ui/markdown/parser"},                              // Markdown 源码预处理
	"internal/app":     {"", "plugins/terminal", "style", "transfer", "ui"}, // 窗口、菜单、对话框、剪贴板；键、位图、字体
}

// Apart 是层的规则放得过、却特意分开的：左边的包不许 import 右边的（短名，或别的 module 的全路径）。
var Apart = map[string][]string{
	"internal/search":         {"internal/docs"},         // 两边都要的编码识别在 textenc
	"internal/workspace":      {"internal/lsp"},          // 两边都要的语言服务器名单在 langserver
	"internal/app/problems":   {"internal/app"},          // 拆出来的模块经过自己的 Host，不认 app
	"internal/app/langclient": {"internal/app"},          //
	"internal/ui":             {mygoPath + "/ui/editor"}, // 编辑器数据类型经过 internal/text，部件是 ged
}

// LayerOf 是包 pkg（短名）所在的层，没登记的是 nil。
func LayerOf(pkg string) *Layer {
	for i := range Layers {
		if slices.Contains(Layers[i].Pkgs, pkg) {
			return &Layers[i]
		}
	}
	return nil
}

// LayerViolations 列出违反分层表的地方（排好序）：没登记或登记了两次的包、认了不该认的层、Apart 里分开的、
// 没列出来的 mygo 包、不该造部件的层里造了部件。
func LayerViolations(p *Program) []string {
	var out []string
	seen := map[string]string{}
	for _, l := range Layers {
		for _, pkg := range l.Pkgs {
			if prev, ok := seen[pkg]; ok {
				out = append(out, fmt.Sprintf("%s 登记了两次（%s、%s）", pkg, prev, l.Name))
			}
			seen[pkg] = l.Name
			if _, ok := p.Imports[pkg]; !ok {
				out = append(out, fmt.Sprintf("%s 登记在 %s 层，可没有这个包了", pkg, l.Name))
			}
		}
	}
	for pkg, imps := range p.Imports {
		l := LayerOf(pkg)
		if l == nil {
			out = append(out, fmt.Sprintf("%s 没登记在哪一层：加进 internal/arch/layers.go 的 Layers", pkg))
			continue
		}
		for _, imp := range imps {
			switch {
			case slices.Contains(Apart[pkg], Short(imp)) || slices.Contains(Apart[pkg], imp):
				out = append(out, fmt.Sprintf("%s → %s：特意分开的（Apart）", pkg, Short(imp)))
			case strings.HasPrefix(imp, Module+"/"):
				to := LayerOf(Short(imp))
				if to != nil && to.Name != l.Name && !slices.Contains(l.May, to.Name) {
					out = append(out, fmt.Sprintf("%s（%s 层）→ %s（%s 层）", pkg, l.Name, Short(imp), to.Name))
				}
			case imp == mygoPath || strings.HasPrefix(imp, mygoPath+"/"):
				if sub := strings.TrimPrefix(strings.TrimPrefix(imp, mygoPath), "/"); !l.Widgets && !slices.Contains(Mygo[pkg], sub) {
					out = append(out, fmt.Sprintf("%s（%s 层）→ mygo %q：没列在 Mygo 里", pkg, l.Name, sub))
				}
			}
		}
		if !l.Widgets && slices.Contains(imps, mygoUI) {
			out = append(out, widgetUses(p, pkg)...)
		}
	}
	sort.Strings(out)
	return out
}

// widgetUses 列出 pkg（不该造部件的包）里用到 mygo ui 部件的地方：Element、各种 XxxElement、Context 这几个类型，
// 和返回它们的函数。键、位图、字体、Set、Menu 这些数据类型不算。
func widgetUses(p *Program, pkg string) []string {
	pk := p.Pkgs[pkg]
	if pk == nil {
		return []string{fmt.Sprintf("%s import 了 mygo ui，可没有类型信息：加进 Checked", pkg)}
	}
	widget := func(t types.Type) bool {
		if pt, ok := t.(*types.Pointer); ok {
			t = pt.Elem()
		}
		n, ok := types.Unalias(t).(*types.Named)
		if !ok || n.Obj().Pkg() == nil || n.Obj().Pkg().Path() != mygoUI {
			return false
		}
		name := n.Obj().Name()
		return name == "Context" || strings.HasSuffix(name, "Element")
	}
	var out []string
	for _, f := range pk.Files {
		if pk.IsTest(f) {
			continue
		}
		ast.Inspect(f, func(x ast.Node) bool {
			id, ok := x.(*ast.Ident)
			if !ok {
				return true
			}
			o := pk.Info.Uses[id]
			if o == nil || o.Pkg() == nil || o.Pkg().Path() != mygoUI {
				return true
			}
			bad := false
			switch o := o.(type) {
			case *types.TypeName:
				bad = widget(o.Type())
			case *types.Func:
				if sig, ok := o.Type().(*types.Signature); ok {
					for i := 0; i < sig.Results().Len(); i++ {
						bad = bad || widget(sig.Results().At(i).Type())
					}
				}
			}
			if bad {
				pos := p.Fset.Position(id.Pos())
				out = append(out, fmt.Sprintf("%s 造了部件：%s:%d 用了 mygo ui 的 %s", pkg, pos.Filename[strings.LastIndex(pos.Filename, "/")+1:], pos.Line, o.Name()))
			}
			return true
		})
	}
	return out
}

func layerViolations(p *Program) int { return len(LayerViolations(p)) }

// LayerDoc 是 docs/architecture.md 里由分层表生成的那一段（两张表）。
func LayerDoc() string {
	short := func(pkgs []string) string {
		names := make([]string, len(pkgs))
		for i, p := range pkgs {
			names[i] = "`" + strings.TrimPrefix(p, "internal/") + "`"
		}
		return strings.Join(names, ", ")
	}
	var b strings.Builder
	b.WriteString("| Layer | Packages | May import | Builds widgets |\n|---|---|---|---|\n")
	for i := len(Layers) - 1; i >= 0; i-- {
		l := Layers[i]
		may, widgets := "—", "no"
		if len(l.May) > 0 {
			may = strings.Join(l.May, ", ")
		}
		if l.Widgets {
			widgets = "yes"
		}
		fmt.Fprintf(&b, "| **%s** | %s<br>%s | %s | %s |\n", l.Name, l.Doc, short(l.Pkgs), may, widgets)
	}
	b.WriteString("\nmygo packages that a package in a layer without widgets may import (for data types only; a package not listed imports none):\n\n| Package | mygo packages |\n|---|---|\n")
	pkgs := make([]string, 0, len(Mygo))
	for p := range Mygo {
		pkgs = append(pkgs, p)
	}
	sort.Strings(pkgs)
	for _, p := range pkgs {
		subs := make([]string, len(Mygo[p]))
		for i, s := range Mygo[p] {
			subs[i] = "`" + strings.TrimSuffix("mygo/"+s, "/") + "`"
		}
		fmt.Fprintf(&b, "| %s | %s |\n", short([]string{p}), strings.Join(subs, ", "))
	}
	b.WriteString("\nKept apart although the layers would allow it:\n\n")
	pkgs = pkgs[:0]
	for p := range Apart {
		pkgs = append(pkgs, p)
	}
	sort.Strings(pkgs)
	for _, p := range pkgs {
		tos := make([]string, len(Apart[p]))
		for i, t := range Apart[p] {
			tos[i] = "`" + strings.TrimPrefix(strings.TrimPrefix(t, "github.com/egoist/"), "internal/") + "`"
		}
		fmt.Fprintf(&b, "- %s does not import %s\n", short([]string{p}), strings.Join(tos, ", "))
	}
	return b.String()
}
