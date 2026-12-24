package ui

import (
	"fmt"
	"go/ast"
	"go/token"
	"image/color"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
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

// TestLanguageMenu：状态栏的语言菜单里当前的打着勾在最上面，手动选过的跟着"按文件名自动识别"，下面不再写一遍当前的。
func TestLanguageMenu(t *testing.T) {
	repo := testutil.NewRepo(t, "lang")
	repo.Write("main.go", "package main\n")
	repo.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), t.TempDir())
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "main.go", true)
	wait("main.go 读好", func() bool { return uitest.Ready(d) })
	for _, step := range []struct {
		lang, pick string
		top        []string
	}{
		{"Go", "Java", []string{"Go", "-", "纯文本"}},
		{"Java", "纯文本", []string{"Java", "按文件名自动识别", "-", "纯文本"}},
		{"纯文本", "按文件名自动识别", []string{"纯文本", "按文件名自动识别", "-"}},
		{"Go", "", []string{"Go", "-", "纯文本"}},
	} {
		mustClick(t, tt, "语言 "+step.lang)
		m := popMenus(t, tt)[0]
		if len(m.Names) < 10 || !slices.Equal(m.Names[:len(step.top)], step.top) {
			t.Fatalf("%s：菜单开头是 %q，应为 %q", step.lang, m.Names[:min(5, len(m.Names))], step.top)
		}
		on := 0
		for i, it := range m.Items {
			if it.Checked {
				on++
			}
			if i > 0 && it.Name == step.lang {
				t.Errorf("%s 在下面又写了一遍", step.lang)
			}
		}
		if on != 1 || !m.Items[0].Checked {
			t.Errorf("%s：打勾的有 %d 个，最上面那个 %v", step.lang, on, m.Items[0].Checked)
		}
		if step.pick == "" {
			closeMenu(t, tt)
			continue
		}
		if err := tt.ChooseMenuItem(step.pick); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
}

// TestMenuLook：画在窗口里的菜单（右键的、按钮上的，和它们的子菜单）用浮层的底、边和阴影（floats.go），深浅色都是。
func TestMenuLook(t *testing.T) {
	alpha, beta, gamma, _ := testutil.ThreeRepos(t)
	k := newTreeKit(t, alpha.Root, beta.Root, gamma.Root)
	tt, a := k.tt, k.a
	const scale = 2
	tt.SetScale(scale)
	d := a.Ed().OpenFile(k.repo("alpha"), "alpha.txt", true)
	k.wait("读好", func() bool { return uitest.Ready(d) })
	a.Ed().ShowSidebar(workspace.ModeGit)
	tt.Frame()
	tt.Frame()
	look := func(name string, th *wui.Theme, want int) {
		t.Helper()
		ms, img := popMenus(t, tt), tt.Image()
		if len(ms) != want {
			t.Fatalf("%s：该开 %d 层菜单，开了 %d 层", name, want, len(ms))
		}
		for i, m := range ms {
			b, row := m.Panel.UnclippedBounds, m.Items[len(m.Items)-1].UnclippedBounds
			at := func(x float32) color.RGBA { return img.RGBAAt(int(x*scale), int((row.Y+row.H/2)*scale)) }
			if got, bg := at(b.X+3), rgba(overlayBg(th)); !nearRGBA(got, bg) {
				t.Errorf("%s 第 %d 层的底是 %v，应为 %v", name, i+1, got, bg)
			}
			if got, line := at(b.X+0.25), rgba(floatLine(th)); !nearRGBA(got, line) {
				t.Errorf("%s 第 %d 层的边是 %v，应为 %v", name, i+1, got, line)
			}
		}
		closeMenu(t, tt)
		// 阴影：面板下边外面一点，开着时比关了以后暗。深色时 mygo 自己的那层淡，只暗一成
		b := ms[0].Panel.UnclippedBounds
		x, y := int((b.X+b.W/2)*scale), int((b.Y+b.H+3)*scale)
		if on, off := img.RGBAAt(x, y), tt.Image().RGBAAt(x, y); th.Dark && float32(on.R) > 0.82*float32(off.R) {
			t.Errorf("%s 底下的阴影太淡：开着 %v，关了 %v", name, on, off)
		}
	}
	for _, th := range []*wui.Theme{wui.DarkTheme(), wui.LightTheme()} {
		tt.SetDark(th.Dark)
		tt.Frame()
		if err := rightClickRow(tt, "alpha（仓库）"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		for _, it := range popMenus(t, tt)[0].Items {
			if it.Name == "分支" {
				tt.MoveTo(it.UnclippedBounds.Center())
			}
		}
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		look(fmt.Sprintf("右键菜单（深色 %v）", th.Dark), th, 2)
		mustClick(t, tt, "切换 alpha 的分支")
		look(fmt.Sprintf("按钮的菜单（深色 %v）", th.Dark), th, 1)
	}
}
