package ui

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unicode"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 设置窗口（⌘,）：点分组、下拉、开关、输入框改设置，主窗口下一帧就跟上（外观和材质交给窗口、编辑器的缩进和软换行、
// 终端挪到右边），state.json 里马上有；最后换成英文，两个窗口的文案都换掉。
func TestSettingsWindow(t *testing.T) {
	t.Cleanup(func() { i18n.Set("") })
	r0 := testutil.NewRepo(t, "work")
	r0.Write("main.go", "package main\n\nfunc main() {\n\tprintln(\"一行很长很长的字\")\n}\n")
	r0.Commit("初始提交")
	stateDir := t.TempDir()
	a, tt, _ := newUI(t, testutil.Workspace(t, r0.Root), stateDir)
	var themes []string
	uitest.OnSettings(a, func(s *workspace.Settings) { themes = append(themes, s.Theme) })
	opened := 0
	uitest.OnOpenSettings(a, func() { opened++ })
	uitest.SetBottomBar(a, true)

	tt.Key(wui.Cmd, wui.KeyComma)
	if opened != 1 {
		t.Fatalf("⌘, 没打开设置窗口（%d）", opened)
	}
	st := newTester(t, SettingsView(a), 600, 480)
	st.SetLocale(i18n.Locale())
	st.Frame()
	pick := func(current, want string) {
		t.Helper()
		mustClick(t, st, current)
		mustClick(t, st, want)
	}
	saved := func() workspace.Settings {
		t.Helper()
		s, err := uitest.LoadState(stateDir)
		if err != nil {
			t.Fatal(err)
		}
		return s.Settings
	}

	// 外观
	pick("跟随系统", "深色")
	if uitest.Settings(a).Theme != "dark" || len(themes) == 0 || themes[len(themes)-1] != "dark" {
		t.Fatalf("外观 %q，交给窗口的 %q", uitest.Settings(a).Theme, themes)
	}
	// 窗口底默认柔和；纯色存成 flat、通透存成 vibrancy，都马上交给窗口（窗口换材质）；不是通透时没有材质那一项
	n := len(themes)
	pick("柔和", "纯色")
	if uitest.Settings(a).Backdrop != "flat" || saved().Backdrop != "flat" || len(themes) != n+1 {
		t.Fatalf("换成纯色：%q 存的 %q，交给窗口 %d 次", uitest.Settings(a).Backdrop, saved().Backdrop, len(themes)-n)
	}
	if _, ok := st.Find("材质"); ok { // HasText 是子串，窗口底的说明里就有"材质"两个字
		t.Fatalf("不是通透时不该有材质一项：%q", st.Texts())
	}
	n = len(themes)
	pick("纯色", "通透")
	if uitest.Settings(a).Backdrop != "vibrancy" || saved().Backdrop != "vibrancy" || len(themes) != n+1 {
		t.Fatalf("换成通透：%q 存的 %q，交给窗口 %d 次", uitest.Settings(a).Backdrop, saved().Backdrop, len(themes)-n)
	}
	if _, ok := st.Find("材质"); !ok {
		t.Fatal("通透时材质一项该出来")
	}
	// 材质默认侧栏；通透时换了马上交给窗口（窗口 SetVibrancy）、存进 state.json
	n = len(themes)
	pick("侧栏", "菜单")
	if uitest.Settings(a).Material != "menu" || saved().Material != "menu" || len(themes) != n+1 {
		t.Fatalf("换材质：%q 存的 %q，交给窗口 %d 次", uitest.Settings(a).Material, saved().Material, len(themes)-n)
	}
	pick("菜单", "侧栏")
	if uitest.Settings(a).Material != "" || saved().Material != "" {
		t.Fatalf("换回侧栏应存成空：%q", uitest.Settings(a).Material)
	}
	pick("通透", "柔和")
	if uitest.Settings(a).Backdrop != "" || saved().Backdrop != "" {
		t.Fatalf("换回柔和应存成空：%q", uitest.Settings(a).Backdrop)
	}
	// 强调色默认黑；选中行用淡底默认开着，关掉存成 solidSelection
	pick("黑", "青绿")
	if uitest.Settings(a).Accent != "teal" || saved().Accent != "teal" {
		t.Fatalf("换强调色：%q 存的 %q", uitest.Settings(a).Accent, saved().Accent)
	}
	mustClick(t, st, "选中行用淡底")
	if !uitest.Settings(a).SolidSelection || !saved().SolidSelection {
		t.Fatal("关掉选中行用淡底没生效或没存")
	}
	// 跟随系统存实名（外观已经换成深色，"跟随系统"只剩强调色这一个）
	pick("青绿", "跟随系统")
	if uitest.Settings(a).Accent != "system" || saved().Accent != "system" {
		t.Fatalf("跟随系统该存成 system：%q 存的 %q", uitest.Settings(a).Accent, saved().Accent)
	}
	pick("跟随系统", "黑")
	mustClick(t, st, "选中行用淡底")
	if uitest.Settings(a).Accent != "" || uitest.Settings(a).SolidSelection || saved().Accent != "" || saved().SolidSelection {
		t.Fatalf("换回默认应存成空：%q %v", uitest.Settings(a).Accent, uitest.Settings(a).SolidSelection)
	}

	// 编辑器（编辑器、状态栏跟着变见 TestSettingsEditor）：缩进跟文件里用的 → 2 个空格；软换行默认只给文字文件，换成所有文件后 Go 也换行
	mustClick(t, st, "编辑器")
	pick("跟文件里用的", "2 个空格")
	pick("Markdown 和纯文本", "所有文件")
	if s := saved(); s.Indent != "2" || s.Wrap != "all" {
		t.Fatalf("编辑器的设置没存：缩进 %q、软换行 %q", s.Indent, s.Wrap)
	}

	// 文件树：三个开关默认开，关掉存成反过来的 treeNo*，再开回去存成空
	mustClick(t, st, "文件树")
	for _, k := range []struct {
		name string
		v    *bool
	}{
		{"文件树跟随当前文件", &uitest.Settings(a).TreeNoFollow},
		{"合并只有一个子目录的目录", &uitest.Settings(a).TreeNoCompact},
		{"缩进参考线", &uitest.Settings(a).TreeNoGuides},
	} {
		mustClick(t, st, k.name)
		if !*k.v || !reflect.DeepEqual(saved(), *uitest.Settings(a)) {
			t.Fatalf("关掉 %s 没生效或没存", k.name)
		}
		mustClick(t, st, k.name)
		if *k.v || !reflect.DeepEqual(saved(), *uitest.Settings(a)) {
			t.Fatalf("打开 %s 没生效或没存", k.name)
		}
	}
	if !st.HasText("显示被忽略的文件") {
		t.Fatal("显示被忽略的文件应在文件树这一组")
	}

	// 终端挪到右边：主区右边出现调整终端宽度的拖条
	mustClick(t, st, "终端")
	if _, ok := tt.Find("调整终端宽度"); ok {
		t.Fatal("终端在底栏时不该有调整宽度的拖条")
	}
	// 终端页行多：480 高的窗口里"位置"在下面，它后面也还有行，一段段滚到它露出来
	st.Move(300, 300)
	shown := func() bool {
		rc, ok := st.Find("底栏")
		return ok && rc.H > 0 && rc.Y+rc.H <= 480
	}
	for i := 0; i < 40 && !shown(); i++ {
		st.Scroll(300, 300, 0, 60)
		st.Frame()
	}
	if !shown() {
		rc, ok := st.Find("底栏")
		t.Fatalf("滚下去\"位置\"还看不到：%+v %v", rc, ok)
	}
	pick("底栏", "右边")
	tt.Frame()
	if _, ok := tt.Find("调整终端宽度"); !ok {
		t.Fatal("终端挪到右边后应有调整宽度的拖条")
	}

	// Git：拉取方式、作者
	mustClick(t, st, "Git")
	st.Move(300, 300)
	st.Scroll(300, 300, 0, -100000) // 终端页滚到了底，Git 页的行多了以后也跟着滚下去了：滚回顶上
	st.Frame()
	pick("只快进（--ff-only）", "变基（--rebase --autostash）")
	st.Scroll(300, 300, 0, 100000) // 作者在下面
	st.Frame()
	mustClick(t, st, "作者名字")
	st.Type("某人")
	st.Frame()
	if s := *uitest.Settings(a); s.PullMode != "rebase" || s.AuthorName != "某人" {
		t.Fatalf("Git 设置 %q %q", s.PullMode, s.AuthorName)
	}

	if s := saved(); !reflect.DeepEqual(s, *uitest.Settings(a)) {
		t.Fatalf("state.json 里的设置 %+v，要 %+v", s, *uitest.Settings(a))
	}

	// 语言：换成英文，两个窗口的文案下一帧都换
	mustClick(t, st, "语言")
	pick("中文", "English")
	st.Frame()
	tt.Frame()
	if i18n.Lang() != "en" || saved().Lang != "en" {
		t.Fatalf("语言 %q", i18n.Lang())
	}
	for _, s := range []string{"Interface language", "Appearance", "Editor"} {
		if !st.HasText(s) {
			t.Errorf("设置窗口里没有 %q：%q", s, st.Texts())
		}
	}
	if _, ok := tt.Find("Outline"); !ok {
		t.Errorf("主窗口没换成英文：%q", tt.Texts())
	}
}

