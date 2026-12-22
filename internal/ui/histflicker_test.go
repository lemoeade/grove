package ui

import (
	"fmt"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
)

// 历史往上滚时整个窗口不闪：滚上来的行（日期段头、展开的卡片）是列表在布局时才建的，卡片里的主题和窗口的不一样，
// 建的时候不能把窗口的底色带成卡片的底。每滚一下都看一眼标题栏的底。
func TestHistScrollKeepsWindowBg(t *testing.T) {
	repo := testutil.NewRepo(t, "flicker")
	base := time.Date(2025, 3, 1, 9, 0, 0, 0, time.Local)
	repo.CommitsAt("a.txt", 64, func(n int) (string, time.Time) {
		d, i := n/8, n%8
		return fmt.Sprintf("第 %d 天 %d", d, i), base.AddDate(0, 0, d).Add(time.Duration(i) * time.Minute)
	})
	a, tt, _, r := histUI(t, repo, 64)
	tt.SetSize(1100, 500)
	tt.Frame()

	for _, dark := range []bool{false, true} {
		tt.SetDark(dark)
		th := wui.LightTheme()
		if dark {
			th = wui.DarkTheme()
		}
		rows := app.HistRows(r)
		a.Win().ListDo(app.ListHistory, app.ScrollIntoView, len(rows)-1)
		tt.Frame()
		tt.Frame()
		last, ok := tt.Find("第 0 天 0")
		if !ok {
			t.Fatalf("没滚到底；texts=%q", tt.Texts())
		}
		x, y := last.X+20, last.Y-40
		want := rgba(sideBg(th))
		for step := range 10 {
			tt.Move(x, y)
			tt.Scroll(x, y, 0, -float32(60*(step+1))) // 越滚越快：上面的行在布局时才建
			img := tt.Image()
			if got := img.RGBAAt(img.Bounds().Dx()/4, 3); got != want {
				t.Errorf("dark=%v 往上滚第 %d 下，窗口底是 %v，应是 %v", dark, step, got, want)
			}
		}
		if _, ok := tt.Find("第 0 天 0"); ok {
			t.Fatalf("dark=%v 没往上滚", dark)
		}
	}
}
