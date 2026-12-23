package ui

import (
	"path/filepath"
	"slices"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/app/problems"
	"github.com/lemoeade/grove/internal/highlight"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/uitest"
)

// 终端配置的参数、环境变量在别处改了（编辑 JSON、导入，配置个数没变）：表里跟着换，再敲别的框也不拿旧字盖回去。
func TestTermProfileDraftResync(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, _, _ := newUI(t, ws, "")
	s := a.SettingsInput()
	st := newTester(t, SettingsView(a), 640, 640)
	st.SetLocale(i18n.Locale())
	st.Frame()
	mustClick(t, st, "终端")
	mustClick(t, st, "添加配置")
	mustClick(t, st, "参数和环境变量") // 参数和环境变量收在后面
	for _, f := range [][2]string{{"配置的名字", "dev"}, {"命令", "sh"}, {"参数", "-i"}, {"环境变量", "OLD=1"}} {
		mustClick(t, st, f[0])
		st.Type(f[1])
		st.Frame()
	}
	// 别处换了参数和环境变量，个数还是一个
	s.SetProfileArgs(0, []string{"-c", "echo a b"})
	s.SetProfileEnv(0, "NEW=2")
	st.Frame()
	value := func(label string) string {
		t.Helper()
		in, ok := st.Access(label)
		if !ok {
			t.Fatalf("没有 %q 框", label)
		}
		return in.Value
	}
	if a, e := value("参数"), value("环境变量"); a != `-c 'echo a b'` || e != "NEW=2" {
		t.Fatalf("表里没跟着换：参数 %q，环境变量 %q", a, e)
	}
	// 再改名字：参数、环境变量还是别处改的
	mustClick(t, st, "配置的名字")
	st.Type("2")
	st.Frame()
	got := uitest.Settings(a).TermProfiles[0]
	if got.Name != "dev2" || !slices.Equal(got.Args, []string{"-c", "echo a b"}) || !slices.Equal(got.Env, []string{"NEW=2"}) {
		t.Fatalf("改名后配置 %+v", got)
	}
	// 敲参数框：边敲边存，字不被重拼（空格、引号照敲的）
	mustClick(t, st, "参数")
	st.Key(wui.Cmd, wui.KeyA)
	st.Type(`-x  "a b" `)
	st.Frame()
	if got := uitest.Settings(a).TermProfiles[0].Args; !slices.Equal(got, []string{"-x", "a b"}) {
		t.Fatalf("敲的参数存成 %q", got)
	}
	if v := value("参数"); v != `-x  "a b" ` {
		t.Fatalf("参数框里的字被重拼了：%q", v)
	}
}

// 格式化表：一种语言一行，改了记进设置、清空回到内置默认；加一种语言、移除。
func TestFormatterTable(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _, _ := newUI(t, ws, "")
	st := newTester(t, SettingsView(a), 600, 1400)
	st.SetLocale(i18n.Locale())
	st.Frame()
	mustClick(t, st, formatPageName)
	mustClick(t, st, "Go 的格式化命令")
	st.Type("goimports")
	st.Frame()
	if got := uitest.Settings(a).Formatters["Go"]; got != "goimports" {
		t.Fatalf("Go 的命令记成 %q", got)
	}
	st.Key(wui.Cmd, wui.KeyA)
	st.Key(0, wui.KeyBackspace)
	st.Frame()
	if got, ok := uitest.Settings(a).Formatters["Go"]; ok {
		t.Fatalf("清空后还记着 %q", got)
	}
	mustClick(t, st, "选一种语言…")
	mustClick(t, st, "Kotlin")
	if v, ok := uitest.Settings(a).Formatters["Kotlin"]; !ok || v != "" || !st.HasText("移除") || !st.HasText("选一种语言…") {
		t.Fatalf("加 Kotlin：%q %v", v, ok)
	}
	mustClick(t, st, "移除")
	if _, ok := uitest.Settings(a).Formatters["Kotlin"]; ok || st.HasText("移除") {
		t.Fatal("移除 Kotlin 没拿掉")
	}
}

