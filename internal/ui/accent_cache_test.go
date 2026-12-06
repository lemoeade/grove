package ui

import (
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/workspace"
)

// TestListLookCacheStable：一帧里要的派生主题比缓存的槽多时，早先拿到的那份不被后来的覆盖
// （以前槽里存值、就地覆盖：第 5 种列表把第 1 种的主题改了，行的底色、圆角串了）；同样的再要命中缓存。
func TestListLookCacheStable(t *testing.T) {
	set := &workspace.Settings{}
	var first *listLook
	var firstRadius float32
	var bgFirst *wui.Theme
	tt := wui.NewTester(func(c *wui.Context) {
		first = newListLook(set, c, 3)
		firstRadius = first.real.Radius
		bgFirst = themeWithBg(c, c.Theme(), wui.Hex("#010203"))
		for i := range 20 {
			newListLook(set, c, float32(10+i))
			themeWithBg(c, c.Theme(), wui.Color{R: uint8(i), A: 255})
		}
		if first.real.Radius != firstRadius || bgFirst.Background != wui.Hex("#010203") {
			t.Errorf("早先拿到的主题被改了：radius %v → %v，bg %v", firstRadius, first.real.Radius, bgFirst.Background)
		}
		if again := newListLook(set, c, float32(29)); again.real.Radius != 29 {
			t.Errorf("命中的主题不对：%v", again.real.Radius)
		}
	}, 200, 200)
	tt.Frame()
}
