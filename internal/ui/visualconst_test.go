package ui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// uiPackages 是界面的几个包（相对 internal/ui）：扫源码的测试（图标、按钮、字号圆角这些常量）都扫它们。
// 界面再分出子包时加在这里。
var uiPackages = []string{".", "../uikit"}

// uiSources 是 uiPackages 里的非测试源码。
func uiSources(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, dir := range uiPackages {
		paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(paths) == 0 {
			t.Fatalf("%s 里没有源码：%v", dir, err)
		}
		for _, p := range paths {
			if !strings.HasSuffix(p, "_test.go") {
				out = append(out, p)
			}
		}
	}
	return out
}

// scanUI 解析界面各包的非测试源码，每个调用表达式交给 fn。
func scanUI(t *testing.T, fn func(fset *token.FileSet, f *ast.File, call *ast.CallExpr)) {
	t.Helper()
	fset := token.NewFileSet()
	for _, path := range uiSources(t) {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok {
				fn(fset, f, call)
			}
			return true
		})
	}
}

// sizedButtons 是把按钮热区当参数往下传的函数：调用时在第几个参数（从 0 数）、一共几个参数。
var sizedButtons = map[string]struct {
	arg, nargs int
}{
	"squareButton":   {3, 7}, // squareButton(ic, label, tip, size, iconSize, disabled, fn)
	"iconActionSize": {0, 7}, // iconActionSize(size, ic, label, tip, why, fg, fn)
}

// buttonTiers 是 widgets.go 里按钮热区的几档。
var buttonTiers = map[string]bool{
	"toolSize": true, "midToolSize": true, "smallToolSize": true,
	"rowToolSize": true, "closeSize": true, "tinyToolSize": true,
}

// TestButtonSizes 扫源码：squareButton / iconActionSize 的热区、ButtonBase / ToggleBase 上见方的 Width、Height 只能是 widgets.go 的几档常量，
// 不写数字（commitBtnH 这种按旁边的东西算出来的不管，只要不是数字字面量）。
func TestButtonSizes(t *testing.T) {
	if toolSize != 28 || rowToolSize != 20 {
		t.Errorf("toolSize / rowToolSize 是 28 / 20，现在 %v / %v", toolSize, rowToolSize)
	}
	n := 0
	scanUI(t, func(fset *token.FileSet, f *ast.File, call *ast.CallExpr) {
		var args []ast.Expr
		switch fn := call.Fun.(type) {
		case *ast.Ident:
			s, ok := sizedButtons[fn.Name]
			if !ok || len(call.Args) != s.nargs {
				return
			}
			if _, lit := call.Args[s.arg].(*ast.BasicLit); !lit {
				for name := range sizedButtons {
					if inFunc(f, call, name) {
						return // 那个函数自己的参数
					}
				}
			}
			args = []ast.Expr{call.Args[s.arg]}
		case *ast.SelectorExpr:
			if fn.Sel.Name != "Style" || !chainFrom(fn.X, "ButtonBase", "ToggleBase") {
				return
			}
			w, h := attrArgs(call, "Width"), attrArgs(call, "Height")
			if len(w) != 1 || len(h) != 1 || exprString(w[0]) != exprString(h[0]) { // 只管见方的
				return
			}
			args = w
		default:
			return
		}
		n++
		for _, arg := range args {
			if _, lit := arg.(*ast.BasicLit); lit {
				t.Errorf("%s：按钮热区写了数字 %s，用 widgets.go 的常量（toolSize / rowToolSize / …）",
					fset.Position(arg.Pos()), exprString(arg))
				continue
			}
			if _, isCall := call.Fun.(*ast.Ident); isCall {
				if id, ok := arg.(*ast.Ident); !ok || !buttonTiers[id.Name] {
					t.Errorf("%s：按钮热区 %s 不是 widgets.go 的几档之一", fset.Position(arg.Pos()), exprString(arg))
				}
			}
		}
	})
	if n < 20 {
		t.Errorf("只扫到 %d 处按钮热区，扫漏了？", n)
	}
}

