package ui

import (
	"slices"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// 终端配置：设置 → 终端 的“其他配置”表加一行（名字、命令、参数、环境变量），存进 state.json；
// 底栏「+」右键挑这个配置开一个终端：shell 按配置的参数起、环境里有配置的变量，标签名是配置名；⌥点「+」开命令面板的 ">term "。
func TestTermProfileUI(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	state := termState(t, true)
	a, tt, wait := termUI(t, ws, state)
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	readyPane(t, a, tt)

	st := wui.NewTester(SettingsView(a), 640, 640)
	st.SetLocale(i18n.Locale())
	st.Frame()
	mustClick(t, st, "终端")
	mustText(t, st, "其他配置")
	mustClick(t, st, "添加配置")
	if len(uitest.Settings(a).TermProfiles) != 1 {
		t.Fatalf("添加配置后 %d 行", len(uitest.Settings(a).TermProfiles))
	}
	mustText(t, st, "名字和命令都填了才用")
	for _, f := range [][2]string{{"配置的名字", "sh-i"}, {"命令", "sh"}, {"参数", "-i"}, {"环境变量", "PROF_X=hi"}} {
		mustClick(t, st, f[0])
		st.Type(f[1])
		st.Frame()
	}
	want := workspace.TermProfile{Name: "sh-i", Shell: "sh", Args: []string{"-i"}, Env: []string{"PROF_X=hi"}}
	got := uitest.Settings(a).TermProfiles[0]
	if got.Name != want.Name || got.Shell != want.Shell || !slices.Equal(got.Args, want.Args) || !slices.Equal(got.Env, want.Env) {
		t.Fatalf("填好的配置 %+v", got)
	}
	if saved, err := uitest.LoadState(state); err != nil || len(saved.Settings.TermProfiles) != 1 || saved.Settings.TermProfiles[0].Name != "sh-i" {
		t.Fatalf("没存进 state.json：%v %+v", err, saved.Settings.TermProfiles)
	}
	if st.HasText("名字和命令都填了才用") {
		t.Fatal("填好了还提示")
	}

	tt.Frame()
	plus := app.Tip(i18n.T("新建终端"), "term.new")
	mustRightClick(t, tt, plus, "sh-i")
	p := readyPane(t, a, tt)
	if uitest.TermProfile(p) != "sh-i" {
		var labels []string
		for _, tb := range a.Term().TermTabs(r) {
			labels = append(labels, app.TermLabel(r, tb))
		}
		t.Fatalf("右键菜单开的格配置 %q；标签 %q，选中 %d", uitest.TermProfile(p), labels, uitest.TermSel(r))
	}
	mustText(t, tt, "sh-i 2")
	typeLine(t, tt, p, "echo $PROF_X-$((1+1))", "hi-2")

	if err := tt.ClickWith(wui.Alt, plus); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !uitest.PaletteOpen(a) || uitest.PaletteText(a) != ">term " {
		t.Fatalf("⌥点「+」：面板 %v %q", uitest.PaletteOpen(a), uitest.PaletteText(a))
	}
	mustText(t, tt, "默认")
	a.Palette().ClosePalette()
}

// 终端配置的参数、环境变量在别处改了（编辑 JSON、导入，配置个数没变）：表里跟着换，再敲别的框也不拿旧字盖回去。
func TestTermProfileDraftResync(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, _, _ := newUI(t, ws, "")
	s := a.SettingsInput()
	st := wui.NewTester(SettingsView(a), 640, 640)
	st.SetLocale(i18n.Locale())
	st.Frame()
	mustClick(t, st, "终端")
	mustClick(t, st, "添加配置")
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
