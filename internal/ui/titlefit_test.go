package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 标题栏多窄都摆得下（titleFit）：窗口 960、1200、1440 宽，每一档界面缩放，再加每一档收起来之前最窄的那一点，都量一遍：
// 按钮一样高、不重叠、不出窗口，分支名至少看得见 branchMin，文件名在就看得见整段，快速打开的宽只跟着窗口的宽走。
// 名字短的（平时）和都很长、拉取推送又都在、合并还停在半路的（最挤）两种都量。停着不动时不要下一帧（宽度量来量去会来回变）。
func TestTitleBarFits(t *testing.T) {
	for _, c := range []struct {
		name, ws, branch, file string
		op                     git.Ongoing
	}{
		{"平时", "demo", "main", "handlers/orders.go", git.NoOp},
		{"最挤", "a-really-long-workspace-name-that-fills-the-title-bar", "feature/checkout-with-saved-payment-methods", "internal/settlement/providers/adyen/retry_failed_settlements.go", git.Merging},
	} {
		t.Run(c.name, func(t *testing.T) {
			r0 := testutil.NewRepo(t, "api-server")
			r0.Write(c.file, "package x\n")
			r0.Commit("初始提交")
			if c.branch != "main" {
				testutil.GitOut(t, r0.Root, "switch", "-q", "-c", c.branch)
			}
			testutil.GitOut(t, r0.Root, "remote", "add", "origin", filepath.Join(t.TempDir(), "o.git"))
			ws := filepath.Join(t.TempDir(), c.ws+".code-workspace")
			if err := os.WriteFile(ws, []byte(`{"folders": [{"path": "`+r0.Root+`"}]}`), 0o644); err != nil {
				t.Fatal(err)
			}
			a, tt, wait := newUI(t, ws, "")
			tt.SetTitleBar(shotBar)
			r := uitest.Repos(a)[0]
			a.Repos().RefreshRepo(r, app.WhyManual)
			wait("git status", uitest.Idle(r))
			d := a.Ed().OpenFile(r, c.file, true)
			wait("读文件", func() bool { return uitest.Ready(d) })
			st := uitest.Status(r)
			st.Ahead, st.Behind = 12, 34
			uitest.SetStatus(r, st)
			x := uitest.Extra(r)
			x.Ongoing = c.op
			uitest.SetExtra(r, x)
			tt.Frame()
			push, pull := syncOf(uitest.Settings(a), r).pushTip, syncOf(uitest.Settings(a), r).pullTip

			check := func(w, zoom int) {
				t.Helper()
				tt.SetSize(w, 600)
				a.Prefs().SetZoom(zoom)
				tt.Frame()
				tt.Advance(time.Second) // 缩放换了的动画走完
				tt.Frame()
				if tt.FramePending() {
					t.Errorf("%d 宽 %d%%：停着不动还要下一帧", w, zoom)
				}
				scale := float32(zoom) / 100
				wide := float32(w) / scale
				fit := titleFitFor(wide)
				right, rightOf := float32(0), "" // 上一个按钮到哪
				has := func(label string, want bool) (rc wui.Rect) {
					t.Helper()
					rc, ok := tt.Find(label)
					ok = ok && rc.Y < barHeight*scale
					if ok != want {
						t.Errorf("%d 宽 %d%%（%.0f）：%q 在不在是 %v，要 %v", w, zoom, wide, label, ok, want)
					}
					if !ok {
						return wui.Rect{}
					}
					rc = wui.Rect{X: rc.X / scale, Y: rc.Y / scale, W: rc.W / scale, H: rc.H / scale}
					if rc.X < right-0.5 || rc.X+rc.W > wide+0.5 {
						t.Errorf("%d 宽 %d%%（%.0f）：%q 在 %.0f–%.0f，压着 %q（到 %.0f）或者出了窗口", w, zoom, wide, label, rc.X, rc.X+rc.W, rightOf, right)
					}
					if rc.H < toolSize-0.1 || rc.H > toolSize+0.1 {
						t.Errorf("%d 宽 %d%%（%.0f）：%q 高 %.1f，标题栏上能点的都是 %d", w, zoom, wide, label, rc.H, toolSize)
					}
					right, rightOf = rc.X+rc.W, label
					return rc
				}
				has("侧栏（⌘B）", true)
				name := min(wsNameMin, textWidth(c.ws, style.FontSize(bodyFont), style.FontWeight(600)))
				if b := has("工作区 "+c.ws, true); b.W < name+20 {
					t.Errorf("%d 宽 %d%%（%.0f）：工作区名的按钮只剩 %.0f", w, zoom, wide, b.W)
				}
				has("后退（⌃-）", fit >= titleNarrow)
				has("前进（⌃⇧-）", fit >= titleNarrow)
				file := "位置 api-server/" + c.file
				if b := has(file, fit >= titleNarrow); b.W > 0 {
					if v, _ := tt.Visible(file); v.W/scale < b.W-0.5 {
						t.Errorf("%d 宽 %d%%（%.0f）：文件名 %.0f 宽，只看得见 %.0f", w, zoom, wide, b.W, v.W/scale)
					}
					base := textWidth(filepath.Base(c.file), style.FontSize(noteFont))
					if b.W-crumbPad < min(base, crumbsMin-crumbIcon-crumbPad-10) { // 省略到整个字，差不到一个字
						t.Errorf("%d 宽 %d%%（%.0f）：文件名只剩 %.0f", w, zoom, wide, b.W)
					}
				}
				quick := has("快速打开", fit >= titleSmall)
				want := map[titleFit]float32{titleWide: 260, titleMid: 160, titleNarrow: toolSize, titleSmall: toolSize}[fit]
				if quick.W != want && !(fit == titleMid && quick.W >= 120) { // 拉取、推送都带数字时这一档让一点
					t.Errorf("%d 宽 %d%%（%.0f）：快速打开 %.0f 宽，要 %.0f", w, zoom, wide, quick.W, want)
				}
				branch, head := textWidth(c.branch, style.FontSize(noteFont)), "分支 "+c.branch
				if c.op != git.NoOp { // 停在半路的那个词不让位
					head += " · " + c.op.Badge()
					branch += textWidth(c.op.Badge(), style.FontSize(noteFont), style.FontWeight(500))
				}
				if b := has(head, true); b.W < min(branch, branchMin)+12+4+iconInline {
					t.Errorf("%d 宽 %d%%（%.0f）：分支按钮只剩 %.0f", w, zoom, wide, b.W)
				}
				sync := fit >= titleSmall && (c.op == git.NoOp || fit == titleWide)
				has(pull, sync)
				has(push, sync)
				has("抓取（git fetch --prune）", fit >= titleMid)
				has("Git 操作", true)
				has("底栏（⌘J）", fit >= titleSmall)
				has("右栏（历史）（⌥⌘B）", fit >= titleSmall)
			}
			for _, w := range []int{960, 1200, 1440} {
				for _, z := range workspace.ZoomSteps {
					check(w, z)
				}
			}
			for _, w := range titleFits[titleSmall:] {
				check(int(w), 100)
			}
		})
	}
}
