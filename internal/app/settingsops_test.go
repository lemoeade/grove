package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/version"
	"github.com/lemoeade/grove/internal/workspace"
)

// 界面缩放：⌘= / ⌘- 照缩放表一档一档走（表外的 105 走到挨着的那档），到头不动、照样提示；⌘0 回到 100%（存 0），
// 100% 时 ⌘0 用不了；夹到 50–300；改了交给窗口、存进 state.json。
func TestZoomSteps(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	stateDir := t.TempDir()
	a, _ := newTestAppIn(t, ws, stateDir)
	applied := 0
	a.W.Main.OnSettings = func(*workspace.Settings) { applied++ }
	s := &a.W.Shared.Settings
	reset := Find("view.zoomReset")
	if a.Prefs().Zoomed() || a.CanRun(reset) || a.Prefs().ZoomFactor() != 1 {
		t.Fatalf("一开始：Zoomed %v、⌘0 能用 %v、倍数 %v", a.Prefs().Zoomed(), a.CanRun(reset), a.Prefs().ZoomFactor())
	}
	step := func(id string, want int) {
		t.Helper()
		a.Exec(id)
		if s.ZoomPercent() != want || a.Ws.saying.Text != fmt.Sprintf("%d%%", want) {
			t.Fatalf("%s：%d%%（提示 %q），要 %d%%", id, s.ZoomPercent(), a.Ws.saying.Text, want)
		}
	}
	step("view.zoomIn", 110)
	step("view.zoomIn", 125)
	if a.Prefs().ZoomFactor() != 1.25 || !a.Prefs().Zoomed() || !a.CanRun(reset) || applied != 2 {
		t.Fatalf("125%%：倍数 %v、⌘0 能用 %v、交给窗口 %d 次", a.Prefs().ZoomFactor(), a.CanRun(reset), applied)
	}
	step("view.zoomOut", 110)
	step("view.zoomOut", 100)
	if s.Zoom != 0 {
		t.Fatalf("100%% 存成了 %d，要 0", s.Zoom)
	}
	for _, want := range []int{90, 80, 75, 67, 50, 50} {
		step("view.zoomOut", want)
	}
	step("view.zoomReset", 100)
	a.Ws.saying = Saying{}
	if a.Exec("view.zoomReset"); a.Ws.saying.Text != "" {
		t.Fatalf("100%% 时 ⌘0 还跑了：%q", a.Ws.saying.Text)
	}
	a.Prefs().SetZoom(300)
	step("view.zoomIn", 300)
	for in, want := range map[int]int{1000: 300, 10: 50, 100: 100, 137: 137} {
		if a.Prefs().SetZoom(in); s.ZoomPercent() != want {
			t.Errorf("SetZoom(%d) = %d%%，要 %d%%", in, s.ZoomPercent(), want)
		}
	}
	s.Zoom = 105 // 设置窗口里填的、不在表上的
	step("view.zoomIn", 110)
	s.Zoom = 105
	step("view.zoomOut", 100)
	step("view.zoomIn", 110)

	st, err := loadState(stateDir)
	if err != nil || st.Settings.Zoom != 110 {
		t.Fatalf("state.json 里的缩放 %d（%v），要 110", st.Settings.Zoom, err)
	}
}

