package ui

import (
	"fmt"
	"slices"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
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
	log := func(i int) { // 记第 i 条（共 i+1 条），等它记下，再画两帧让列表滚完
		a.Log(r, step(i), "完成", false)
		wait(step(i), func() bool { tt.Frame(); return len(uitest.Output(a)) == i+1 })
		tt.Frame()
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

// 输出的一条：没做成的只有命令那一行是红的，下面的输出和做成的一样是灰的；仓库名只在有几个仓库时写；指针在一条上时右边有个按钮，
// 把命令和输出一起复制。
func TestOutputEntry(t *testing.T) {
	const scale = 2
	// open 开输出栏、记两条，names 是记了以后多出来几处仓库名
	open := func(t *testing.T, ws string) (a *app.App, tt *uitest.Tester, names int) {
		a, tt, wait := newUI(t, ws, "")
		tt.SetScale(scale)
		r := uitest.Repos(a)[0]
		count := func() (n int) {
			tt.Frame()
			for _, s := range tt.Texts() {
				if s == uitest.RepoName(r) {
					n++
				}
			}
			return n
		}
		uitest.SetBottomTab(a, app.BottomOutput)
		uitest.SetBottomBar(a, true)
		was := count()
		a.Log(r, "$ git fetch", "fetched", false)
		a.Log(r, "$ git push", "rejected\nfetch first\n", true)
		wait("输出栏", func() bool { tt.Frame(); return tt.HasText("$ git push") })
		return a, tt, count() - was
	}
	_, one := testutil.TempRepo(t)
	a, tt, names := open(t, one)
	if names != 0 {
		t.Errorf("只有一个仓库，输出里不用写它的名字：多了 %d 处", names)
	}
	find := func(s string) wui.Rect {
		t.Helper()
		b, ok := tt.Visible(s)
		if !ok {
			t.Fatalf("看不到 %q：%q", s, tt.Texts())
		}
		return b
	}
	// reds 数一段字里红的像素
	reds := func(s string) int {
		t.Helper()
		b, img, n := find(s), tt.Image(), 0
		for y := int(b.Y * scale); y < int((b.Y+b.H)*scale); y++ {
			for x := int(b.X * scale); x < int((b.X+b.W)*scale); x++ {
				if c := img.RGBAAt(x, y); int(c.R) > int(c.G)+60 && int(c.R) > int(c.B)+60 {
					n++
				}
			}
		}
		return n
	}
	tt.Move(2, 2)
	tt.Frame()
	if n := reds("$ git push"); n == 0 {
		t.Error("没做成的命令该是红的")
	}
	for _, s := range []string{"$ git fetch", "fetched", "rejected\nfetch first\n"} {
		if n := reds(s); n != 0 {
			t.Errorf("%q 不该有红字：%d 个像素", s, n)
		}
	}

	var copied string
	a.W.Proc.CopyText = func(s string) { copied = s }
	tip := i18n.T("复制命令和输出")
	if tt.HasText(tip) {
		t.Error("指针没在上面，不该有复制按钮")
	}
	b := find("$ git push")
	tt.Move(b.X+4, b.Y+4)
	tt.Frame()
	mustClick(t, tt, tip)
	if copied != "$ git push\nrejected\nfetch first" {
		t.Errorf("复制的是 %q", copied)
	}
	// 右键也有它，下面是选中的字的拷贝、全选
	copied = ""
	b = find("$ git push")
	tt.RightClickAt(b.X+4, b.Y+4)
	tt.Frame()
	if m := shownMenu(t, tt); !slices.Equal(m, []string{tip, "复制", "全选"}) {
		t.Fatalf("输出里一条的右键菜单：%q", m)
	}
	if err := tt.ChooseMenuItem(tip); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if copied != "$ git push\nrejected\nfetch first" {
		t.Errorf("右键复制的是 %q", copied)
	}

	_, _, _, three := testutil.ThreeRepos(t)
	if _, tt, names = open(t, three); names != 2 {
		t.Errorf("几个仓库时两条都写是哪个仓库的，多了 %d 处：%q", names, tt.Texts())
	}
}
