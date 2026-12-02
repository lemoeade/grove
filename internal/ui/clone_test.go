package ui

import (
	"reflect"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// descriptions 是 tt 这一帧元素树里所有的 Tooltip（mygo 记成 description）。
func descriptions(t *testing.T, tt *wui.Tester) []string {
	t.Helper()
	c := field(t, field(t, reflect.ValueOf(tt).Elem(), "rt").Elem(), "c")
	var out []string
	var walk func(n reflect.Value)
	walk = func(n reflect.Value) {
		for ; !n.IsNil(); n = field(t, n.Elem(), "next") {
			e := n.Elem()
			if d := field(t, e, "description").String(); d != "" {
				out = append(out, d)
			}
			walk(field(t, e, "first"))
		}
	}
	walk(field(t, c, "root"))
	walk(field(t, c, "overlay"))
	return out
}

// 正在克隆的那一行悬停提示里的地址遮掉密码 / 令牌（和输出栏、日志里一样）：屏幕上的字会进截图、录屏、被辅助功能读出来。
func TestCloneRowHidesToken(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, _ := newUI(t, ws, "")
	uitest.SetClones(a, append(uitest.Clones(a), &app.Clone{URL: "https://octo:tok-123@h.test/a/b.git", Name: "cloning-b", Text: "接收对象 45%", Pct: 45}))
	tt.Frame()
	tt.Frame()
	if !shows(tt, "cloning-b") {
		t.Fatalf("侧栏里没有克隆那一行：%q", tt.Texts())
	}
	ds := descriptions(t, tt)
	if got := strings.Join(ds, "\n"); strings.Contains(got, "tok-123") || !strings.Contains(got, "https://octo:***@h.test/a/b.git") {
		t.Errorf("克隆行的悬停提示要遮掉令牌：%q", ds)
	}
}
