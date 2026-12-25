package ui

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"
)

// 下拉（selectBox）点开的列表：每项有名字，选中的有记号，键盘、按字母、⎋ 都管用；几十项以上只画看得见的，宽度照最长的
// 名字，但不超过 menuMaxW；读屏念得到现在选的是哪个。设了 WORKBENCH_SHOT 时顺便截图。
func TestSelectBox(t *testing.T) {
	many := make([]string, 200)
	for i := range many {
		many[i] = fmt.Sprintf("branch-%03d", i)
	}
	many[190] = "zz/" + strings.Repeat("a-rather-long-name-", 2) + "end"
	huge := slices.Clone(many)
	huge[190] = "zz/" + strings.Repeat("a-rather-long-name-", 20) + "end"
	for _, c := range []struct {
		what   string
		vs     []string
		name   func(string) string
		lo, hi float32 // 列表多宽
	}{
		{"few", []string{"a", "b", "zz"}, func(v string) string { return "名字 " + v }, 240, 240},
		{"many", many, nil, 260, menuMaxW - 1},
		{"huge", huge, nil, menuMaxW, menuMaxW},
	} {
		cur := wui.NewSignal(c.vs[1])
		tt := newTester(t, func() {
			wui.Column().Style(style.Padding(24), style.Align(style.Start)).Children(func() {
				selectBox(cur, func() []string { return c.vs }, c.name).Style(style.Width(settingCtlW)).Label("选")
			})
		}, 800, 400)
		tt.Frame()
		shown := func(v string) string {
			if c.name != nil {
				return c.name(v)
			}
			return v
		}
		look := func() (box, list *wui.AccessInfo, opts []wui.AccessInfo) {
			for _, n := range tt.AccessAll() {
				switch n.Role {
				case wui.RolePopUpButton:
					box = &n
				case wui.RoleList: // RoleListBox 读出来是它
					list = &n
				case wui.RoleListItem:
					opts = append(opts, n)
				}
			}
			return
		}
		if box, list, _ := look(); box.Value != shown(c.vs[1]) || list != nil {
			t.Fatalf("%s：没点开时 %q，列表 %v", c.what, box.Value, list)
		}
		mustClick(t, tt, "选")
		if dir := os.Getenv("WORKBENCH_SHOT"); dir != "" {
			writeShot(t, tt, dir, "select-"+c.what+".png")
		}
		_, list, opts := look()
		if list == nil {
			t.Fatalf("%s：没点开", c.what)
		}
		if w := list.Bounds.W; w < c.lo || w > c.hi {
			t.Errorf("%s：列表宽 %v，该在 %v 到 %v", c.what, w, c.lo, c.hi)
		}
		if len(opts) > selectAllMax || len(c.vs) <= selectAllMax && len(opts) != len(c.vs) {
			t.Errorf("%s：画了 %d 项", c.what, len(opts))
		}
		if i := slices.IndexFunc(opts, func(n wui.AccessInfo) bool { return n.Selected }); i < 0 || opts[i].Name != shown(c.vs[1]) || opts[i].SetSize != len(c.vs) {
			t.Errorf("%s：选中的是第 %d 项：%+v", c.what, i, opts)
		}

		tt.Key(0, wui.KeyEscape)
		tt.Frame()
		if _, list, _ := look(); list != nil || cur.Peek() != c.vs[1] {
			t.Errorf("%s：⎋ 之后列表 %v，选着 %q", c.what, list, cur.Peek())
		}
		tt.Key(0, wui.KeyDown) // 键盘还在下拉上：再打开
		tt.Frame()
		if c.name == nil {
			tt.Key(0, wui.KeyZ) // 没画出来的那项也跳得到
		} else {
			tt.Key(0, wui.KeyEnd)
		}
		tt.Frame()
		tt.Key(0, wui.KeyEnter)
		tt.Frame()
		want := c.vs[len(c.vs)-1]
		if c.name == nil {
			want = c.vs[190]
		}
		if box, list, _ := look(); cur.Peek() != want || box.Value != shown(want) || list != nil {
			t.Errorf("%s：键盘选了 %q，框里 %q，列表 %v", c.what, cur.Peek(), box.Value, list)
		}
	}
}
