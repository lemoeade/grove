package uitest

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/egoist/mygo"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
)

func TestMain(m *testing.M) {
	app.System = app.System.Offline()
	os.Exit(m.Run())
}

// Start 把碰系统的口子都换掉：没换成记下来的测试也碰不到真的废纸篓、打开 / 存储面板（还有浏览器、访达、快速查看）。
// 先比函数再调：没换的话调一下就把文件扔进了真的废纸篓、开出了系统面板。
func TestStartIsolatesHost(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	d := Start(t, ws, "", func(*app.App) func(*wui.Context) { return func(*wui.Context) {} })
	h := Host(d.A)
	same := func(name string, got, real any) {
		t.Helper()
		if reflect.ValueOf(got).Pointer() == reflect.ValueOf(real).Pointer() {
			t.Fatalf("%s 还是系统的", name)
		}
	}
	same("Trash", h.Trash, mygo.Shell.TrashItem)
	same("OpenDialog", h.OpenDialog, mygo.Dialog.Open)
	same("SaveDialog", h.SaveDialog, mygo.Dialog.Save)
	same("OpenURL", h.OpenURL, mygo.Shell.OpenExternal)
	same("ShowPath", h.ShowPath, mygo.Shell.OpenPath)
	same("InFinder", h.InFinder, mygo.Shell.ShowItemInFolder)
	same("Preview", h.Preview, mygo.Shell.PreviewItem)

	f := filepath.Join(root, "a.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := h.Trash(f); err == nil {
		t.Error("Trash 说扔掉了")
	}
	if _, err := os.Stat(f); err != nil {
		t.Errorf("文件没了：%v", err)
	}
	if paths, err := h.OpenDialog(mygo.OpenDialogOptions{}); paths != nil || err != nil {
		t.Errorf("OpenDialog = %v %v，要像点了取消", paths, err)
	}
	if path, err := h.SaveDialog(mygo.SaveDialogOptions{}); path != "" || err != nil {
		t.Errorf("SaveDialog = %q %v，要像点了取消", path, err)
	}
}
