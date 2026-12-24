package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/lsp/lsptest"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// 查找引用列在侧栏的搜索页里：等的时候写着正在找，来了以后标题、谁给的、定义都写着，↑ ↓ 走到哪一处编辑器就到哪一处；
// 第一行再往上不去搜索框。“回到搜索”以后是刚才的搜索。
func TestPlacesPage(t *testing.T) {
	a, tt, d, wait, sp := gedLSPFile(t, lsptest.Config{})
	srv := sp.Live()[0]
	indexShotExt(t, srv)
	uitest.SetSearchText(a, "package")
	a.Search().SearchNow()
	wait("自己的搜索", func() bool { tt.Frame(); return uitest.SearchDone(a) })
	own := len(uitest.SearchRows(a))

	off := strings.Index(uitest.Text(d), "\tfoobar()") + 2
	uitest.Select(d, off, off)
	srv.SetSlow(lsp.MethodReferences, 150*time.Millisecond)
	tt.Frame()
	a.Exec("editor.findReferences")
	tt.Frame()
	if !shows(tt, "正在找引用") || !shows(tt, "foobar 的引用") || !shows(tt, "回到搜索") {
		t.Errorf("等的时候：%q", tt.Texts())
	}
	wait("列出来", func() bool { tt.Frame(); return uitest.PlacesDone(a) })
	wait("标出定义", func() bool { tt.Frame(); return shows(tt, "定义") })
	n := len(uitest.PlacesResult(a).Matches)
	if n < 3 || !tt.HasText(" · "+langserver.Gopls) || shows(tt, "正在找引用") {
		t.Errorf("%d 处，画着 %q", n, tt.Texts())
	}
	has := func(label string) bool { _, ok := tt.Find(label); return ok }
	if has("替换") || has("包含 / 排除的文件") || !has("再找一次") {
		t.Error("页签那一行的按钮不对：不该有替换、包含 / 排除，该有再找一次")
	}

	// 键盘在列表上
	sel := uitest.PlacesSel(a)
	if row := uitest.PlacesRows(a)[sel]; uitest.SearchRowFile(row) {
		t.Errorf("选中的是文件行 %d", sel)
	}
	last := func() int {
		rows := uitest.PlacesRows(a)
		return slices.IndexFunc(rows, func(r app.SearchRow) bool { return uitest.SearchRowMatch(r) == n-1 && !uitest.SearchRowFile(r) })
	}()
	for uitest.PlacesSel(a) < last {
		at := uitest.PlacesSel(a)
		tt.Key(0, wui.KeyDown)
		tt.Frame()
		if uitest.PlacesSel(a) == at {
			t.Fatalf("↓ 没走：停在 %d", at)
		}
	}
	wait("编辑器跟着到最后一处", func() bool {
		tt.Frame()
		c := a.Ed().CurrentDoc()
		return c != d && c != nil && uitest.Buf(c) != nil && c.CaretPos().Line == uitest.PlacesResult(a).Matches[n-1].Line
	})
	for range len(uitest.PlacesRows(a)) + 1 {
		tt.Key(0, wui.KeyUp)
		tt.Frame()
	}
	if got := uitest.PlacesSel(a); got != 0 || !a.Search().PlacesOpen() {
		t.Errorf("一直按 ↑：停在 %d", got)
	}
	tt.Key(0, wui.KeyDown) // 键盘还在列表上
	tt.Frame()
	if got := uitest.PlacesSel(a); got != 1 {
		t.Errorf("再按 ↓：停在 %d", got)
	}

	tt.Click("回到搜索")
	tt.Frame()
	if shows(tt, "foobar 的引用") || uitest.SearchQuery(a).Text != "package" || len(uitest.SearchRows(a)) != own || !has("包含 / 排除的文件") {
		t.Error("没回到刚才的搜索")
	}
}

// 等的时候文件改了：列表那里写着原因，“再找一次”就在下面。
func TestPlacesStale(t *testing.T) {
	a, tt, d, wait, sp := gedLSPFile(t, lsptest.Config{})
	sp.Live()[0].SetSlow(lsp.MethodReferences, 100*time.Millisecond)
	off := strings.Index(uitest.Text(d), "\tfoobar()") + 2
	uitest.Select(d, off, off)
	tt.Frame()
	a.Exec("editor.findReferences")
	uitest.Buf(d).Edit(text.Edit{Text: "// x\n"})
	wait("说为什么", func() bool { tt.Frame(); return shows(tt, "引用没列出来") })
	tt.Click("再找一次")
	wait("再找一次", func() bool { tt.Frame(); return uitest.PlacesDone(a) && len(uitest.PlacesRows(a)) > 0 })
	if shows(tt, "引用没列出来") {
		t.Error("列出来了还写着没列出来")
	}
}