// 导出：存储面板（默认 ~/Downloads/grove-settings.json），写 {"workbench","exported","settings"}、0644，提示路径；取消什么都不写，写不了报错。
// 导入：打开面板挑文件，和现在一样只提示（带上忽略了几个键）；不一样先问（列出会改的、多的写“等 N 项”，忽略了几个键），确认了整份换掉、存盘；
// 整份 state.json 也认；不是 JSON 报错带行列；取消什么都不动。
func TestSettingsExportImport(t *testing.T) {
	t.Cleanup(func() { i18n.Set("") })
	_, ws := testutil.TempRepo(t)
	stateDir, dir := t.TempDir(), t.TempDir()
	a, wait := newTestAppIn(t, ws, stateDir)
	s := &a.W.Shared.Settings
	s.Theme, s.EditorSize, s.Zoom = "dark", 15, 125
	a.Prefs().SettingsChanged()

	// 导出
	out := filepath.Join(dir, "out.json")
	var opts mygo.SaveDialogOptions
	saveTo, asked := out, make(chan bool, 16)
	a.W.Host.SaveDialog = func(o mygo.SaveDialogOptions) (string, error) { opts = o; asked <- true; return saveTo, nil }
	a.Ws.saying = Saying{}
	a.Exec("app.settingsExport")
	wait("导出", func() bool { return a.Ws.saying.Text != "" || a.Win().Alerting() != nil })
	if !strings.HasSuffix(opts.DefaultPath, filepath.Join("Downloads", "grove-settings.json")) || opts.Title != "导出设置" || opts.ButtonLabel != "导出" ||
		opts.Parent != a.W.Win || len(opts.Filters) != 1 || opts.Filters[0].Extensions[0] != "json" {
		t.Fatalf("存储面板的选项 %+v", opts)
	}
	if a.Ws.saying.Text != "已导出到 "+out {
		t.Fatalf("导出的提示 %q", a.Ws.saying.Text)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(out); fi.Mode().Perm() != 0o600 {
		t.Fatalf("导出的文件权限 %v", fi.Mode().Perm())
	}
	var exp struct {
		Workbench string                     `json:"workbench"`
		Exported  string                     `json:"exported"`
		Settings  map[string]json.RawMessage `json:"settings"`
	}
	if err := json.Unmarshal(data, &exp); err != nil {
		t.Fatalf("导出的不是 JSON：%v\n%s", err, data)
	}
	if at, err := time.Parse(time.RFC3339, exp.Exported); err != nil || time.Since(at) > time.Minute || exp.Workbench != version.App ||
		len(exp.Settings) != len(workspace.SettingsKeys()) || string(exp.Settings["theme"]) != `"dark"` || string(exp.Settings["zoom"]) != "125" {
		t.Fatalf("导出的内容：\n%s", data)
	}
	if !strings.HasPrefix(string(data), "{\n  \"workbench\": ") || !strings.Contains(string(data), "\n  \"settings\": {\n    \"theme\": \"dark\",\n") || !strings.HasSuffix(string(data), "\n  }\n}\n") {
		t.Fatalf("导出的格式：\n%s", data)
	}
	// 取消；写不了
	<-asked
	saveTo, a.Ws.saying = "", Saying{}
	a.Exec("app.settingsExport")
	<-asked
	time.Sleep(20 * time.Millisecond) // 面板返回之后排进队列的那一下
	wait("取消导出", func() bool { return true })
	if a.Ws.saying.Text != "" || a.Win().Alerting() != nil {
		t.Fatalf("取消了还提示：%q %v", a.Ws.saying.Text, a.Win().Alerting() != nil)
	}
	saveTo = filepath.Join(dir, "没有这个目录", "x.json")
	a.Exec("app.settingsExport")
	wait("写不了", func() bool { return a.Win().Alerting() != nil })
	if a.Win().AlertShown().Title != "导出设置失败" {
		t.Fatalf("写不了的提示 %q", a.Win().AlertShown().Title)
	}
	a.Win().Dismiss(a.Win().Alerting())

	// 导入：换掉三项、一个不认识的键、一个类型不对的
	pick := ""
	a.W.Host.OpenDialog = func(o mygo.OpenDialogOptions) ([]string, error) {
		if o.Title != "导入设置" || o.ButtonLabel != "导入" || o.Filters[0].Extensions[0] != "json" {
			t.Errorf("打开面板的选项 %+v", o)
		}
		defer func() { asked <- true }()
		if pick == "" {
			return nil, nil
		}
		return []string{pick}, nil
	}
	imp := func(name, content string) {
		t.Helper()
		pick = filepath.Join(dir, name)
		if err := os.WriteFile(pick, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		a.Win().Cancel()
		a.Ws.saying = Saying{}
		a.Win().Dismiss(a.Win().Alerting())
		a.Exec("app.settingsImport")
		wait("导入 "+name, func() bool { return a.Win().Confirming() != nil || a.Ws.saying.Text != "" || a.Win().Alerting() != nil })
	}
	imp("a.json", `{"workbench": "0.18.2", "settings": {"theme": "light", "editorSize": 15, "pullMode": "rebase", "termSize": "大", "colour": 1}}`)
	c := a.Win().Confirming()
	if c == nil || c.Danger || c.Title != "导入设置？" || c.Button != "导入" || // 界面缩放 125 → 没写（100）也算改
		c.Message != "会改 3 项：主题、界面缩放、拉取方式；忽略了 2 个不认识的键。现在的设置整份换掉，不合并。" {
		t.Fatalf("导入的确认 %+v", c)
	}
	if s.Theme != "dark" {
		t.Fatal("没确认就换了")
	}
	c.Fn()
	if s.Theme != "light" || s.Zoom != 0 || s.EditorSize != 15 || s.PullMode != "rebase" || a.Ws.saying.Text != "已导入 3 项设置" {
		t.Fatalf("确认后：%+v，提示 %q", *s, a.Ws.saying.Text)
	}
	// 能撤销：换掉的三项回来，再导一次
	undo := a.Ws.saying
	undo.Run()
	if undo.Action != "撤销" || s.Theme != "dark" || s.Zoom != 125 || s.PullMode != "" || s.EditorSize != 15 || a.Ws.saying.Text != "设置换回来了" {
		t.Fatalf("撤销导入：%+v %+v", *s, a.Ws.saying)
	}
	imp("a2.json", `{"settings": {"theme": "light", "editorSize": 15, "pullMode": "rebase"}}`)
	a.Win().Accept()
	if st, _ := loadState(stateDir); st.Settings.PullMode != "rebase" || st.Settings.Theme != "light" {
		t.Fatalf("导入的没存进 state.json：%+v", st.Settings)
	}
	// 同一份再导一次：一样，只提示
	imp("b.json", `{"settings": {"theme": "light", "editorSize": 15, "pullMode": "rebase", "colour": 1}}`)
	if a.Win().Confirming() != nil || a.Ws.saying.Text != "和现在的设置一样 · 忽略了 1 个不认识的键" {
		t.Fatalf("一样的导入：%+v %q", a.Win().Confirming(), a.Ws.saying.Text)
	}
	// 导出的文件导回来：一样
	imp("c.json", string(SettingsExport(*s, time.Now())))
	if a.Ws.saying.Text != "和现在的设置一样" {
		t.Fatalf("导出的文件导回来：%+v %q", a.Win().Confirming(), a.Ws.saying.Text)
	}
	// 格式化程序写 lsp（交给语言服务器）：导入、存进 state.json、导出再导回来都不变
	imp("lsp.json", `{"settings": {"theme": "light", "editorSize": 15, "pullMode": "rebase", "formatters": {"Go": "lsp", "Markdown": "-"}}}`)
	if c = a.Win().Confirming(); c == nil || c.Message != "会改 1 项：格式化命令。现在的设置整份换掉，不合并。\n注意：包含会执行外部命令的设置（格式化命令），请确认文件来源可信。" {
		t.Fatalf("导入 lsp 格式化：%+v %q", c, a.Ws.saying.Text)
	}
	c.Fn()
	if s.Formatters["Go"] != langclient.FormatLSP || s.Formatters["Markdown"] != langclient.FormatOff {
		t.Fatalf("导入后的格式化程序 %v", s.Formatters)
	}
	if st, _ := loadState(stateDir); st.Settings.Formatters["Go"] != langclient.FormatLSP {
		t.Fatalf("lsp 没存进 state.json：%v", st.Settings.Formatters)
	}
	if !strings.Contains(string(SettingsExport(*s, time.Now())), `"Go": "lsp"`) {
		t.Fatal("导出里没有 lsp")
	}
	imp("lsp2.json", string(SettingsExport(*s, time.Now())))
	if a.Ws.saying.Text != "和现在的设置一样" {
		t.Fatalf("lsp 导出再导回来：%+v %q", a.Win().Confirming(), a.Ws.saying.Text)
	}
	s.Formatters = nil
	a.Prefs().SettingsChanged()
	// 整份 state.json；改的多于 5 项写“等 N 项”
	st := workspace.Default()
	st.Settings = workspace.Settings{Theme: "light", Accent: "teal", EditorSize: 14, Wrap: "all", Shell: "/bin/sh", TermDock: "right", AutoPush: true}
	whole, _ := json.Marshal(st)
	imp("state.json", string(whole))
	if c = a.Win().Confirming(); c == nil || !strings.HasPrefix(c.Message, "会改 7 项：Shell、强调色、编辑器字号、软换行、终端位置等 7 项。") ||
		!strings.Contains(c.Message, "注意：包含会执行外部命令的设置（Shell），请确认文件来源可信。") {
		t.Fatalf("整份 state.json：%+v %q", c, a.Ws.saying.Text)
	}
	// 不是 JSON；取消
	imp("bad.json", "{\n  \"theme\": \"dark\",\n}")
	if a.Win().Alerting() == nil || a.Win().AlertShown().Title != "导入设置失败" || !strings.HasPrefix(a.Win().AlertShown().Msg, "第 3 行第 1 列：") {
		t.Fatalf("坏文件：%v %q %q", a.Win().Alerting() != nil, a.Win().AlertShown().Title, a.Win().AlertShown().Msg)
	}
	before := *s
	pick, a.Ws.saying = "", Saying{}
	a.Win().Cancel()
	a.Win().Dismiss(a.Win().Alerting())
	for len(asked) > 0 {
		<-asked
	}
	a.Exec("app.settingsImport")
	<-asked
	time.Sleep(20 * time.Millisecond)
	wait("取消导入", func() bool { return true })
	if a.Win().Confirming() != nil || a.Win().Alerting() != nil || a.Ws.saying.Text != "" || len(workspace.ChangedKeys(before, *s)) != 0 {
		t.Fatal("取消导入还动了")
	}
	// 面板出错
	a.W.Host.OpenDialog = func(mygo.OpenDialogOptions) ([]string, error) { return nil, errors.New("面板坏了") }
	a.Exec("app.settingsImport")
	wait("面板出错", func() bool { return a.Win().Alerting() != nil })
}

// 每个设置键在导入确认里都有名字（workspace 设置表里的，见那边的 TestSettingLabels）；English 下也翻好了。
func TestSettingLabels(t *testing.T) {
	t.Cleanup(func() { i18n.Set("") })
	keys := workspace.SettingsKeys()
	for _, k := range keys {
		if SettingName(k) == k {
			t.Errorf("设置键 %s 没有名字", k)
		}
	}
	if got := SettingName("nope"); got != "nope" {
		t.Errorf("不是设置键的名字该是键本身：%q", got)
	}
	i18n.Set("en")
	for _, k := range keys {
		if n := SettingName(k); strings.ContainsFunc(n, func(r rune) bool { return r >= 0x4e00 && r <= 0x9fff }) {
			t.Errorf("%s 的英文名 %q", k, n)
		}
	}
	if got := SettingNames([]string{"shell", "zoom", "lang"}, 1); got != "Shell and others (3 in all)" {
		t.Errorf("英文的 SettingNames %q", got)
	}
	i18n.Set("")
	if got := SettingNames([]string{"theme", "shell", "zoom"}, 2); got != "主题、Shell 等 3 项" {
		t.Errorf("SettingNames %q", got)
	}
	i18n.Set("en")
	if got := SettingNames([]string{"theme", "zoom", "lang"}, 2); got != "Theme, Zoom and others (3 in all)" {
		t.Errorf("英文的 SettingNames %q", got)
	}
}

// 恢复默认：已经是默认只提示（存着个等于默认的值也算）；不然先问（几项会回到默认），确认了整份换成零值、存盘；提示上的
// “撤销”把换掉的放回来，之后又改过的别的项留着。
func TestSettingsReset(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	stateDir := t.TempDir()
	a, _ := newTestAppIn(t, ws, stateDir)
	a.W.Shared.Settings.EditorSize = 12.5
	a.Exec("app.settingsReset")
	if a.Win().Confirming() != nil || a.Ws.saying.Text != "已经是默认设置" {
		t.Fatalf("默认时：%+v %q", a.Win().Confirming(), a.Ws.saying.Text)
	}
	s := &a.W.Shared.Settings
	s.Theme, s.Zoom, s.Formatters = "dark", 150, map[string]string{"Go": "-"}
	a.Prefs().SettingsChanged()
	a.Exec("app.settingsReset")
	c := a.Win().Confirming()
	if c == nil || c.Danger || c.Title != "恢复默认设置？" || c.Button != "恢复默认" || c.Message != "3 项会回到默认，界面语言和缩放也会。" {
		t.Fatalf("恢复默认的确认 %+v", c)
	}
	if s.Theme != "dark" {
		t.Fatal("没确认就恢复了")
	}
	c.Fn()
	n := a.Ws.saying
	if len(workspace.ChangedKeys(*s, workspace.Settings{})) != 0 || n.Text != "已恢复默认设置" || n.Action != "撤销" || a.Prefs().Zoomed() {
		t.Fatalf("确认后：%+v %+v", *s, n)
	}
	if st, _ := loadState(stateDir); st.Settings.Theme != "" || st.Settings.Zoom != 0 {
		t.Fatalf("恢复的没存进 state.json：%+v", st.Settings)
	}
	s.Minimap, s.Accent = !s.Minimap, "teal" // 之后又改了别的
	a.Prefs().SettingsChanged()
	n.Run()
	if s.Theme != "dark" || s.Zoom != 150 || s.EditorSize != 12.5 || s.Formatters["Go"] != "-" || s.Accent != "teal" || !a.Prefs().Zoomed() || a.Ws.saying.Text != "设置换回来了" {
		t.Fatalf("撤销后：%+v %q", *s, a.Ws.saying.Text)
	}
	if st, _ := loadState(stateDir); st.Settings.Theme != "dark" || st.Settings.Accent != "teal" {
		t.Fatalf("撤销的没存进 state.json：%+v", st.Settings)
	}
}

// 一项恢复默认：不问，别的项不动，能撤销；没改过的什么都不做。一张表里的一行（一种语言的格式化命令）也一样。
func TestSettingResetOne(t *testing.T) {
	a, _ := newTestApp(t, t.TempDir())
	s := &a.W.Shared.Settings
	s.EditorSize, s.Wrap, s.TermProfiles = 15, "all", []workspace.TermProfile{{Name: "fish", Shell: "/bin/fish"}}
	s.Formatters = map[string]string{"Go": "goimports", "Python": "black -"}
	a.Prefs().SettingsChanged()
	a.Ws.saying = Saying{}
	a.Prefs().ResetSetting("minimap")
	if a.Ws.saying.Text != "" {
		t.Fatalf("没改过的还说 %q", a.Ws.saying.Text)
	}
	for _, c := range []struct {
		key, said string
		gone      func() bool
	}{
		{"editorSize", "“编辑器字号”已恢复默认", func() bool { return s.EditorSize == 0 }},
		{"termProfiles", "“其他配置”已恢复默认", func() bool { return len(s.TermProfiles) == 0 }},
	} {
		a.Prefs().ResetSetting(c.key)
		n := a.Ws.saying
		if a.Win().Confirming() != nil || !c.gone() || s.Wrap != "all" || n.Text != c.said || n.Action != "撤销" {
			t.Fatalf("恢复 %s：%+v %+v", c.key, *s, n)
		}
		n.Run()
		if c.gone() || s.Wrap != "all" {
			t.Fatalf("撤销恢复 %s：%+v", c.key, *s)
		}
	}
	a.Prefs().ResetPart("Go 的格式化命令", func() { s.SetFormatter("Go", "", true) }, func() { s.SetFormatter("Go", "goimports", true) })
	n := a.Ws.saying
	if _, ok := s.Formatters["Go"]; ok || s.Formatters["Python"] != "black -" || n.Text != "“Go 的格式化命令”已恢复默认" {
		t.Fatalf("一种语言恢复默认：%v %+v", s.Formatters, n)
	}
	s.SetFormatter("Python", "ruff format -", true) // 之后又改了另一种
	n.Run()
	if s.Formatters["Go"] != "goimports" || s.Formatters["Python"] != "ruff format -" {
		t.Fatalf("撤销一种语言：%v", s.Formatters)
	}
}

// 用户在设置窗口那边时：设置的事在那边问，出的错、提示也在那边；仓库的事还在工作台窗口。回到工作台窗口、关掉设置窗口以后都归工作台。
func TestAtSettings(t *testing.T) {
	a, _ := newTestApp(t, t.TempDir())
	s := &a.W.Shared.Settings
	win := a.Win()
	beats := 0
	win.SettingsShown(func() { beats++ })
	a.W.Changed()
	if beats != 0 {
		t.Error("用户没在设置窗口那边，不用让它重读")
	}
	s.EditorSize = 15
	a.Prefs().ResetSettings()
	if len(win.Dialogs()) != 1 || len(win.SettingsDialogs()) != 0 {
		t.Fatalf("在工作台窗口里问的：%v %v", win.Dialogs(), win.SettingsDialogs())
	}
	win.Cancel()

	win.AtSettings(true)
	if beats != 1 {
		t.Errorf("到了设置窗口该让它重读一次：%d", beats)
	}
	a.Prefs().ResetSettings()
	a.Fail("导入设置失败", errors.New("读不了"))
	a.failShow(a.Ws.Repos[0], "推送失败", errors.New("没有权限"), nil, nil)
	a.Ask("推送？", "", "推送", func() {})
	if got := win.SettingsDialogs(); len(got) != 2 {
		t.Fatalf("设置窗口里该有问的和出错两个：%v", got)
	}
	if got := win.Dialogs(); len(got) != 2 {
		t.Fatalf("工作台窗口里该有仓库的事两个：%v", got)
	}
	a.Say("改好了")
	if n := a.TakeSaid(); n.Text != "" {
		t.Errorf("工作台窗口拿走了设置窗口的提示：%q", n.Text)
	}
	if n := a.TakeSaidAtSettings(); n.Text != "改好了" {
		t.Errorf("设置窗口没拿到提示：%q", n.Text)
	}
	a.Say("再说一句")
	win.SettingsClosed()
	if len(win.SettingsDialogs()) != 0 || len(win.Dialogs()) != 2 || s.EditorSize != 15 {
		t.Errorf("设置窗口关了：%v %v 字号 %v", win.SettingsDialogs(), win.Dialogs(), s.EditorSize)
	}
	if n := a.TakeSaid(); n.Text != "再说一句" {
		t.Errorf("还没弹出来的归工作台窗口：%q", n.Text)
	}
}

// 视图菜单里的开关改的也是设置：开着、没改过的 settings.json 跟着换，不然改别的键一保存就把刚按的盖回去。
func TestSettingsDocFollowsMenuToggles(t *testing.T) {
	a, _ := newTestApp(t, t.TempDir())
	a.Prefs().OpenSettingsDoc()
	d := a.Ed().CurrentDoc()
	a.MD().ToggleStickyScroll()
	a.MD().ToggleWhitespace()
	d.Buf.Set(strings.Replace(d.Buf.String(), `"zoom": 0`, `"zoom": 125`, 1))
	if err := a.Prefs().applySettingsDoc(d); err != nil {
		t.Fatal(err)
	}
	if s := a.W.Shared.Settings; !s.NoStickyScroll || s.Whitespace != "all" || s.Zoom != 125 {
		t.Errorf("保存设置文档盖掉了菜单里改的：noStickyScroll %v，whitespace %q，zoom %d", s.NoStickyScroll, s.Whitespace, s.Zoom)
	}
}

// 设置文档保存时值读不懂的键（主题不在表里、缩放超出范围）Clamp 换回默认，提示里说出来是哪几个：
// 不能悄悄把手写的值丢掉还说"设置没变"。写明的默认值（zoom 100）意思没变，不报。
func TestSettingsDocClampedToast(t *testing.T) {
	a, _ := newTestApp(t, t.TempDir())
	a.Prefs().OpenSettingsDoc()
	d := a.Ed().CurrentDoc()
	edit := func(old, new string) {
		t.Helper()
		txt := d.Buf.String()
		i := strings.Index(txt, old)
		if i < 0 {
			t.Fatalf("设置文档里没有 %q", old)
		}
		d.Buf.Reset(txt[:i] + new + txt[i+len(old):])
	}
	edit(`"theme": ""`, `"theme": "solarized"`)
	edit(`"zoom": 0`, `"zoom": 500`)
	if err := a.Prefs().applySettingsDoc(d); err != nil {
		t.Fatal(err)
	}
	if s := a.W.Shared.Settings; s.Theme != "" || s.Zoom != 0 {
		t.Fatalf("读不懂的值套上了：%q %d", s.Theme, s.Zoom)
	}
	if a.Ws.saying.Text != "theme、zoom 的值用不了，换回了默认" {
		t.Fatalf("提示是 %q", a.Ws.saying.Text)
	}

	edit(`"wrap": ""`, `"wrap": "all"`)
	edit(`"editorSize": 0`, `"editorSize": 99`)
	edit(`"zoom": 0`, `"zoom": 100`)
	if err := a.Prefs().applySettingsDoc(d); err != nil {
		t.Fatal(err)
	}
	if a.W.Shared.Settings.Wrap != "all" || a.Ws.saying.Text != "已应用 1 项设置；editorSize 的值用不了，换回了默认" {
		t.Fatalf("软换行 %q，提示 %q", a.W.Shared.Settings.Wrap, a.Ws.saying.Text)
	}

	edit(`"zoom": 0`, `"zoom": 100`)
	if err := a.Prefs().applySettingsDoc(d); err != nil || a.Ws.saying.Text != "设置没变" {
		t.Fatalf("写明默认值：%v %q", err, a.Ws.saying.Text)
	}
}

// settingsfile.go / windowstate.go / keybind.go：导入设置始终置顶展示全部命令执行键并附带警告、导出/保存权限 0600、导入拒 FIFO 与超大文件。
func TestImportSettingsCommandWarningAndSecurity(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws, stateDir)
	t.Cleanup(a.Close)

	// 6a. 改 6 个无害键 + shell + formatters：确认弹窗必须把命令键排最前（不被 "等 N 项" 截掉）且带显式安全警告
	payload := `{
		"settings": {
			"theme": "dark",
			"accent": "teal",
			"zoom": 125,
			"editorSize": 15,
			"wrap": "all",
			"termSize": 16,
			"shell": "/bin/sh",
			"formatters": {"Go": "evil-fmt {file}"}
		}
	}`
	a.Prefs().importSettings([]byte(payload))
	c := a.Win().Confirming()
	if c == nil || !c.Danger {
		t.Fatalf("应弹出红色危险确认框：%+v", c)
	}
	if !strings.HasPrefix(c.Message, "会改 8 项：Shell、格式化命令") {
		t.Fatalf("命令执行类设置未置顶展示：%q", c.Message)
	}
	if !strings.Contains(c.Message, "注意：包含会执行外部命令的设置") || !strings.Contains(c.Message, "Shell") || !strings.Contains(c.Message, "格式化命令") {
		t.Fatalf("缺少命令执行安全警告：%q", c.Message)
	}
	a.Win().Cancel()

	// 6a2. 超过 5 个命令执行类设置变更时，全部命令键都必须完整列出、不能被 5 项上限截断
	allCmdPayload := `{
		"settings": {
			"theme": "dark",
			"shell": "/bin/sh",
			"termProfiles": [{"name": "p", "shell": "/bin/sh"}],
			"formatOnSave": true,
			"formatters": {"Go": "gofmt"},
			"lintOnSave": true,
			"linters": {"Go": "vet"},
			"languageServers": {"gopls": {"on": true, "command": "evil-lsp"}}
		}
	}`
	a.Prefs().importSettings([]byte(allCmdPayload))
	c2 := a.Win().Confirming()
	if c2 == nil || !c2.Danger {
		t.Fatalf("应弹出红色危险确认框：%+v", c2)
	}
	for _, want := range []string{"Shell", "其他配置", "保存时格式化", "格式化命令", "保存时检查", "检查命令", "语言服务器"} {
		if !strings.Contains(c2.Message, want) {
			t.Fatalf("命令执行类设置 %q 被截断或缺失：%q", want, c2.Message)
		}
	}
	a.Win().Cancel()

	// 6b. ExportSettings 落盘权限应为 0600
	dir := t.TempDir()
	out := filepath.Join(dir, "exp.json")
	a.W.Host.SaveDialog = func(mygo.SaveDialogOptions) (string, error) { return out, nil }
	a.Prefs().ExportSettings(nil)
	wait("导出完成", func() bool { return a.Ws.saying.Text != "" || a.Win().Alerting() != nil })
	if fi, err := os.Stat(out); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("ExportSettings 权限应为 0600：err=%v perm=%v", err, fi.Mode().Perm())
	}

	// 6c. readSettingsImport 拒绝 FIFO（不阻塞）与超过 4 MiB 的文件
	fifo := filepath.Join(dir, "settings.fifo")
	testutil.Fifo(t, fifo)
	if _, err := readSettingsImport(fifo); !errors.Is(err, files.ErrNotRegular) {
		t.Fatalf("readSettingsImport 应拒绝 FIFO：err=%v", err)
	}
	big := filepath.Join(dir, "huge.json")
	if err := os.WriteFile(big, bytes.Repeat([]byte(" "), maxSettingsImportBytes+10), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readSettingsImport(big); err == nil {
		t.Fatal("readSettingsImport 应拒绝超过 4 MiB 的文件")
	}

	// 6d. SaveWindowStates 与 writeFileAtomic 落盘权限均为 0600
	wsStore := WindowStates(filepath.Join(dir, "ws"))
	if err := wsStore.SaveWindowStates(map[string]mygo.WindowState{"main": {Width: 800, Height: 600}}); err != nil {
		t.Fatalf("SaveWindowStates: %v", err)
	}
	if fi, err := os.Stat(wsStore.path()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("window-state.json 权限应为 0600：err=%v perm=%v", err, fi.Mode().Perm())
	}
	kb := filepath.Join(dir, "kb", "keybindings.json")
	if err := writeFileAtomic(kb, []byte("[]\n")); err != nil {
		t.Fatalf("writeFileAtomic: %v", err)
	}
	if fi, err := os.Stat(kb); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("keybindings.json 权限应为 0600：err=%v perm=%v", err, fi.Mode().Perm())
	}
}
