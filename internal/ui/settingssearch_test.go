package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 设置窗口的搜索：⌘F 到搜索框；中文、英文都认，名字、说明、分组名都算；标题说一共几项，结果按块分开（“编辑器 › 文字”），
// 左边写着每一组有几项；没有对得上的说一句；搜着的时候点一组就去那一组；Esc 清空，回到原来那一组。
func TestSettingsSearch(t *testing.T) {
	t.Cleanup(func() { i18n.Set("") })
	_, ws := testutil.TempRepo(t)
	a, _, _ := newUI(t, ws, "")
	sv := newTester(t, SettingsView(a), 640, 560)
	sv.SetLocale(i18n.Locale())
	sv.Frame()
	mustText(t, sv, "界面缩放")
	if sv.Focused("搜索设置") {
		t.Fatal("一打开键盘就在搜索框里")
	}
	sv.Key(wui.Cmd, wui.KeyF)
	sv.Frame()
	if !sv.Focused("搜索设置") {
		t.Fatal("⌘F 没到搜索框")
	}
	search := func(q string) {
		t.Helper()
		sv.Key(wui.Cmd, wui.KeyA)
		sv.Type(q)
		sv.Frame()
		sv.Frame()
	}
	// blocks 是结果里有哪几块（“编辑器 › 文字”）
	blocks := func(want ...string) {
		t.Helper()
		var got []string
		for _, x := range sv.Texts() {
			if strings.Contains(x, " › ") {
				got = append(got, x)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("搜出来的块是 %q，要 %q", got, want)
		}
	}
	// hits 是左边那一组写着几项
	hits := func(page string) (n int) {
		t.Helper()
		b, ok := sv.Access(page)
		if _, err := fmt.Sscanf(b.Description, "%d 项", &n); !ok || err != nil || n > 0 && !sv.HasText(strconv.Itoa(n)) {
			t.Fatalf("左边的 %s 写着 %q", page, b.Description)
		}
		return n
	}
	// “字号”在编辑器、终端两组里；外观那组的不在了
	search("字号")
	mustText(t, sv, "“字号”：2 项")
	blocks("编辑器 › 文字", "终端 › 外观")
	if hits("编辑器") != 1 || hits("终端") != 1 || hits("外观") != 0 || sv.HasText("界面缩放") || sv.HasText("缩进") {
		t.Fatalf("搜“字号”：%q", sv.Texts())
	}
	// 英文也认（界面是中文）；说明里的字也算；分组名也算（整组都出来）
	search("Font Size")
	mustText(t, sv, "“Font Size”：2 项")
	blocks("编辑器 › 文字", "终端 › 外观")
	search("回到 100%")
	mustText(t, sv, "界面缩放")
	search("GIT")
	if hits("文件树") == 0 || hits("Git") < 8 { // 文件树那组是“按 Git 状态给文件名着色”
		t.Fatalf("搜 GIT：文件树 %d，Git %d", hits("文件树"), hits("Git"))
	}
	for _, s := range []string{"拉取方式", "提交后推送", "作者邮箱", "按 Git 状态给文件名着色"} {
		mustText(t, sv, s)
	}
	search("后台")
	mustText(t, sv, "关掉窗口后终端继续在后台运行")

	// 没有对得上的；Esc 清空，回到原来那组
	search("zzzz")
	mustText(t, sv, "没有匹配的设置")
	sv.Key(0, wui.KeyEscape)
	sv.Frame()
	if sv.HasText("没有匹配的设置") || !sv.HasText("界面缩放") {
		t.Fatalf("Esc 没清空：%q", sv.Texts())
	}
	// 搜着的时候点侧栏的一组：清掉搜索、去那一组
	sv.Key(wui.Cmd, wui.KeyF)
	search("zzzz")
	mustClick(t, sv, "终端")
	if sv.HasText("没有匹配的设置") || sv.HasText("“zzzz”：0 项") || !sv.HasText("回滚") {
		t.Fatalf("搜着的时候点“终端”没去终端那组：%q", sv.Texts())
	}
	mustClick(t, sv, "外观")
	sv.Key(wui.Cmd, wui.KeyF)

	// 英文界面里搜中文、英文都行
	uitest.Settings(a).Lang = "en"
	a.Prefs().SettingsChanged()
	sv.SetLocale(i18n.Locale())
	sv.Frame()
	sv.Key(wui.Cmd, wui.KeyF)
	search("font size")
	mustText(t, sv, "“font size”: 2 results")
	search("字号")
	mustText(t, sv, "“字号”: 2 results")
	search("nothing like this")
	mustText(t, sv, "No matching settings")
}

// 每种语言一行的格式化表、检查表：开关对上了表不跟着出来；语言名、命令对得上的只出那几行，能就地改；表名对上了是整张表。
// 只看改过的时候只有改过的语言。
func TestSettingsSearchTables(t *testing.T) {
	a, sv, _, _ := settingsWindow(t, 860, 2400)
	s := uitest.Settings(a)
	search := func(q string) {
		settingsFormOf(a.W.Proc).query.Set(q)
		sv.Frame()
		sv.Frame()
	}
	cmd := func(lang string) bool { _, ok := sv.Access(lang + " 的格式化命令"); return ok }
	lint := func(lang string) bool { _, ok := sv.Access(lang + " 的检查命令"); return ok }
	search("保存时")
	mustText(t, sv, "保存时格式化")
	mustText(t, sv, "保存时检查")
	if cmd("Go") || lint("Go") {
		t.Errorf("只有开关对上了，表也出来了：%q", sv.Texts())
	}
	search("prettier") // 默认的命令
	if !cmd("TypeScript") || cmd("Go") || lint("TypeScript") || sv.HasText("添加一种语言") {
		t.Errorf("搜 prettier：%q", sv.Texts())
	}
	search("格式化命令")
	if !cmd("Go") || !cmd("TypeScript") || !sv.HasText("添加一种语言") {
		t.Errorf("搜表名：%q", sv.Texts())
	}

	s.Formatters = map[string]string{"Go": "goimports", "Nim": "nimpretty"}
	a.Prefs().SettingsChanged()
	search("nimpretty")
	if !cmd("Nim") || cmd("Go") {
		t.Errorf("搜自己写的命令：%q", sv.Texts())
	}
	search("")
	settingsFormOf(a.W.Proc).only.Set(true)
	sv.Frame()
	sv.Frame()
	mustText(t, sv, "改过的设置：2 项")
	if !cmd("Go") || !cmd("Nim") || cmd("TypeScript") {
		t.Errorf("只看改过的：%q", sv.Texts())
	}
}

// 界面缩放的键：⌘= ⌘- ⌘0 一次走一档、状态栏多一格显示缩放（100% 时没有）；键盘在终端里也一样，
// 终端自带的字号键（含 ⇧⌘=）让给界面缩放，不会一下走两档。
func TestZoomKeys(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	wait("读完状态", uitest.AllLoaded(a))
	tt.Frame()
	chip := func(p int) bool { _, ok := tt.Find("界面缩放 " + itoa(p) + "%"); return ok }
	if a.Prefs().Zoomed() || chip(100) {
		t.Fatal("一开始就有缩放")
	}
	key := func(mods wui.Modifiers, k wui.Key, want int) {
		t.Helper()
		tt.Key(mods, k)
		wait("缩放", func() bool { return uitest.Settings(a).ZoomPercent() == want })
		tt.Frame()
		tt.Frame()
		if got := uitest.Settings(a).ZoomPercent(); got != want || (want != 100) != chip(want) {
			t.Fatalf("按键后 %d%%（状态栏那格 %v），要 %d%%", got, chip(want), want)
		}
	}
	key(wui.Cmd, wui.KeyEqual, 110)
	key(wui.Cmd, wui.KeyEqual, 125)
	key(wui.Cmd, wui.KeyMinus, 110)
	key(wui.Cmd, wui.Key0, 100)

	// 键盘在终端里
	p := readyPane(t, a, tt)
	key(wui.Cmd, wui.KeyEqual, 110)
	key(wui.Cmd|wui.Shift, wui.KeyEqual, 125)
	key(wui.Cmd, wui.KeyMinus, 110)
	if !a.Term().TermHasFocus() {
		t.Fatal("缩放把键盘从终端拿走了")
	}
	typeLine(t, tt, p, "echo zoom-$((5*5))", "zoom-25")
	key(wui.Cmd, wui.Key0, 100)

	// 状态栏那格的菜单换一档
	key(wui.Cmd, wui.KeyEqual, 110)
	if err := tt.Click("界面缩放 110%"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.Menu() == nil {
		t.Fatal("缩放那格该开弹出菜单")
	}
	if err := chooseMenu(t, tt, "150%"); err != nil {
		t.Fatalf("缩放菜单：%v %q", err, shownMenu(t, tt))
	}
	tt.Frame()
	if uitest.Settings(a).Zoom != 150 || !chip(150) {
		t.Fatalf("菜单选 150%% 后 %d", uitest.Settings(a).Zoom)
	}

	// 设置窗口、关于窗口每帧自己设一次（mygo 的缩放按窗口）：布局用的宽是窗口的 1/1.5
	for name, view := range map[string]func(){"设置窗口": SettingsView(a), "关于窗口": AboutView(a.W.Settings(), a.W.Hooks(), a.W.FromMain(), a.Fail, a.Prefs().ZoomFactor, "", a.W.Proc.CopyText)} {
		var z float32
		var size wui.Reader[wui.Size]
		st := newTester(t, func() {
			c := wui.Current()
			view()
			z = c.Zoom()
			size = c.Size()
		}, 600, 480)
		st.Frame()
		if w := size.Get().Width; z != 1.5 || w != 400 {
			t.Errorf("%s的缩放 %v、布局宽 %v，要 1.5、400", name, z, w)
		}
	}
}

// 设置文档（settings.json）：命令打开在编辑器区（全部键），上面一条说明和“恢复成现在的设置”；改了状态栏说没应用，
// ⌘S 套上（提示改了几项、存进 state.json，内容换成规范格式）；写错了报第几行第几列、光标跳过去、什么都不改；
// 改过的“恢复成现在的设置”先问；没改过的跟着别处改的设置变（⌘=）；⌥⌘S 也是套上；关掉不进 ⇧⌘T。
func TestSettingsDoc(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	stateDir := t.TempDir()
	a, tt, wait := newUI(t, ws, stateDir)
	a.Exec("app.settingsJSON")
	tt.Frame()
	d := a.Ed().CurrentDoc()
	if d == nil || uitest.Kind(d) != docs.SettingsDoc || uitest.Title(d) != "settings.json" || d.Modified() || !a.Win().WantsFocus(app.FocusEditor) && !tt.Focused("settings.json") {
		t.Fatalf("app.settingsJSON 开的是 %+v", d)
	}
	txt := uitest.Text(d)
	if !strings.Contains(txt, "\"editorSize\": 0,") || strings.Count(txt, "\n  \"") != len(workspace.SettingsKeys()) {
		t.Fatalf("设置文档的内容：\n%s", txt)
	}
	mustText(t, tt, "恢复成现在的设置")
	if !d.UsingEd() {
		t.Error("设置文档没用 ged 的编辑器")
	}
	mustText(t, tt, "和现在的设置一样")
	replace := func(old, new string) {
		t.Helper()
		i := strings.Index(uitest.Text(d), old)
		if i < 0 {
			t.Fatalf("设置文档里没有 %q", old)
		}
		uitest.Buf(d).Edit(text.Edit{Start: i, End: i + len(old), Text: new})
		tt.Frame()
	}
	toasted := func(s string) bool { return uitest.Toast(a) == s || tt.HasText(s) } // 画一帧提示就交给窗口了
	save := func() {
		t.Helper()
		uitest.ClearToast(a)
		a.Win().Dismiss(a.Win().Alerting())
		tt.Frame() // 上一次的出错框关掉（开着时它接走 ⌘S）
		tt.Key(wui.Cmd, wui.KeyS)
		tt.Frame()
	}

	// 改两项，⌘S 套上
	replace(`"theme": ""`, `"theme": "dark"`)
	replace(`"wrap": ""`, `"wrap": "all"`)
	mustText(t, tt, "没应用 · ⌘S")
	save()
	if s := *uitest.Settings(a); s.Theme != "dark" || s.Wrap != "all" || d.Modified() || !toasted("已应用 2 项设置") {
		t.Fatalf("⌘S 后：主题 %q 软换行 %q 改过 %v 提示 %q", s.Theme, s.Wrap, d.Modified(), uitest.Toast(a))
	}
	if st, _ := uitest.LoadState(stateDir); st.Settings.Theme != "dark" {
		t.Fatal("套上的设置没存进 state.json")
	}
	// Clamp：读不懂的值换回默认，内容也换成规范的，提示里说是哪个键
	replace(`"editorSize": 0`, `"editorSize": 99`)
	save()
	if uitest.Settings(a).EditorSize != 0 || !strings.Contains(uitest.Text(d), `"editorSize": 0,`) || !toasted("editorSize 的值用不了，换回了默认") || d.Modified() {
		t.Fatalf("超出范围的字号：%v %q", uitest.Settings(a).EditorSize, uitest.Toast(a))
	}

	// 写错了：不认识的键、类型不对、语法错，报行列、光标跳过去、设置不动
	before := *uitest.Settings(a)
	replace("{\n", "{\n  \"colour\": 1,\n")
	save()
	if a.Win().Alerting() == nil || uitest.AlertTitle(a) != "settings.json 不对" || uitest.AlertMsg(a) != "第 2 行第 3 列：不认识的键“colour”" {
		t.Fatalf("不认识的键：%v %q %q", a.Win().Alerting() != nil, uitest.AlertTitle(a), uitest.AlertMsg(a))
	}
	if pos := d.CaretPos(); pos.Line != 1 || pos.Col != 2 || !d.Modified() || len(workspace.ChangedKeys(before, *uitest.Settings(a))) != 0 {
		t.Fatalf("光标 %+v，改过 %v，设置变了 %v", pos, d.Modified(), workspace.ChangedKeys(before, *uitest.Settings(a)))
	}
	replace("  \"colour\": 1,\n", "")
	replace(`"scrollback": 0`, `"scrollback": "很多"`)
	save()
	if a.Win().Alerting() == nil || !strings.HasSuffix(uitest.AlertMsg(a), "“scrollback”要的是数字，写的是字符串") {
		t.Fatalf("类型不对：%q", uitest.AlertMsg(a))
	}

	// 改过的“恢复成现在的设置”先问（红的），确认了换回
	a.Win().Dismiss(a.Win().Alerting())
	tt.Frame()
	mustClick(t, tt, "恢复成现在的设置")
	if a.Win().Confirming() == nil || !uitest.ConfirmDanger(a) || uitest.ConfirmTitle(a) != "丢掉设置文档里的改动？" {
		t.Fatalf("改过的恢复没问：%+v", a.Win().Confirming())
	}
	mustClick(t, tt, "丢掉改动")
	if d.Modified() || !strings.Contains(uitest.Text(d), `"scrollback": 0,`) || !toasted("已换回现在的设置") {
		t.Fatalf("恢复后：改过 %v 提示 %q", d.Modified(), uitest.Toast(a))
	}

	// 没改过的跟着 ⌘= 变；⌥⌘S 也是套上
	tt.Key(wui.Cmd, wui.KeyEqual)
	wait("缩放", func() bool { return uitest.Settings(a).Zoom == 110 })
	if !strings.Contains(uitest.Text(d), `"zoom": 110,`) || d.Modified() {
		t.Fatal("没改过的设置文档没跟上 ⌘=")
	}
	replace(`"zoom": 110`, `"zoom": 150`)
	uitest.ClearToast(a)
	tt.Key(wui.Alt|wui.Cmd, wui.KeyS)
	tt.Frame()
	if uitest.Settings(a).Zoom != 150 || d.Modified() {
		t.Fatalf("⌥⌘S 没套上：%d %v", uitest.Settings(a).Zoom, d.Modified())
	}

	// 再开一次是同一个；关掉不进 ⇧⌘T
	a.Exec("app.settingsJSON")
	n := 0
	for _, x := range a.Ed().AllDocs() {
		if uitest.Kind(x) == docs.SettingsDoc {
			n++
		}
	}
	if n != 1 || a.Ed().CurrentDoc() != d {
		t.Fatalf("再开一次：%d 个设置文档", n)
	}
	a.Ed().CloseDoc(d)
	tt.Frame()
	a.Exec("file.reopen")
	tt.Frame()
	if cur := a.Ed().CurrentDoc(); cur != nil && uitest.Kind(cur) == docs.SettingsDoc {
		t.Fatal("⇧⌘T 把设置文档开回来了")
	}
}