// 换外观、强调色、语言要重建设置窗口自己：停在原来那一页、滚在原来的地方，键盘还在原来那个控件上；搜着的时候接着搜。
func TestSettingsRebuildKeeps(t *testing.T) {
	t.Cleanup(func() { i18n.Set("") })
	_, ws := testutil.TempRepo(t)
	a, _, _ := newUI(t, ws, "")
	st := newTester(t, SettingsView(a), 640, 420)
	st.SetLocale(i18n.Locale())
	st.Frame()
	set := func(fn func(s *workspace.Settings)) {
		t.Helper()
		uitest.SetSettings(a, fn)
		st.Frame()
		st.Frame()
	}

	// 键盘在哪个控件上（Tester.Focused 按字找，名字是旁边那行字的控件它认不出）
	focused := func(page int, label string) bool { return settingsFormOf(a.W.Proc).focus == strconv.Itoa(page)+label }

	// Git 页滚下去，键盘在“作者名字”里
	mustClick(t, st, "Git")
	st.Move(400, 300)
	st.Scroll(400, 300, 0, 100000)
	st.Frame()
	mustClick(t, st, "作者名字")
	st.Type("某")
	st.Frame()
	at, _ := st.Find("作者名字")
	for what, fn := range map[string]func(s *workspace.Settings){
		"强调色": func(s *workspace.Settings) { s.Accent = "teal" },
		"风格":  func(s *workspace.Settings) { s.Look = "grove" },
	} {
		set(fn)
		if now, ok := st.Find("作者名字"); !ok || now.Y != at.Y {
			t.Errorf("换%s后“作者名字”在 %+v，原来 %+v", what, now, at)
		}
		if !focused(pageGit, "作者名字") {
			t.Errorf("换%s后键盘不在“作者名字”里了", what)
		}
	}
	st.Type("人")
	st.Frame()
	if n := uitest.Settings(a).AuthorName; n != "某人" {
		t.Errorf("重建后接着打字：%q", n)
	}

	// 换语言的那个下拉自己也重建：还在语言页、键盘还在它上面
	mustClick(t, st, "语言")
	mustClick(t, st, "中文")
	mustClick(t, st, "English")
	st.Frame()
	if !st.HasText("Interface language") || !focused(pageLang, "界面语言") {
		t.Errorf("换语言后：键盘在下拉上 %v；%q", focused(pageLang, "界面语言"), st.Texts())
	}

	// 搜着的时候换外观：字还在、键盘还在搜索框
	st.Key(wui.Cmd, wui.KeyF)
	st.Type("font size")
	st.Frame()
	set(func(s *workspace.Settings) { s.Accent = "" })
	if !st.Focused("Search settings") || !st.HasText("Search Results") {
		t.Errorf("搜着的时候换强调色：%q", st.Texts())
	}
}

