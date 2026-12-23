package ui

import (
	"slices"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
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
	mustClick(t, st, "格式化")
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

// 网页风格表：加两台主机，改第一台的名字和风格；移掉第一台，第二台顶上来。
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
