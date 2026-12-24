package ui

import (
	"os"
	"slices"
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// keysH 是这些测试里设置窗口的高：快捷键页里“命令面板…”那一行要整个露着，不然点不到。
const keysH = 640

// 设置 → 快捷键：搜到命令面板，选中点“改…”开录键卡片；单按 ⌘ 不算；按 ⌘R 提示和“刷新 Git 状态”冲突，回车写进 keybindings.json，
// 行上换成 ⌘R、有“自定义”，git.refresh 那行写着被谁占了；录着的时候菜单栏不带键。再录 ⌫ 是去掉、Esc 不改、
// 菜单栏“编辑”的键（⌘C 作为命令送来）也录得到；“重置”回到默认。设置的搜索框里也搜得到命令。
func TestKeyRecorder(t *testing.T) {
	r0 := testutil.NewRepo(t, "keys")
	r0.Write("a.txt", "a\n")
	r0.Commit("初始提交")
	a, _, _ := newUI(t, testutil.Workspace(t, r0.Root), "")
	p := a.Prefs().KeybindingsPath()
	t.Cleanup(func() {
		os.Remove(p)
		a.Prefs().LoadKeybindings()
	})
	a.Prefs().LoadKeybindings()
	file := func() string {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	st := newTester(t, SettingsView(a), 720, keysH)
	st.Frame()
	mustClick(t, st, "快捷键")
	if !st.HasText("命令面板…") || !st.HasText("⇧⌘P") {
		t.Fatalf("快捷键页：%q", st.Texts())
	}
	mustClick(t, st, "搜索快捷键")
	st.Type("palette.commands")
	st.Frame()
	if st.HasText("快速打开…") || !st.HasText("命令面板…") {
		t.Fatalf("搜 palette.commands：%q", st.Texts())
	}
	mustClick(t, st, "命令面板…")
	mustClick(t, st, "改…")
	if !st.HasText("按下新的快捷键") || !st.HasText("等你按…") || !a.W.Proc.Keys().Recording() {
		t.Fatalf("录键卡片没开（录着 %v）：%q", a.W.Proc.Keys().Recording(), st.Texts())
	}
	// mygo v0.8 起单按的修饰键也作为按键送来：按 ⌘R 时先到的 ⌘ 不算录了键，更不是"不能用"
	st.CodeDown(wui.Cmd, wui.CodeSuperLeft)
	st.Frame()
	if !st.HasText("等你按…") || st.HasText("这个键不能用") {
		t.Fatalf("单按 ⌘：%q", st.Texts())
	}
	st.Key(wui.Cmd, wui.KeyR)
	st.Frame()
	if !st.HasText("⌘R") || !st.HasText("⌘R — 已被 刷新 Git 状态 用着，保存后它没有快捷键") {
		t.Fatalf("按了 ⌘R：%q", st.Texts())
	}
	st.Key(0, wui.KeyEnter)
	st.Frame()
	st.Frame()
	if st.HasText("等你按…") || st.HasText("按下新的快捷键") || a.W.Proc.Keys().Recording() {
		t.Fatalf("回车该保存并关掉（录着 %v）：%q", a.W.Proc.Keys().Recording(), st.Texts())
	}
	if !strings.Contains(file(), `{"command": "palette.commands", "key": "cmd+r"}`) {
		t.Fatalf("keybindings.json：%q", file())
	}
	if !st.HasText("⌘R") || !st.HasText("自定义") {
		t.Errorf("改了的行：%q", st.Texts())
	}
	if c := app.Find("git.refresh"); uitest.CmdKey(c) != 0 || uitest.CmdShadowed(c) != "palette.commands" {
		t.Errorf("git.refresh 该被顶掉：%v %q", uitest.CmdKey(c), uitest.CmdShadowed(c))
	}

	// 再录：⌘K 是编辑器两段键的第一下，说一声；Esc 不改
	mustClick(t, st, "改…")
	st.Key(wui.Cmd, wui.KeyK)
	st.Frame()
	if !strings.Contains(strings.Join(st.Texts(), "\n"), "条命令的键以它开头，保存后它们没有快捷键") {
		t.Errorf("⌘K 会顶掉编辑器的两段键：%q", st.Texts())
	}
	st.Key(0, wui.KeyEscape)
	st.Frame()
	if st.HasText("等你按…") || uitest.CmdKey(app.Find("palette.commands")) != wui.KeyR {
		t.Fatalf("Esc 该不改就关：%q", st.Texts())
	}
	// 在行上按 ⏎ 开的卡片：手没松时连发的 ⏎ 不是录的键，更不会接着存下
	mustClick(t, st, "命令面板…")
	st.KeyPress(0, wui.KeyEnter)
	st.KeyRepeat(0, wui.KeyEnter)
	st.KeyRepeat(0, wui.KeyEnter)
	st.KeyRelease(0, wui.KeyEnter)
	if !st.HasText("等你按…") || uitest.CmdKey(app.Find("palette.commands")) != wui.KeyR {
		t.Fatalf("按住 ⏎ 开卡片：%v %q", uitest.CmdKey(app.Find("palette.commands")), st.Texts())
	}
	st.Key(0, wui.KeyEscape)
	// 菜单栏“编辑”的 ⌘C 是作为命令送来的
	mustClick(t, st, "改…")
	st.Command("copy")
	st.Frame()
	if !st.HasText("⌘C") || !st.HasText("没有冲突") {
		t.Fatalf("⌘C 作为命令送来：%q", st.Texts())
	}
	// ⌫ 是不要快捷键，点确定
	st.Key(0, wui.KeyBackspace)
	st.Frame()
	if !st.HasText("不要快捷键") || !st.HasText("保存后这条命令没有快捷键") {
		t.Fatalf("按了 ⌫：%q", st.Texts())
	}
	mustClick(t, st, "确定")
	st.Frame()
	if c := app.Find("palette.commands"); uitest.CmdKey(c) != 0 || !strings.Contains(file(), `{"command": "palette.commands", "key": ""}`) {
		t.Fatalf("去掉键：%v %q", uitest.CmdKey(c), file())
	}
	if c := app.Find("git.refresh"); uitest.CmdKey(c) != wui.KeyR {
		t.Errorf("命令面板不占 ⌘R 了，git.refresh 该回来：%v", uitest.CmdKey(c))
	}
	mustClick(t, st, "重置")
	if c := app.Find("palette.commands"); uitest.CmdKey(c) != wui.KeyP || uitest.CmdCustom(c) || file() != "[]\n" {
		t.Errorf("重置：%v custom=%v %q", uitest.CmdKey(c), uitest.CmdCustom(c), file())
	}

	// 设置的搜索框：搜 cmd+shift+p 出命令面板那行
	st2 := newTester(t, SettingsView(a), 720, keysH)
	st2.Frame()
	mustClick(t, st2, "搜索设置")
	st2.Type("cmd+shift+p")
	st2.Frame()
	if !st2.HasText("快捷键") || !st2.HasText("命令面板…") || !st2.HasText("⇧⌘P") {
		t.Errorf("设置搜索里的快捷键：%q", st2.Texts())
	}
}

// 录着键时关了设置窗口（快捷键页的状态跟着窗口没了）：再开设置时不再录着，菜单栏的快捷键还回来。
// 关窗口那一刻的复位在 cmd/workbench（OnClosed），这里测的是再开这条兜底。
func TestKeyRecordingResetOnReopen(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _, _ := newUI(t, ws, "")
	st := newTester(t, SettingsView(a), 720, keysH)
	st.Frame()
	mustClick(t, st, "快捷键")
	mustClick(t, st, "命令面板…")
	mustClick(t, st, "改…")
	if !a.W.Proc.Keys().Recording() {
		t.Fatal("录键卡片没开")
	}
	// 窗口关了：这个 Tester 不再画；再开是新的一份 SettingsView
	st2 := newTester(t, SettingsView(a), 720, keysH)
	st2.Frame()
	if a.W.Proc.Keys().Recording() {
		t.Error("再开设置还录着键，菜单栏的快捷键回不来")
	}
}

// 快捷键页的一行右键：和悬停时一样的三样，加上复制命令名（写 keybindings.json 用）；没改过的不能重置。
func TestKeyRowMenu(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, _, _ := newUI(t, ws, t.TempDir())
	var copied string
	a.W.Proc.CopyText = func(s string) { copied = s }
	st := newTester(t, SettingsView(a), 720, keysH)
	st.Frame()
	mustClick(t, st, "快捷键")
	pick := func(item string) error {
		t.Helper()
		b, ok := st.Find("命令面板…")
		if !ok {
			t.Fatalf("没有“命令面板…”那一行：%q", st.Texts())
		}
		st.RightClickAt(b.X+4, b.Y+b.H/2)
		st.Frame()
		if m := st.Menu(); !slices.Equal(m, []string{"改…", "去掉快捷键", "重置", "-", "复制命令名"}) {
			t.Fatalf("菜单是 %q", m)
		}
		defer st.CloseMenu()
		return chooseMenu(t, st, item)
	}
	if err := pick("重置"); err == nil {
		t.Error("没改过也能重置")
	}
	if err := pick("复制命令名"); err != nil || copied != "palette.commands" {
		t.Errorf("复制了 %q（%v）", copied, err)
	}
	if err := pick("去掉快捷键"); err != nil || app.KeyText("palette.commands") != "" {
		t.Errorf("去掉快捷键：%v，现在是 %q", err, app.KeyText("palette.commands"))
	}
	st.Frame()
	if err := pick("去掉快捷键"); err == nil {
		t.Error("没有键也能去掉")
	}
	if err := pick("重置"); err != nil || app.KeyText("palette.commands") == "" {
		t.Errorf("重置后没有键：%v", err)
	}
	if err := pick("改…"); err != nil || !a.W.Proc.Keys().Recording() {
		t.Errorf("“改…”没开录键卡片：%v", err)
	}
}

// 列表、输入框自己接的键跟着改：提交键换成 ⌥↩ 以后提交框里 ⌘↩ 不提交、⌥↩ 提交（临时仓库）。
func TestKeysFollowCustom(t *testing.T) {
	r0 := testutil.NewRepo(t, "follow")
	r0.Write("a.txt", "a\n")
	r0.Commit("初始提交")
	a, tt, wait := newUI(t, testutil.Workspace(t, r0.Root), "")
	p := a.Prefs().KeybindingsPath()
	t.Cleanup(func() {
		os.Remove(p)
		a.Prefs().LoadKeybindings()
	})
	r := uitest.Repos(a)[0]
	r0.Write("a.txt", "b\n")
	r0.Git("add", "a.txt")
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", func() bool { return uitest.Idle(r)() && uitest.Status(r).Staged == 1 })
	a.Ed().ShowSidebar(workspace.ModeGit)
	a.Git().OpenCommit(r)
	tt.Frame()
	mustClick(t, tt, "提交信息")
	tt.Type("改 a")
	a.Prefs().SetKeybinding(app.Find("commit"), wui.Alt, wui.KeyEnter)
	tt.Frame()
	subject := func() string { return strings.TrimSpace(r0.Git("log", "-1", "--format=%s")) }
	tt.Key(wui.Cmd, wui.KeyEnter)
	tt.Frame()
	wait("队列", uitest.Idle(r))
	if s := subject(); s != "初始提交" {
		t.Fatalf("改了提交键以后 ⌘↩ 不该提交：%q", s)
	}
	tt.Key(wui.Alt, wui.KeyEnter)
	wait("提交", func() bool { tt.Frame(); return uitest.Idle(r)() && subject() != "初始提交" })
	if s := subject(); !strings.HasPrefix(s, "改 a") {
		t.Errorf("⌥↩ 提交的信息：%q", s)
	}
}
