package app

import (
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
)

// 没人拿的焦点请求不能一直等着：要的东西这会儿没画（侧栏不在文件页、底栏关着），过几分钟它一画出来就抢走键盘。
// 等够 focusTTL、画完一帧还没被拿走的撤掉；还没到时限的照样等着（文件还在读、终端还在起）。
func TestFocusRequestExpires(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _ := newTestApp(t, ws)
	clock := time.Unix(1_800_000_000, 0)
	a.W.Host.clock = func() time.Time { return clock }

	a.Win().RequestFocus(FocusFiles)
	a.BeginFrame()
	a.EndFrame() // 这一帧没人拿（没有界面）
	if !a.Win().WantsFocus(FocusFiles) {
		t.Fatal("刚说的请求一帧没拿就撤了：过几帧才画出来的（文件在读、终端在起）就拿不到键盘")
	}
	clock = clock.Add(focusTTL - time.Millisecond)
	a.BeginFrame()
	a.EndFrame()
	if !a.Win().WantsFocus(FocusFiles) {
		t.Fatal("没到时限就撤了")
	}
	clock = clock.Add(time.Millisecond)
	a.BeginFrame()
	a.EndFrame()
	if f := a.Win().Focusing(); f.To != FocusNone {
		t.Fatalf("等了 %v 没人拿的请求还在：%+v", focusTTL, f)
	}

	// 拿走的照常拿走；后说的从头算
	a.Win().RequestFocus(FocusFiles)
	clock = clock.Add(focusTTL / 2)
	a.Win().RequestFocus(FocusSearch)
	clock = clock.Add(focusTTL/2 + time.Millisecond)
	a.BeginFrame()
	a.EndFrame()
	if !a.Win().TakeFocus(FocusSearch) {
		t.Error("后说的请求跟着先说的那个的时间一起撤了")
	}
}
