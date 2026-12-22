package ui

import (
	"fmt"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 输出栏跟着末尾（List.FollowEnd）：打开时停在最新的一条；开着时新记的一条滚进来；往上翻了就停在那，新记的不把它拽下去；
// 翻回底下又接着跟。
func TestOutputFollowsEnd(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	step := func(i int) string { return fmt.Sprintf("$ git step %02d", i) }
	log := func(i int) { // 记第 i 条（共 i+1 条），等底栏的"输出"标签数到它，再画一帧让列表滚完
		a.Log(r, step(i), "完成", false)
		wait(step(i), func() bool { tt.Frame(); _, ok := tt.Find(fmt.Sprintf("输出 %d", i+1)); return ok })
		tt.Frame()
	}
	seen := func(i int) bool { _, ok := tt.Visible(step(i)); return ok }
	for i := range 60 {
		a.Log(r, step(i), "完成", false)
	}
	uitest.SetBottomTab(a, app.BottomOutput)
	uitest.SetBottomBar(a, true)
	wait("输出栏", func() bool { tt.Frame(); return tt.HasText(step(59)) })
	if !seen(59) || seen(0) {
		t.Fatalf("打开时该停在最新的一条：59 %v，00 %v", seen(59), seen(0))
	}

	log(60)
	if !seen(60) {
		t.Fatalf("开着时新记的一条没滚进来：%q", tt.Texts())
	}

	b, _ := tt.Visible(step(60))
	tt.Move(b.X+b.W/2, b.Y)
	tt.Scroll(b.X+b.W/2, b.Y, 0, -100000) // 翻到最上面
	tt.Frame()
	tt.Frame()
	if !seen(0) {
		t.Fatalf("没翻到最上面：%q", tt.Texts())
	}
	log(61)
	if !seen(0) || seen(61) {
		t.Fatalf("往上翻了，新记的一条不该把列表拽下去：00 %v，61 %v", seen(0), seen(61))
	}

	tt.Scroll(b.X+b.W/2, b.Y, 0, 100000) // 翻回底下
	tt.Frame()
	tt.Frame()
	log(62)
	if !seen(62) {
		t.Fatalf("翻回底下以后又该跟着：%q", tt.Texts())
	}
}