// 英文界面：主窗口、命令面板、文件树的右键菜单里没有一条界面文案还是中文（仓库里的数据除外）。
func TestEnglishUI(t *testing.T) {
	i18n.Set("en")
	t.Cleanup(func() { i18n.Set("") })
	r0 := testutil.NewRepo(t, "work")
	r0.Write("src/main.go", "package main\n")
	r0.Write("README.md", "# Hello\n")
	r0.Commit("init")
	r0.Write("README.md", "# Hello\n\nchanged\n")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	r := uitest.Repos(a)[0]
	uitest.SetBottomBar(a, true)
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	d := a.Ed().OpenFile(r, "src/main.go", true)
	wait("读文件", func() bool { return !uitest.Loading(d) })

	check := func(where string, texts []string) {
		t.Helper()
		for _, s := range texts {
			// 提交者"测试"是临时仓库的数据，不是界面文案
			if strings.ContainsFunc(strings.ReplaceAll(s, "测试", ""), func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
				t.Errorf("%s还有中文：%q", where, s)
			}
		}
	}
	a.Tree().EnsureFiles(r)
	wait("文件树", func() bool { return uitest.Idle(r)() && uitest.Files(r).Loaded && tt.HasText("README.md") })
	check("主窗口", tt.Texts())
	if !tt.HasText("Filter files") || !tt.HasText("Tab 4") {
		t.Errorf("主窗口没换成英文：%q", tt.Texts())
	}

	mustRightClick := func(s string) {
		t.Helper()
		if err := rightClickRow(tt, s); err != nil { // 文件树的行，见 clickRow
			t.Fatalf("右键 %q: %v", s, err)
		}
		tt.Frame()
		check("右键 "+s+" 的菜单", shownMenu(t, tt))
		if len(shownMenu(t, tt)) == 0 {
			t.Fatalf("右键 %q 没有菜单", s)
		}
		closeMenu(t, tt)
		tt.Frame()
	}
	mustRightClick("src")
	mustRightClick("README.md")

	mustClick(t, tt, "Git")
	wait("Git 栏", func() bool { return tt.HasText("Unstaged") || tt.HasText("Changes") })
	check("Git 栏", tt.Texts())
	mustRightClick("README.md")

	tt.Key(wui.Cmd|wui.Shift, wui.KeyP)
	tt.Frame()
	tt.Type("sett")
	tt.Frame()
	check("命令面板", tt.Texts())
	if !tt.HasText("Settings…") {
		t.Errorf("命令面板里没有 Settings…：%q", tt.Texts())
	}
	tt.Key(0, wui.KeyEscape)
	tt.Frame()
}

