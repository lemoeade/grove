package uitest

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/egoist/mygo"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/workspace"
)

// --- 确认和提示（对话框栈顶的 ConfirmReq / Alert）---
//
// 没有在问 / 没有提示时读出来是零值；要分清"有没有"的用 a.Win().Confirming() / Alerting() 比 nil。

// ConfirmTitle 是正在问的确认的标题；没在问为空。
func ConfirmTitle(a *app.App) string {
	if c := a.Win().Confirming(); c != nil {
		return c.Title
	}
	return ""
}

// ConfirmMsg 是正在问的确认的说明；没在问为空。
func ConfirmMsg(a *app.App) string {
	if c := a.Win().Confirming(); c != nil {
		return c.Message
	}
	return ""
}

// ConfirmButton 是正在问的确认的按钮字；没在问为空。
func ConfirmButton(a *app.App) string {
	if c := a.Win().Confirming(); c != nil {
		return c.Button
	}
	return ""
}

// ConfirmDanger 是正在问的确认是危险操作（AskDanger：红按钮）。
func ConfirmDanger(a *app.App) bool {
	c := a.Win().Confirming()
	return c != nil && c.Danger
}

// AlertTitle 是正在显示的提示框的标题；没有为空。
func AlertTitle(a *app.App) string { return a.Win().AlertShown().Title }

// AlertMsg 是正在显示的提示框的说明；没有为空。
func AlertMsg(a *app.App) string { return a.Win().AlertShown().Msg }

// --- 开着的对话框填的东西 ---
//
// 写的几个替测试填输入框（界面上是输入框绑定的字段）：对话框没开时什么都不做。

// SetCloneURL 填克隆对话框的地址。
func SetCloneURL(a *app.App, url string) {
	if d := a.Ops().CloneDlg(); d != nil {
		d.URL = url
	}
}

// SetCloneParent 填克隆对话框的上级目录。
func SetCloneParent(a *app.App, dir string) {
	if d := a.Ops().CloneDlg(); d != nil {
		d.Parent = dir
	}
}

// SetCredUser 填正在问的凭据框的用户名。
func SetCredUser(a *app.App, user string) {
	if c := a.Ops().Cred(); c != nil {
		c.User = user
	}
}

// RefAlsoRemote 是删标签对话框勾着"同时删远程上的"。
func RefAlsoRemote(a *app.App) bool {
	d := a.Ops().RefDlg()
	return d != nil && d.Also
}

// WtDlgDir 是工作树对话框里的目录；没开为空。
func WtDlgDir(a *app.App) string {
	if d := a.Wt().WtDlg(); d != nil {
		return d.Dir
	}
	return ""
}

// WtLossRead 报告移除工作树的对话框是不是看完了里面会丢什么。
func WtLossRead(a *app.App) bool {
	d := a.Wt().WtDlg()
	return d != nil && d.Loss.Read
}

// TreeEditRepo 是文件树里正在新建 / 重命名的那一行所在的仓库；没有输入框为 nil。
func TreeEditRepo(a *app.App) *app.Repo {
	if e := TreeEdit(a); e != nil {
		return e.Repo
	}
	return nil
}

// TreeEditDir 是文件树里新建的输入框放在哪个目录下（仓库内路径，空为仓库根）；没有输入框为空。
func TreeEditDir(a *app.App) string {
	if e := TreeEdit(a); e != nil {
		return e.Dir
	}
	return ""
}

// --- 换给测试的口子：系统外壳（Host）、main 给的钩子（MainHooks）、主线程投递 ---
//
// 测试里不开浏览器、访达、快速查看、系统面板（Start 已换成什么都不做的）；要看开了什么的测试经这里换成记下来的。

// FakeTrash 把"移到废纸篓"换成挪进测试自己的目录，返回的函数给出挪走了哪些。Trash 在后台跑，所以带锁。
func FakeTrash(t testing.TB, a *app.App) func() []string {
	dir := t.TempDir()
	var mu sync.Mutex
	var moved []string
	Host(a).Trash = func(p string) error {
		mu.Lock()
		defer mu.Unlock()
		moved = append(moved, p)
		return os.Rename(p, filepath.Join(dir, strconv.Itoa(len(moved))+"-"+filepath.Base(p)))
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(moved)
	}
}

// OnInFinder 换掉"在访达里显示"。
func OnInFinder(a *app.App, fn func(path string)) { Host(a).InFinder = fn }

// OnOpenURL 换掉"用系统浏览器开网址"。
func OnOpenURL(a *app.App, fn func(url string) error) { Host(a).OpenURL = fn }

// OnPreview 换掉"快速查看"。
func OnPreview(a *app.App, fn func(path string) error) { Host(a).Preview = fn }

// OnOpenDialog 换掉系统的打开面板。
func OnOpenDialog(a *app.App, fn func(mygo.OpenDialogOptions) ([]string, error)) {
	Host(a).OpenDialog = fn
}

// OnShowPath 换掉"用访达 / 默认程序打开目录或文件"。
func OnShowPath(a *app.App, fn func(path string) error) { Host(a).ShowPath = fn }

// SetPointer 换掉"指针在窗口里的哪"（别的应用拖着东西时界面问的）；ok 为假是问不到。
func SetPointer(a *app.App, at wui.Point, ok bool) {
	Host(a).Pointer = func() (wui.Point, bool) { return at, ok }
}

// OnOpenSettings 换掉"打开设置窗口"（main 给的；测试里没有）。
func OnOpenSettings(a *app.App, fn func()) { Main(a).OpenSettings = fn }

// ListedSetting 是命令面板能找到的一项设置：在哪一页、那一页里叫什么、全名（都是中文原文），现在的值（没有一个值的为空）。
type ListedSetting struct{ Page, Label, Name, Value string }

// ListedSettings 是界面给命令面板列的设置（app.Window.OnListSettings）。
func ListedSettings(a *app.App) (out []ListedSetting) {
	for _, r := range a.W.SettingRefs() {
		x := ListedSetting{Page: r.Page, Label: r.Label, Name: r.Name}
		if r.Value != nil {
			x.Value = r.Value()
		}
		out = append(out, x)
	}
	return out
}

// WantedSettings 取走设置窗口下一帧要翻到哪一页（中文原文）；没有为空。
func WantedSettings(a *app.App) string { return a.W.Proc.TakeSetting().Page }

// OnSettings 换掉"外观和语言交给窗口"（main 给的；测试里没有）。
func OnSettings(a *app.App, fn func(s *workspace.Settings)) { Main(a).OnSettings = fn }

// LogDir 是 main 给的日志目录；测试里空。
func LogDir(a *app.App) string { return Main(a).LogDir }

// SetLogDir 假装 main 给了日志目录（关于窗口的按钮、截图用）。
func SetLogDir(a *app.App, dir string) { Main(a).LogDir = dir }

// LastCrash 是 main 给的上次崩溃日志；没有为空。
func LastCrash(a *app.App) string { return Main(a).LastCrash }

// SetLastCrash 假装上次崩溃留下了日志 path（空为没有）。
func SetLastCrash(a *app.App, path string) { Main(a).LastCrash = path }

// SetPoster 换掉窗口往主线程投递的办法（量时间的测试自己排队、自己跑）。
func SetPoster(a *app.App, post func(fn func())) { a.W.Update = post }

// SetUpdateAvailable 换掉自动更新报的"找到的新版本"（Process.Updates 要先装上）。
func SetUpdateAvailable(a *app.App, fn func() string) { a.W.Proc.Updates.Available = fn }