// 工作区里有的、改过的语言先列着，别的收在“另外 n 种语言”后面；一种都没有时全列着。
func TestToolTablesFold(t *testing.T) {
	r, other := testutil.NewRepo(t, "work"), testutil.NewRepo(t, "other") // 两个：收着的那个还没读过文件列表
	other.Write("run.py", "print(1)\n")
	other.Commit("init")
	r.Write("cmd/main.go", "package main\n")
	r.Commit("init")
	a, _, wait := newUI(t, testutil.Workspace(t, r.Root, other.Root), "")
	lspLoaded(a, wait)
	if a.Tree().AllListed() {
		t.Fatal("收着的仓库已经读过了，这个测试测不到什么")
	}
	uitest.Settings(a).Formatters = map[string]string{"Lua": "stylua -"}
	st := newTester(t, SettingsView(a), 860, 2400)
	st.SetLocale(i18n.Locale())
	st.Frame()
	mustClick(t, st, formatPageName)
	wait("列出文件", a.Tree().AllListed)
	st.Frame()
	listed := func(want bool, langs ...string) {
		t.Helper()
		for _, l := range langs {
			if shows(st, l+" 的格式化命令") != want {
				t.Errorf("%s 列着是 %v", l, !want)
			}
		}
	}
	listed(true, "Go", "Python", "Lua")
	listed(false, "Rust", "Shell")
	more := i18n.Tn("另外 %d 种语言", len(langclient.FormatterLangs)-3)
	mustClick(t, st, "展开 "+more)
	listed(true, "Go", "Python", "Lua", "Rust", "Shell")
	if shows(st, "Rust 的检查命令") { // 两张表各展开各的
		t.Error("检查那张也展开了")
	}
	mustClick(t, st, "收起 "+more)
	listed(false, "Rust")

	// 搜索时整张表都在找的范围里
	settingsFormOf(a.W.Proc).query.Set("rustfmt")
	st.Frame()
	st.Frame()
	listed(true, "Rust")
}

// 两张表先列的语言名就是编辑器给文件认的那个名字：写错一个，这种语言永远算“工作区里没有”。
func TestToolLangNames(t *testing.T) {
	known := map[string]bool{}
	for _, l := range highlight.Languages() {
		known[text.LanguageName(l)] = true
	}
	for _, l := range slices.Concat(langclient.FormatterLangs, problems.LinterLangs) {
		if !known[l] {
			t.Errorf("没有叫 %q 的语言", l)
		}
	}
}

// 没填作者时框里的灰字是 git 配置里的：几个仓库一样写出来，不一样、没设的说一声。
func TestAuthorPlaceholders(t *testing.T) {
	one, two := testutil.NewRepo(t, "one"), testutil.NewRepo(t, "two")
	for _, r := range []*testutil.Repo{one, two} {
		r.Write("a.txt", "a\n")
		r.Commit("init")
		r.Git("config", "user.name", "Ada")
		r.Git("config", "user.email", filepath.Base(r.Root)+"@example.com")
	}
	a, _, wait := newUI(t, testutil.Workspace(t, one.Root, two.Root), "")
	st := newTester(t, SettingsView(a), 860, 1400)
	st.SetLocale(i18n.Locale())
	st.Frame()
	mustClick(t, st, "Git")
	gray := func(field string) string { n, _ := st.AccessByRole(wui.RoleTextField, field); return n.Placeholder }
	wait("读到作者", func() bool { st.Frame(); return gray("作者名字") == "Ada" })
	if p := gray("作者邮箱"); p != "每个仓库不一样" {
		t.Errorf("两个仓库的邮箱不一样，灰字是 %q", p)
	}
	who := gitAuthor{}
	if who.place(nil) != "" || who.place([]string{""}) != "git 里还没设" {
		t.Errorf("还没读到 %q，没设 %q", who.place(nil), who.place([]string{""}))
	}
}

// 自建的 Git 网站表：加两台主机，改第一台的名字和风格；移掉第一台，第二台顶上来。
func TestWebHostTable(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _, _ := newUI(t, ws, "")
	st := newTester(t, SettingsView(a), 640, 1400)
	st.SetLocale(i18n.Locale())
	st.Frame()
	mustClick(t, st, "Git")
	mustClick(t, st, "添加主机")
	mustClick(t, st, "主机")
	st.Type("Git.One.test")
	st.Frame()
	if h := uitest.Settings(a).WebHosts; len(h) != 1 || h[0].Host != "git.one.test" {
		t.Fatalf("填了主机 %+v", h)
	}
	if in, ok := st.Access("主机"); !ok || in.Value != "git.one.test" {
		t.Fatalf("框里该是存的那个：%q", in.Value)
	}
	mustClick(t, st, "GitLab")
	mustClick(t, st, "Gitea / Forgejo")
	if h := uitest.Settings(a).WebHosts; h[0].Kind != "gitea" {
		t.Fatalf("换了风格 %+v", h)
	}
	mustClick(t, st, "添加主机")
	a.SettingsInput().SetWebHost(1, "git.two.test")
	st.Frame()
	x, ok := st.Find("移除") // 头一个
	if !ok {
		t.Fatal("没有移除按钮")
	}
	st.ClickCount(x.Center(), 1)
	st.ClickCount(x.Center(), 2) // 双击的第二下：第二台已经挪到了鼠标底下，不能跟着没了
	st.Frame()
	if h := uitest.Settings(a).WebHosts; len(h) != 1 || h[0].Host != "git.two.test" {
		t.Fatalf("移掉第一台后 %+v", h)
	}
	if in, ok := st.Access("主机"); !ok || in.Value != "git.two.test" {
		t.Fatalf("移掉第一台后框里是 %q", in.Value)
	}
	st.ClickCount(x.Center(), 1)
	if h := uitest.Settings(a).WebHosts; len(h) != 0 {
		t.Fatalf("再点一次该移掉第二台 %+v", h)
	}
}
