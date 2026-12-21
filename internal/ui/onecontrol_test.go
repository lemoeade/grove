package ui

import (
	"go/ast"
	"go/token"
	"path/filepath"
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
	"Spinner":       {"widgets.go", "spinner / spinnerIn / loading"},
	"AddToast":      {"saying.go", "应用里的 a.Say / SayNot / SayFailed"},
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
	for _, name := range []string{"TextInput", "TextArea", "SearchField", "SelectNamed", "Spinner", "AddToast"} {
		if !seen[name] {
			t.Errorf("没扫到 %s 里的 wui.%s：名单该跟着改了", ownedControls[name].file, name)
		}
	}
}
