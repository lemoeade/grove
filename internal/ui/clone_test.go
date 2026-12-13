package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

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
	if err := tt.Hover("cloning-b"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(2 * time.Second) // 等提示出来
	if got := strings.Join(append(tt.Texts(), descriptions(tt)...), "\n"); strings.Contains(got, "tok-123") || !strings.Contains(got, "https://octo:***@h.test/a/b.git") {
		t.Errorf("克隆行的悬停提示要遮掉令牌：%q", tt.Texts())
	}
}
