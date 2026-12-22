package ui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strings"
	"testing"
)

// sizedIcons 是把图标大小当参数往下传的函数：调用时在第几个参数（从 0 数）、一共几个参数。
// 函数里 FontSize(参数) 和按它算出来的（彩色底块上的图形 size × 0.72）不查，只要不是数字；
// 调用的地方查传进去的（外框）是不是三档之一。
var sizedIcons = map[string]struct {
	arg, nargs int
}{
	"squareButton":  {4, 7},  // squareButton(ic, label, tip, size, iconSize, disabled, fn)
	"fileGlyphSize": {4, 5},  // fileGlyphSize(set, name, on, dim, size)
	"docGlyph":      {4, 5},  // docGlyph(set, term, d, on, size)
	"docMark":       {3, 5},  // docMark(term, d, on, size, file)
	"chevron":       {0, 5},  // chevron(size, open, name, color, toggle)
	"arrowBox":      {0, 3},  // arrowBox(size, open, color)
	"foldArrow":     {0, 2},  // foldArrow(size, open)
	"glyphOf":       {4, 5},  // glyphOf(t, name, on, dim, size)
	"fileGlyphOf":   {4, 5},  // fileGlyphOf(t, name, on, dim, size)
	"glyphBox":      {0, -1}, // glyphBox(g)：大小在 g 里，是 glyphOf 给的，只免查它自己
}

// TestIconSizes 扫界面各包（uiPackages）的源码：图标只有三档（iconInline / iconRow / iconTool，空态 iconEmpty），
// Icon(...).Style 里的 FontSize 不能写数字，sizedIcons 里那几个函数的图标大小也只能是这几个常量。
func TestIconSizes(t *testing.T) {
	if iconInline != 11 || iconRow != 13 || iconTool != 16 {
		t.Errorf("三档是 11 / 13 / 16，现在 %v / %v / %v", iconInline, iconRow, iconTool)
	}
	tiers := map[string]bool{"iconInline": true, "iconRow": true, "iconTool": true, "iconEmpty": true}
	fset := token.NewFileSet()
	n := 0
	for _, path := range uiSources(t) {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			var args []ast.Expr
			switch fn := call.Fun.(type) {
			case *ast.SelectorExpr: // wui.Icon(ic)....Style(style.FontSize(x), …)
				if fn.Sel.Name != "Style" || !chainFrom(fn.X, "Icon") {
					return true
				}
				args = attrArgs(call, "FontSize")
			case *ast.Ident:
				s, ok := sizedIcons[fn.Name]
				if !ok || len(call.Args) != s.nargs {
					return true
				}
				args = []ast.Expr{call.Args[s.arg]}
			default:
				return true
			}
			for _, arg := range args {
				if _, lit := arg.(*ast.BasicLit); !lit {
					for name := range sizedIcons {
						if inFunc(f, call, name) {
							return true // 那个函数自己的参数或按它算出来的，调用的地方另外查
						}
					}
				}
				n++
				if id, ok := arg.(*ast.Ident); !ok || !tiers[id.Name] {
					t.Errorf("%s：图标大小 %s 不是三档之一（iconInline / iconRow / iconTool，空态 iconEmpty）",
						fset.Position(arg.Pos()), exprString(arg))
				}
			}
			return true
		})
	}
	if n < 40 {
		t.Errorf("只扫到 %d 处图标大小，扫漏了？", n)
	}
}

// chainFrom 报 e 这条链是不是从 wui 的这几个函数之一开始的（wui.Icon(...).Style(...) 从 "Icon" 开始）。
func chainFrom(e ast.Expr, names ...string) bool {
	for {
		switch x := e.(type) {
		case *ast.CallExpr:
			sel, ok := x.Fun.(*ast.SelectorExpr)
			if !ok {
				return false
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "wui" {
				return slices.Contains(names, sel.Sel.Name)
			}
			e = sel.X
		case *ast.SelectorExpr:
			e = x.X
		default:
			return false
		}
	}
}

// attrArgs 是 Style 调用 call 里样式属性 name 的参数（style.FontSize(x) 的 x），绑定函数里的也算。
func attrArgs(call *ast.CallExpr, name string) (out []ast.Expr) {
	for _, a := range call.Args {
		ast.Inspect(a, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok && len(c.Args) == 1 {
				if sel, ok := c.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == name {
					out = append(out, c.Args[0])
				}
			}
			return true
		})
	}
	return out
}

// inFunc 报 node 是不是在函数 name 里面。
func inFunc(f *ast.File, node ast.Node, name string) bool {
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Name.Name == name && fd.Pos() <= node.Pos() && node.End() <= fd.End() {
			return true
		}
	}
	return false
}

// exprString 是报错里显示的表达式：字面量原样，别的写个大概。
func exprString(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.BasicLit:
		return x.Value
	case *ast.Ident:
		return x.Name
	}
	return "（表达式）"
}

// icons/ 里每个文件都有 icon("名字") 用着：换图标时旧文件别留下，打进包里白占地方。
func TestIconFilesUsed(t *testing.T) {
	var src strings.Builder
	for _, name := range []string{"icons.go", "fileicons.go", "agents.go"} {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		src.Write(b)
	}
	files, err := iconFS.ReadDir("icons")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		name := strings.TrimSuffix(f.Name(), ".svg")
		if !strings.Contains(src.String(), `icon("`+name+`")`) {
			t.Errorf("icons/%s 没人用", f.Name())
		}
	}
}
