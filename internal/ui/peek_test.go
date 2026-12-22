package ui

import (
	"fmt"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 装订线改动块的就地卡：点块里的行号（Style.GutterClick → TogglePeek）弹卡，头一行“第 1 / 2 处改动”、+1 −1，下面是 HEAD 里的旧行；
// 纯新增的块写一句；没保存时暂存灰着；点丢弃，编辑器里那一行换回去；Esc 关；块外的行号不开卡。
func TestPeekCardUI(t *testing.T) {
	repo := testutil.NewRepo(t, "peek")
	repo.Write("a.txt", "1\n2\n3\n4\n5\n6\n7\n8\n9\n")
	repo.Commit("base")
	repo.Write("a.txt", "1\n二\n3\n4\n5\n6\n7\n8\n八点五\n9\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读好", func() bool { return uitest.Buf(d) != nil && uitest.Base(d) != nil && !uitest.Loading(d) })
	tt.Frame()
	tt.Frame()
	if !a.Ed().TogglePeek(d, 1) { // ged 的 Style.GutterClick 接的就是它
		t.Fatal("点改动块里的行号该开卡")
	}
	tt.Frame()
	tt.Frame()
	for _, s := range []string{"第 1 / 2 处改动", "−1", "+1", "2", "丢弃", "暂存", "在 Diff 中打开"} {
		if !shows(tt, s) {
			t.Fatalf("卡上没有 %q：%q", s, tt.Texts())
		}
	}
	tt.Click("下一处改动")
	tt.Frame()
	tt.Frame()
	if !shows(tt, "第 2 / 2 处改动") || !shows(tt, "新增 1 行，HEAD 里没有") {
		t.Fatalf("↓ 后：%q", tt.Texts())
	}
	tt.Click("上一处改动")
	tt.Frame()
	if err := tt.Click("丢弃"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if got := uitest.Line(d, 1); got != "2" || !d.Modified() {
		t.Fatalf("还原后第 2 行 %q，脏 %v", got, d.Modified())
	}
	if !shows(tt, "第 1 / 1 处改动") {
		t.Fatalf("还原后卡落到剩下那块：%q", tt.Texts())
	}
	if b, ok := tt.Find("暂存"); !ok || b.W == 0 {
		t.Fatal("暂存按钮该在（灰着）")
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
	if uitest.PeekDoc(a) != nil || shows(tt, "第 1 / 1 处改动") {
		t.Fatalf("Esc 该关：%+v", uitest.Peek(a))
	}
	if a.Ed().TogglePeek(d, 4) || uitest.PeekDoc(a) != nil { // 不接：ged 照旧选中那一行
		t.Error("块外的行号不该开卡")
	}
}

// 就地卡的头：加在减前面；点它的按钮键盘留在编辑器里，按钮也能用 Tab 走到；键盘在卡上时关了卡，还给编辑器。
func TestPeekCardKeyboard(t *testing.T) {
	repo := testutil.NewRepo(t, "peek")
	repo.Write("a.txt", "1\n2\n3\n4\n5\n")
	repo.Commit("base")
	repo.Write("a.txt", "1\n二\n3\n4\n五\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "a.txt", true)
	wait("读好", func() bool { return uitest.Buf(d) != nil && uitest.Base(d) != nil && !uitest.Loading(d) })
	a.Win().RequestFocus(app.FocusEditor)
	tt.Frame()
	tt.Frame()
	a.Ed().TogglePeek(d, 1)
	tt.Frame()
	tt.Frame()
	add, _ := tt.Find("+1")
	if del, ok := tt.Find("−1"); !ok || add.X >= del.X {
		t.Errorf("加该在减前面：+1 在 %v，−1 在 %v", add, del)
	}
	mustClick(t, tt, "下一处改动")
	mustText(t, tt, "第 2 / 2 处改动")
	if !tt.Focused("编辑 a.txt") {
		t.Error("点了卡上的按钮，键盘不在编辑器里了")
	}
	if err := tt.Focus("暂存"); err != nil {
		t.Fatalf("暂存拿不到键盘：%v", err)
	}
	tt.Key(0, wui.KeyTab)
	tt.Frame()
	if !tt.Focused("在 Diff 中打开") {
		t.Error("Tab 没走到下一个按钮")
	}
	a.Ed().ClosePeek()
	tt.Frame()
	tt.Frame()
	if !tt.Focused("编辑 a.txt") {
		t.Error("卡关了，键盘没还给编辑器")
	}
}

// 整篇重写的块：卡里只列前 300 行旧行，最后一行说还有多少行、去 Diff 里看；不为几万行每帧建几万个元素。
func TestPeekCardCapsLines(t *testing.T) {
	repo := testutil.NewRepo(t, "peek")
	var old, cur strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&old, "old %d\n", i)
		fmt.Fprintf(&cur, "new %d\n", i)
	}
	repo.Write("a.txt", old.String())
	repo.Commit("base")
	repo.Write("a.txt", cur.String())
	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), "")
	r := uitest.Repos(a)[0]
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读好", func() bool { return uitest.Buf(d) != nil && uitest.Base(d) != nil && !uitest.Loading(d) })
	tt.Frame()
	tt.Frame()
	if !a.Ed().TogglePeek(d, 0) {
		t.Fatal("没开卡")
	}
	tt.Frame()
	tt.Frame()
	if !shows(tt, "−20000") || !shows(tt, "还有 19700 行没列出来，在 Diff 中打开看全部") {
		t.Fatalf("卡：%q", tt.Texts()[:min(len(tt.Texts()), 20)])
	}
	if n := len(tt.Texts()); n > 2000 {
		t.Errorf("画了 %d 段字", n)
	}
}
