package ui

import (
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 只收 ASCII 的框（分支、标签、远程的名字，地址）要输入法从英文模式起（Keyboard）：开着中文输入法时不用先切。
// 能写中文的框（标签信息）照旧。
func TestASCIIFields(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, _ := newUI(t, ws, "")
	a.W.Proc.ReadClipboard = func() string { return "" }
	r := uitest.Repos(a)[0]
	focused := func(what string, want wui.KeyboardKind) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		st := tt.TextInputState()
		if !st.Active || st.Traits.Keyboard != want {
			t.Errorf("%s：输入框 %v，键盘 %v，要 %v", what, st.Active, st.Traits.Keyboard, want)
		}
	}

	a.Ops().OpenNewBranch(r, "")
	focused("新建分支的名字", wui.KeyboardASCII)
	a.Win().Dismiss(a.Ops().RefDlg())

	a.Ops().OpenNewTag(r, "")
	focused("标签名", wui.KeyboardASCII)
	tt.Key(0, wui.KeyTab)
	focused("标签信息（能写中文）", wui.KeyboardDefault)
	a.Win().Dismiss(a.Ops().RefDlg())

	a.Ops().OpenAddRemote(r) // 还没有远程：名字填了 origin，光标在地址框
	focused("远程地址", wui.KeyboardURL)
	tt.Key(wui.Shift, wui.KeyTab)
	focused("远程名", wui.KeyboardASCII)
	a.Win().Dismiss(a.Ops().RefDlg())

	a.Exec("repo.clone")
	focused("克隆的地址", wui.KeyboardURL)
	a.Win().Dismiss(a.Ops().CloneDlg())
}
