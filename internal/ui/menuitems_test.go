package ui

import (
	"go/ast"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/uitest"
)

// menuNames 是命令在菜单里的名字（去掉"…"和括号里的说明）→ 命令 id。
func menuNames() map[string]string {
	names := map[string]string{}
	for s, id := range uitest.CommandNames() {
		names[plainName(s)] = id
	}
	return names
}

func plainName(s string) string {
	s, _, _ = strings.Cut(strings.TrimSuffix(s, "…"), "（")
	return s
}

// ownNames 是和某条命令同名、说的却是另一件事的菜单项：文件 → 名字。
var ownNames = map[string][]string{
	"gedfile.go":   {"剪切", "复制", "粘贴", "全选", "跳到定义"}, // 编辑器里的文字；键是编辑器自己的（edKey）
	"gedview.go":   {"剪切", "复制", "粘贴", "全选"},
	"localhist.go": {"打开"},                                  // 一份本地历史
	"search.go":    {"打开"},                                  // 一处结果、一个结果文件，⏎ 在那里是别的
	"menus.go":     {"打开文件", "查看 diff（HEAD ↔ 工作区）", "弹出贮藏"}, // 点中的那个文件、那条贮藏；命令是挑一个
	"worktrees.go": {"打开文件"},
	"merge.go":     {"两个都要（他们的在前）"},
}

// TestMenuItemsFromCommands：右键菜单和按钮菜单里和命令同名的项用 cmdItem 加，名字、键、红不红都是命令的；另写一份就报。
func TestMenuItemsFromCommands(t *testing.T) {
	names := menuNames()
	scanUI(t, func(fset *token.FileSet, _ *ast.File, call *ast.CallExpr) {
		label := itemLabel(call)
		if label == "" || slices.Contains(ownNames[filepath.Base(fset.Position(call.Pos()).Filename)], label) {
			return
		}
		if id, ok := names[plainName(label)]; ok {
			t.Errorf("%s：菜单项 %q 是命令 %s：用 cmdItem / cmdItemAs（gmenu.go），名字、键、红不红从命令来", fset.Position(call.Pos()), label, id)
		}
	})
}

// itemLabel 是加菜单项的调用（m.Item(i18n.T("…"))、whyItem(m, i18n.T("…"), …)）里写着的中文名字，别的调用为空。
func itemLabel(call *ast.CallExpr) string {
	var arg ast.Expr
	switch f := call.Fun.(type) {
	case *ast.SelectorExpr:
		if f.Sel.Name == "Item" && len(call.Args) == 1 {
			arg = call.Args[0]
		}
	case *ast.Ident:
		if f.Name == "whyItem" && len(call.Args) == 3 {
			arg = call.Args[1]
		}
	}
	tr, ok := arg.(*ast.CallExpr)
	if !ok || len(tr.Args) != 1 {
		return ""
	}
	if f, ok := tr.Fun.(*ast.SelectorExpr); !ok || f.Sel.Name != "T" {
		return ""
	}
	lit, ok := tr.Args[0].(*ast.BasicLit)
	if !ok {
		return ""
	}
	s, _ := strconv.Unquote(lit.Value)
	return s
}

// redActs 是总用红框问的动作（app 的 AskDanger，界面层自己画的 refDialog、removeWorktreeDlg）：只有它们的菜单项是红的。
// 丢弃一块、选中的行在能改的 Diff 里不问（能撤销），照样丢内容，也算。
var redActs = []string{
	"AbortOngoing", "ClearLocal", "DeleteBranch", "DeleteLocal", "DeleteRemote", "DeleteRemoteBranch", "DiscardAll", "DiscardChanges",
	"DiscardHunk", "DiscardLines", "discardHunk", "discardLines", "DropFile", "OpenDeleteTag", "PushForce", "RemoveWorktree", "SkipOngoing", "StashDrop",
}

// TestMenuRed：菜单项红，当且仅当它做的事总用红框问（丢内容、改远程、改历史）。
// 子菜单整个是红的（"删除分支"），里面一项项的名字照常的颜色；只列名字的函数（deleteBranchItems）归叫它的子菜单。
func TestMenuRed(t *testing.T) {
	seen := map[string]bool{}
	scanUI(t, func(fset *token.FileSet, f *ast.File, call *ast.CallExpr) {
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Do" || len(call.Args) != 1 {
			return
		}
		red, item := false, false
		for x := sel.X; x != nil; { // 从 .Do 往前：….Danger()、cmdItem(m, "id", …)、m.Item(…)
			c, ok := x.(*ast.CallExpr)
			if !ok {
				break
			}
			x = nil
			switch fn := c.Fun.(type) {
			case *ast.SelectorExpr:
				red, item = red || fn.Sel.Name == "Danger", item || fn.Sel.Name == "Item"
				x = fn.X
			case *ast.Ident:
				if strings.HasPrefix(fn.Name, "cmdItem") && len(c.Args) > 1 {
					item = true
					if lit, ok := c.Args[1].(*ast.BasicLit); ok {
						id, _ := strconv.Unquote(lit.Value)
						red = red || app.IsDanger(id)
					}
				}
				item = item || fn.Name == "whyItem"
			}
		}
		if !item || redAround(f, call) {
			return
		}
		act := ""
		ast.Inspect(call.Args[0], func(x ast.Node) bool {
			if id, ok := x.(*ast.Ident); ok && slices.Contains(redActs, id.Name) {
				act = id.Name
			}
			return true
		})
		if act != "" {
			seen[act] = true
		}
		if red != (act != "") {
			t.Errorf("%s：菜单项红是 %v，做的事总用红框问是 %v（%s）", fset.Position(call.Pos()), red, act != "", act)
		}
	})
	if len(seen) < 8 {
		t.Errorf("只认出 %v，源码读错了？", seen)
	}
}

// redAround 是 call 在一个红的子菜单里，或者在只列名字的 deleteBranchItems 里。
func redAround(f *ast.File, call *ast.CallExpr) bool {
	in := func(n ast.Node) bool { return n.Pos() <= call.Pos() && call.End() <= n.End() }
	found := false
	ast.Inspect(f, func(x ast.Node) bool {
		switch x := x.(type) {
		case *ast.FuncDecl:
			found = found || x.Name.Name == "deleteBranchItems" && in(x)
		case *ast.CallExpr:
			s, ok := x.Fun.(*ast.SelectorExpr)
			if !ok || s.Sel.Name != "Danger" {
				return true
			}
			for c, ok := s.X.(*ast.CallExpr); ok; {
				fs, isSel := c.Fun.(*ast.SelectorExpr)
				if !isSel {
					break
				}
				if fs.Sel.Name == "Submenu" {
					found = found || in(c)
					break
				}
				c, ok = fs.X.(*ast.CallExpr)
			}
		}
		return true
	})
	return found
}
