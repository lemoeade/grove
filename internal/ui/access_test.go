package ui

import (
	"fmt"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/uitest"
)

// accNode 是无障碍树（读屏看到的）里的一个元素；Parent 是它在 accessTree 里的下标，-1 为最上面的。
type accNode struct {
	Role               wui.AccessRole
	Label, Desc, Place string
	Parent             int
	States             uint64
	Press              bool // 读屏能按它
	X, Y, W, H         float64
}

// accessDisabled 是 accNode.States 里"灰着"的那一位（mygo internal/platform 的 AccessDisabled）。
const accessDisabled = 1 << 1

// accessPress 是无障碍树里元素动作（Actions）的"按"那一位（mygo internal/platform 的 ActionPress）。
const accessPress = 1 << 0

// accessTree 画一帧，返回无障碍树里的元素。
func accessTree(t *testing.T, tt *uitest.Tester) []accNode {
	t.Helper()
	tt.Frame()
	tree := tt.Tester.Access()
	out := make([]accNode, len(tree.Nodes))
	for i, n := range tree.Nodes {
		out[i] = accNode{Role: n.Role, Label: n.Label, Desc: n.Description, Place: n.Placeholder, Parent: n.Parent, States: uint64(n.States), Press: n.Actions&accessPress != 0,
			X: n.Bounds.X, Y: n.Bounds.Y, W: n.Bounds.W, H: n.Bounds.H}
	}
	return out
}

// 无障碍标签的自动检查（AGENTS 第 5 条）：画出来的每个按钮都要有读屏念得出来的名字——Label、Tooltip，或者按钮里的文字。
// 只有图标的按钮两样都没给就会念成"按钮"。mygo 1.0 的无障碍树里有每个点得到的元素，不管有没有角色，从这棵树里就查得全。

// unnamed 列出 nodes 里没有名字的控件（按钮、标签、开关、输入框，和别的点得到、里面也没有字的元素），每条带上它在哪、
// 外面几层的名字，方便找到代码。
func unnamed(nodes []accNode) []string {
	named := make([]bool, len(nodes)) // 自己或里面有名字
	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		if strings.TrimSpace(n.Label+n.Desc+n.Place) != "" {
			named[i] = true
		}
		if named[i] && n.Parent >= 0 {
			named[n.Parent] = true
		}
	}
	var bad []string
	for i, n := range nodes {
		ok := named[i]
		switch n.Role {
		case wui.RoleButton, wui.RoleToggleButton, wui.RoleCheckBox, wui.RoleSwitch, wui.RoleTab, wui.RoleTextField, wui.RoleComboBox, wui.RoleSlider:
			ok = strings.TrimSpace(n.Label+n.Desc+n.Place) != ""
		default:
			ok = ok || !n.Press
		}
		if ok {
			continue
		}
		var path []string
		for p := n.Parent; p >= 0 && len(path) < 3; p = nodes[p].Parent {
			if l := nodes[p].Label; l != "" {
				path = append(path, l)
			}
		}
		bad = append(bad, fmt.Sprintf("角色 %d @(%.0f,%.0f %.0f×%.0f) 在 %q 里", n.Role, n.X, n.Y, n.W, n.H, path))
	}
	return bad
}

// accessCheck 检查 tt 当前这一帧：what 说明是哪个界面状态，出错时带上。
func accessCheck(t *testing.T, tt *uitest.Tester, what string) {
	t.Helper()
	nodes := accessTree(t, tt)
	if len(nodes) == 0 {
		t.Fatalf("%s：无障碍树是空的", what)
	}
	if bad := unnamed(nodes); len(bad) > 0 {
		t.Errorf("%s：%d 个没有名字的元素（给它 Label 或 Tooltip）：\n  %s", what, len(bad), strings.Join(bad, "\n  "))
	}
}
