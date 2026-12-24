package ui

import (
	"fmt"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/uitest"
)

// accessTree 画一帧，返回读屏看到的每个元素，按读屏念的顺序（外层在前，里面的紧跟着）。
func accessTree(t *testing.T, tt *uitest.Tester) []wui.AccessInfo {
	t.Helper()
	tt.Frame()
	return tt.AccessAll()
}

// 无障碍标签的自动检查（AGENTS 第 5 条）：画出来的每个按钮都要有读屏念得出来的名字——Label、Tooltip，或者按钮里的文字。
// 只有图标的按钮两样都没给就会念成"按钮"。mygo 1.0 的无障碍树里有每个点得到的元素，不管有没有角色，从这棵树里就查得全。

// unnamed 列出 nodes 里没有名字的控件（按钮、标签、开关、输入框，和别的点得到、里面也没有字的元素），每条带上它在哪、
// 外面几层的名字，方便找到代码。点得到又没有角色的元素在里面是 RoleGroup：mygo 只列"有话可说"的元素，
// 没名字的 RoleGroup 就是因为点得到（或能拿键盘）才列的。
func unnamed(nodes []wui.AccessInfo) []string {
	named := func(n wui.AccessInfo) bool { return strings.TrimSpace(n.Name+n.Description+n.Placeholder) != "" }
	in := func(n, box wui.AccessInfo) bool { return uitest.Inside(n.UnclippedBounds, box.UnclippedBounds) }
	var bad []string
	for i, n := range nodes {
		ok := named(n)
		switch n.Role {
		case wui.RoleButton, wui.RoleToggleButton, wui.RoleCheckBox, wui.RoleSwitch, wui.RoleTab, wui.RoleTextField, wui.RoleComboBox, wui.RoleSlider:
		case wui.RoleGroup:
			for _, c := range nodes[i+1:] { // 里面的紧跟在后面
				if ok || !in(c, n) {
					break
				}
				ok = named(c)
			}
		default:
			ok = true
		}
		if ok {
			continue
		}
		var path []string
		for k := i - 1; k >= 0 && len(path) < 3; k-- {
			if nodes[k].Name != "" && in(n, nodes[k]) {
				path = append(path, nodes[k].Name)
			}
		}
		b := n.UnclippedBounds
		bad = append(bad, fmt.Sprintf("角色 %d @(%.0f,%.0f %.0f×%.0f) 在 %q 里", n.Role, b.X, b.Y, b.W, b.H, path))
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
