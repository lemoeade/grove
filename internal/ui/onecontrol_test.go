package ui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"testing"
)

// ownedControls 是只在一个文件里直接用的 mygo 部件：别处要用那个文件里包好的，样子、高、⏎ 的规矩才只有一份。
var ownedControls = map[string]struct{ file, use string }{
	"Button":        {"controls.go", "pushButton / dlgButton / bannerButton"},
	"PrimaryButton": {"controls.go", "pushButton(…, btnPrimary)"},
	"TextInput":     {"controls.go", "textField，行里改名是 rowField"},
	"TextArea":      {"controls.go", "textArea"},
	"SearchField":   {"controls.go", "searchBox"},
	"Select":        {"controls.go", "selectBox"},
	"SelectNamed":   {"controls.go", "selectBox"},
	"SelectBase":    {"controls.go", "selectBox"},
	"Checkbox":      {"controls.go", "checkBox"},
	"CheckboxBase":  {"controls.go", "checkBox"},
	"Switch":        {"controls.go", "switchBox"},
	"SwitchBase":    {"controls.go", "switchBox"},
	"Spinner":       {"widgets.go", "spinner / spinnerIn / loading"},
	"AddToast":      {"saying.go", "应用里的 a.Say / SayNot / SayFailed"},
}

// ownedLooks 是只许在这几个文件里用的样子：阴影在 floats.go（accent.go 的 innerRing 是画在里面的一圈线，也是用阴影画的），
// 主按钮的四种颜色在 controls.go，提交按钮拆成两半，自己拼（commitbox.go）。
var ownedLooks = map[string]struct {
	files []string
	use   string
}{
	"BoxShadow":   {[]string{"floats.go", "accent.go"}, "floatLook / shadowLow / shadowRaised"},
	"primaryFace": {[]string{"accent.go", "controls.go", "commitbox.go"}, "pushButton(…, btnPrimary)"},
	"floatSpecs":  {[]string{"floats.go"}, "floatLook"},
}

// TestOwnedLooks 扫源码：ownedLooks 里的名字只出现在它们的文件里，浮层、主按钮的样子才只有一份。
func TestOwnedLooks(t *testing.T) {
	seen := map[string]bool{}
	fset := token.NewFileSet()
	for _, path := range uiSources(t) {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			own, ok := ownedLooks[id.Name]
			if !ok {
				return true
			}
			if seen[id.Name] = true; !slices.Contains(own.files, filepath.Base(path)) {
				t.Errorf("%s：直接用了 %s；用 %s", fset.Position(id.Pos()), id.Name, own.use)
			}
			return true
		})
	}
	for name := range ownedLooks {
		if !seen[name] {
			t.Errorf("没扫到 %s：名单该跟着改了", name)
		}
	}
}

// TestOneControl 扫界面各包的源码：按钮、输入框、下拉、转圈、toast 只从包好的那一个出来。
func TestOneControl(t *testing.T) {
	seen := map[string]bool{}
	scanUI(t, func(fset *token.FileSet, _ *ast.File, call *ast.CallExpr) {
		fn, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return
		}
		own, ok := ownedControls[fn.Sel.Name]
		if !ok {
			return
		}
		if x, ok := fn.X.(*ast.Ident); fn.Sel.Name != "AddToast" && (!ok || x.Name != "wui") {
			return
		}
		at := fset.Position(call.Pos())
		if filepath.Base(at.Filename) != own.file {
			t.Errorf("%s：直接用了 wui.%s；用 %s（%s）", at, fn.Sel.Name, own.use, own.file)
			return
		}
		seen[fn.Sel.Name] = true
	})
	for _, name := range []string{"TextInput", "TextArea", "SearchField", "SelectBase", "CheckboxBase", "SwitchBase", "Spinner", "AddToast"} {
		if !seen[name] {
			t.Errorf("没扫到 %s 里的 wui.%s：名单该跟着改了", ownedControls[name].file, name)
		}
	}
}
