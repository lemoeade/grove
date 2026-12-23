package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// 面包屑挤不下时一步步让（crumbFit），文件名最后：先缩目录段，再把目录全收进"…"，再连"…"也不画，再缩仓库名、不画它，
// 都没了才省略文件名的中间，后缀一直在。哪一步都放得下，不超过给它的宽度。
func TestCrumbFitFileLast(t *testing.T) {
	const repo, file = "corp-docs-workspace", "python-components-inventory.csv"
	dirs := strings.Split("projects/reporting-system/services/scheduler", "/")
	w := func(s string) float32 { return textWidth(s, style.FontSize(noteFont)) + crumbPad }
	var bad []string
	seen := map[string]bool{}
	uitest.NewTester(t, func() {
		last := 0
		for avail := float32(900); avail >= crumbsMin; avail-- {
			l := crumbFit(avail, repo, dirs, file, false)
			step := "目录"
			switch {
			case l.file != file:
				step = "省略文件名"
			case l.repoMax == 0:
				step = "没有仓库"
			case l.repoMax < crumbRepoMax:
				step = "缩仓库"
			case l.bare:
				step = "没有…"
			case l.hi-l.lo == len(dirs):
				step = "全收进…"
			}
			seen[step] = true
			at := slices.Index([]string{"目录", "全收进…", "没有…", "缩仓库", "没有仓库", "省略文件名"}, step)
			if at < last {
				bad = append(bad, fmt.Sprintf("宽 %.0f：窄了反而退回到 %s", avail, step))
			}
			last = at
			if l.file != file && (l.repoMax > 0 || !l.bare) {
				bad = append(bad, fmt.Sprintf("宽 %.0f：仓库或者目录还在就先省略了文件名（%s）", avail, l.file))
			}
			sum := crumbIcon + w(l.file) // 都缩到最窄时这一行多宽
			sep := w("›") - crumbPad + 2
			if l.repoMax > 0 {
				sum += sep + min(w(repo), l.repoMax)
			}
			if !l.bare {
				sum += sep + w("…")
				for i, d := range dirs {
					if i < l.lo || i >= l.hi {
						sum += sep + min(w(d), crumbDirMin)
					}
				}
			}
			if sum > avail {
				bad = append(bad, fmt.Sprintf("宽 %.0f：摆了 %.0f（%+v）", avail, sum, l))
			}
		}
		for _, c := range []struct{ name, tail string }{{file, ".csv"}, {"retry_failed_settlements.go @ 1a2b3c4", ".go @ 1a2b3c4"}, {"Makefile.very-long-suffix-that-never-fits", ""}, {"设置页面里的一个很长很长的名字.go", ".go"}} {
			for avail := float32(110); avail > 100; avail-- {
				got := fitName(c.name, avail)
				if w(got)-crumbPad > avail || !strings.HasSuffix(got, c.tail) || !strings.Contains(got, "…") || strings.HasPrefix(got, "…") {
					bad = append(bad, fmt.Sprintf("%.0f 宽里 %q 写成 %q", avail, c.name, got))
				}
			}
		}
	}, 100, 100)
	if len(bad) > 0 {
		t.Errorf("%d 处：\n%s", len(bad), strings.Join(bad[:min(len(bad), 20)], "\n"))
	}
	if len(seen) != 6 {
		t.Errorf("只走到了 %v", seen)
	}
}

// 面包屑最后是光标所在的函数：光标走过去跟着变，在 } 那行还算在里面，出了函数就没有；目录、文件那几段不跟着动，
// 点一下是“跳到符号”。
func TestBreadcrumbSymbol(t *testing.T) {
	r0 := testutil.NewRepo(t, "shop")
	r0.Write("internal/cart/cart.go", "package cart\n\nvar n = 1\n\nfunc A() {\n\tn++\n}\n\nfunc AddEverythingToTheCart() {\n\tn--\n}\n")
	r0.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "internal/cart/cart.go", true)
	wait("编辑器", func() bool { tt.Frame(); return uitest.Ready(d) && d.UsingEd() })
	goTo := func(line int) {
		d.GoTo(text.Pos{Line: line})
		tt.Frame()
		tt.Frame()
	}
	const file = "位置 shop/internal/cart/cart.go"
	goTo(5)
	mustText(t, tt, "位置 A")
	box, _ := tt.Find(file)
	goTo(6)
	mustText(t, tt, "位置 A")
	goTo(9)
	mustText(t, tt, "位置 AddEverythingToTheCart")
	if now, _ := tt.Find(file); now != box {
		t.Errorf("换了函数，文件那段从 %v 挪到了 %v", box, now)
	}
	mustClick(t, tt, "位置 AddEverythingToTheCart")
	tt.Frame()
	if !uitest.PaletteOpen(a) {
		t.Error("点了没开“跳到符号”")
	}
	tt.Key(0, wui.KeyEscape)
	goTo(3)
	if tt.HasText("位置 AddEverythingToTheCart") {
		t.Error("出了函数还写着")
	}
}

// 符号段拿别的段都不缩时剩下的；剩得太少，目录先全收进"…"给它让，不把目录名截断。没有大纲的文件照旧。
func TestCrumbFitSymbol(t *testing.T) {
	var got []string
	uitest.NewTester(t, func() {
		dirs := []string{"internal", "cart"}
		for _, w := range []float32{700, 390, 260, 150} {
			for _, sym := range []bool{true, false} {
				l := crumbFit(w, "shop", dirs, "cart.go", sym)
				got = append(got, fmt.Sprintf("%.0f %v：收起 %d 层，符号 %v", w, sym, l.hi-l.lo, l.sym >= crumbSymMin))
			}
		}
	}, 100, 100)
	want := []string{
		"700 true：收起 0 层，符号 true", "700 false：收起 0 层，符号 false",
		"390 true：收起 0 层，符号 true", "390 false：收起 0 层，符号 false",
		"260 true：收起 2 层，符号 true", "260 false：收起 0 层，符号 false",
		"150 true：收起 2 层，符号 false", "150 false：收起 2 层，符号 false",
	}
	if !slices.Equal(got, want) {
		t.Errorf("得到\n%s", strings.Join(got, "\n"))
	}
}