// TestVisualConsts 扫源码：字号、圆角只取 widgets.go 里的几档，不写数字（圆角可以写 0，方的）。
func TestVisualConsts(t *testing.T) {
	if fonts := [...]float32{capFont, noteFont, bodyFont, titleFont, headFont}; fonts != [...]float32{11, 12, 13, 14, 20} {
		t.Errorf("字号的几档变了：%v。改外观的话把这个测试和 docs/architecture/look.md 一起改", fonts)
	}
	if radii := [...]float32{0, tinyRadius, ctlRadius, cardRadius, dlgRadius}; !slices.IsSorted(radii[:]) || cardRadius-ctlRadius != 2 {
		t.Errorf("圆角的几档要一档比一档大，分段控件内缩 2、外面正好大一档：%v", radii)
	}
	n := 0
	scanUI(t, func(fset *token.FileSet, _ *ast.File, call *ast.CallExpr) {
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "FontSize" && sel.Sel.Name != "Radius" {
			return
		}
		n++
		for _, arg := range call.Args {
			if lit, ok := arg.(*ast.BasicLit); ok && (sel.Sel.Name == "FontSize" || lit.Value != "0") {
				t.Errorf("%s：%s(%s) 写了数字，用 widgets.go 的几档", fset.Position(lit.Pos()), sel.Sel.Name, lit.Value)
			}
		}
	})
	if n < 300 {
		t.Errorf("只扫到 %d 处字号、圆角，扫漏了？", n)
	}
}

// spaceSteps 是间距的几档：内外边距、行列之间的空只取这些（负的同样）；要别的数（按墨迹对齐的一两个点、按窗口算的留白）先在
// 用的文件里起个名字、写明为什么。
var spaceSteps = map[string]bool{"0": true, "2": true, "4": true, "6": true, "8": true, "12": true, "16": true, "24": true}

// TestSpaceSteps 扫源码：间距写的数字都在 spaceSteps 里；字重只有 400 / 500 / 600；一行、一条面板头的高（20 到 50）
// 不写数字，用 widgets.go、look.go 的常量（barHeight 38、headerHeight 32、stripHeight 28、sideHeadH 26、treeRowH 22）。
func TestSpaceSteps(t *testing.T) {
	if rows := [...]float32{barHeight, headerHeight, stripHeight, sideHeadH, treeRowH}; rows != [...]float32{38, 32, 28, 26, 22} || histRowH != treeRowH {
		t.Errorf("高度的几档变了：%v。改外观的话把这个测试和 docs/architecture/look.md 一起改", rows)
	}
	spaces, weights := 0, 0
	scanUI(t, func(fset *token.FileSet, _ *ast.File, call *ast.CallExpr) {
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return
		}
		if x, ok := sel.X.(*ast.Ident); !ok || x.Name != "s" && x.Name != "style" {
			return
		}
		name := sel.Sel.Name
		for _, arg := range call.Args {
			if neg, ok := arg.(*ast.UnaryExpr); ok && neg.Op == token.SUB {
				arg = neg.X
			}
			lit, ok := arg.(*ast.BasicLit)
			if !ok {
				continue
			}
			at := fset.Position(lit.Pos())
			switch {
			case strings.HasPrefix(name, "Padding"), strings.HasPrefix(name, "Margin"), strings.HasSuffix(name, "Gap"):
				if spaces++; !spaceSteps[lit.Value] {
					t.Errorf("%s：%s(… %s …) 不在间距的几档里（2 4 6 8 12 16 24）", at, name, lit.Value)
				}
			case name == "FontWeight":
				if weights++; lit.Value != "400" && lit.Value != "500" && lit.Value != "600" {
					t.Errorf("%s：字重 %s，只用 400 / 500 / 600", at, lit.Value)
				}
			case name == "Height", name == "MinHeight":
				if v, err := strconv.ParseFloat(lit.Value, 32); err == nil && v >= 20 && v <= 50 {
					t.Errorf("%s：%s(%s) 写了数字，行高、面板头的高用 widgets.go 的常量", at, name, lit.Value)
				}
			}
		}
	})
	if spaces < 300 || weights < 50 {
		t.Errorf("只扫到 %d 处间距、%d 处字重，扫漏了？", spaces, weights)
	}
}

// TestColorsAreSet 扫源码：颜色用 style.RGB / RGBA / Hex 造，不写 style.Color{R: …}。mygo 的 Color 另外记着"设置过没有"，
// 字面量造出来的当没设置，底色、字色悄悄不画；空的 style.Color{} 就是没设置，可以写。
func TestColorsAreSet(t *testing.T) {
	var paths []string
	for _, dir := range []string{"..", "../../cmd"} {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && strings.HasSuffix(p, ".go") {
				paths = append(paths, p)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	fset := token.NewFileSet()
	for _, path := range paths {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok || len(lit.Elts) == 0 {
				return true
			}
			sel, ok := lit.Type.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Color" {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "style" {
				t.Errorf("%s：style.Color{…} 当没设置，用 style.RGB / RGBA / Hex", fset.Position(lit.Pos()))
			}
			return true
		})
	}
}