// 设置里改缩进、软换行、语言，编辑器和主窗口的状态栏跟着变：main.go 用 Tab → 2 个空格 → 英文。
func TestSettingsEditor(t *testing.T) {
	t.Cleanup(func() { i18n.Set("") })
	r0 := testutil.NewRepo(t, "work")
	r0.Write("main.go", "package main\n\nfunc main() {\n\tprintln(1)\n}\n")
	r0.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	uitest.SetBottomBar(a, true)
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "main.go", true)
	wait("读文件", func() bool { return !uitest.Loading(d) })
	st := newTester(t, SettingsView(a), 600, 480)
	st.Frame()
	mustText(t, tt, "Tab 4")
	mustClick(t, st, "编辑器")
	mustClick(t, st, "跟文件里用的")
	mustClick(t, st, "2 个空格")
	if d.SoftWrap() {
		t.Fatal("Go 文件默认不该软换行")
	}
	mustClick(t, st, "Markdown 和纯文本")
	mustClick(t, st, "所有文件")
	tt.Frame()
	mustText(t, tt, "空格 2")
	if d.TabSize() != 2 || !d.SoftWrap() {
		t.Fatalf("编辑器没跟上：TabSize=%d SoftWrap=%v", d.TabSize(), d.SoftWrap())
	}
	mustClick(t, st, "语言")
	mustClick(t, st, "中文")
	mustClick(t, st, "English")
	tt.Frame()
	mustText(t, tt, "Spaces: 2")
}
