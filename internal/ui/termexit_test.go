package ui

import (
	"os"
	"path/filepath"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// shell 退出：出错的在那一格底下占一条，终端让出位置，不盖住输出；自己敲 exit、按 ⌃D 的那一格关掉（上一条命令失败了也关：
// 那时的退出码是它留下的），键盘给剩下的；最后一个也退了，底栏收起、键盘回编辑器，⌘J 直接开一个新的。
func TestTermExit(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	file := a.Ed().OpenFile(r, "a.txt", true)
	wait("读文件", func() bool { return !uitest.Loading(file) })
	p1 := readyPane(t, a, tt)
	tab := a.Term().CurTermTab(r)
	tt.Key(wui.Cmd, wui.KeyD)
	wait("分屏", func() bool { return len(tab.Panes()) == 2 })
	p2 := readyPane(t, a, tt)

	rows := func(p *app.TermPane) int { _, n := uitest.Term(p).Size(); return n }
	was := rows(p2)
	typeLine(t, tt, p2, "exit 3", "")
	wait("出错退出", func() bool { return uitest.TermExited(p2) })
	settleUI(tt)
	mustText(t, tt, "shell 已退出，退出码 3")
	if now := rows(p2); now >= was || rows(p1) != was {
		t.Errorf("退出的那一格从 %d 行到 %d 行，旁边的 %d 行：该给底下那一条让位置", was, now, rows(p1))
	}
	mustClick(t, tt, "重新启动")
	p2 = readyPane(t, a, tt)
	if uitest.TermExited(p2) || tt.HasText("shell 已退出，退出码 3") || rows(p2) != was {
		t.Fatalf("重新启动后：退出 %v，%d 行（原来 %d）", uitest.TermExited(p2), rows(p2), was)
	}

	typeLine(t, tt, p2, "echo N-$((40+2)); false", "N-42")
	tt.Type("exit")
	tt.Key(0, wui.KeyEnter)
	wait("敲 exit，那一格关掉", func() bool { return len(tab.Panes()) == 1 })
	settleUI(tt)
	if uitest.TermActive(tab) != p1 || !a.Term().TermHasFocus() {
		t.Fatalf("键盘没给剩下的那一格：%v", a.Term().TermHasFocus())
	}
	typeLine(t, tt, p1, "echo N-$((40+2)); false", "N-42")
	tt.Key(wui.Ctrl, wui.KeyD)
	wait("最后一个按 ⌃D 也退了，底栏收起", func() bool { return !uitest.BottomBar(a) })
	settleUI(tt)
	text := uitest.Buf(file).String()
	tt.Type("x")
	tt.Frame()
	if len(uitest.TermTabs(r)) != 0 || uitest.Buf(file).String() == text {
		t.Fatalf("还有 %d 个终端；键盘没回编辑器", len(uitest.TermTabs(r)))
	}
	tt.Key(wui.Cmd, wui.KeyJ)
	settleUI(tt)
	if !uitest.BottomBar(a) || len(uitest.TermTabs(r)) != 1 || !a.Term().TermHasFocus() {
		t.Fatalf("⌘J：底栏开着 %v，%d 个终端，键盘在终端里 %v", uitest.BottomBar(a), len(uitest.TermTabs(r)), a.Term().TermHasFocus())
	}
}

// zsh 里也一样，在应用进程里跑的、在 termd 里跑的都是：右边有提示符、上一条命令失败了，敲 exit、按 ⌃D 都关掉那一格；
// 脚本里的 exit 1 把 shell 带走的留着，看得到它说了什么。
func TestTermExitZsh(t *testing.T) {
	for _, daemon := range []bool{false, true} {
		t.Run(map[bool]string{false: "本地", true: "termd"}[daemon], func(t *testing.T) {
			state := zshState(t, "RPROMPT=12:30\nfalse\n")
			if daemon {
				inProcTermd(t)
				setDaemon(t, state, true)
			}
			root, ws := testutil.TempRepo(t)
			if err := os.WriteFile(filepath.Join(root, "fail.sh"), []byte("echo upload failed\nexit 1\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			a, tt, wait := termUI(t, ws, state)
			r := uitest.Repos(a)[0]
			wait("git status", uitest.Idle(r))
			start := func() *app.TermPane {
				t.Helper()
				a.Win().RequestTermFocus(nil)
				wait("终端起来", func() bool { _, _, p := a.Term().ActivePane(); return p != nil && uitest.Term(p) != nil })
				p := readyPane(t, a, tt)
				if p.Daemon() != daemon {
					t.Fatalf("在 termd 里 %v，该是 %v", p.Daemon(), daemon)
				}
				return p
			}

			p := start()
			tt.Type(". ./fail.sh")
			tt.Key(0, wui.KeyEnter)
			wait("脚本把 shell 带走", func() bool { return uitest.TermExited(p) })
			settleUI(tt)
			mustText(t, tt, "shell 已退出，退出码 1")
			mustClick(t, tt, "重新启动")

			start() // 刚起来，什么都没跑过：.zshrc 最后一条是失败的
			tt.Type("exit")
			tt.Key(0, wui.KeyEnter)
			wait("敲 exit 关掉", func() bool { return len(uitest.TermTabs(r)) == 0 })

			a.Term().NewTerminal(r, "")
			start()
			tt.Key(wui.Ctrl, wui.KeyD)
			wait("按 ⌃D 关掉", func() bool { return len(uitest.TermTabs(r)) == 0 })
		})
	}
}

func settleUI(tt *uitest.Tester) {
	for range 4 {
		tt.Frame()
	}
}

// 分屏时一格的 × 只在指针到了它最上面两行时出来，看下面的输出时不盖住右上角。
func TestPaneCloseNear(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	readyPane(t, a, tt)
	tab := a.Term().CurTermTab(r)
	tt.Key(wui.Cmd, wui.KeyD)
	wait("分屏", func() bool { return len(tab.Panes()) == 2 })
	p := readyPane(t, a, tt)
	wait("认领到 shell 的进程号", func() bool { return p.Job() == "" }) // 没认领到时关它要先问
	in, ok := tt.Find("调整底栏高度")
	if !ok {
		t.Fatal("没有底栏的拖条")
	}
	top := in.Y + in.H/2 + headerHeight // 终端从标题行底下开始
	x := in.X + in.W*3/4
	at := func(y float32) bool {
		tt.Move(x, y)
		settleUI(tt)
		_, ok := tt.Find("关闭这一格")
		return ok
	}
	if at(top + 120) {
		t.Error("指针在中间，× 就出来了")
	}
	if !at(top + 20) {
		t.Error("指针在头两行，× 没出来")
	}
	if at(top + 120) {
		t.Error("指针往下走了，× 还在")
	}
	at(top + 20)
	mustClick(t, tt, "关闭这一格")
	settleUI(tt)
	if n := len(tab.Panes()); n != 1 {
		t.Errorf("点了 × 还有 %d 格", n)
	}
}

// 起不来：原因一句话，下面能重新启动、能去设置的“终端”页。
func TestTermFailed(t *testing.T) {
	_, ws := testutil.TempRepo(t)
	a, tt, wait := termUI(t, ws, termState(t, true))
	opened := ""
	uitest.OnOpenSettings(a, func() { opened = a.W.Proc.TakeSettingsPage() })
	r := uitest.Repos(a)[0]
	wait("git status", uitest.Idle(r))
	uitest.Settings(a).TermProfiles = []workspace.TermProfile{{Name: "bad", Shell: "/no/such/shell"}}
	a.Term().NewTerminalProfile(r, "", "bad")
	settleUI(tt)
	mustText(t, tt, "终端启动失败")
	mustText(t, tt, "找不到 /no/such/shell")
	mustClick(t, tt, "打开设置")
	if opened != termPageName {
		t.Errorf("打开设置翻到了 %q", opened)
	}
	uitest.Settings(a).TermProfiles[0].Shell = "/bin/sh"
	mustClick(t, tt, "重新启动")
	if p := readyPane(t, a, tt); uitest.TermErr(p) != nil {
		t.Errorf("改好了再重新启动还是 %v", uitest.TermErr(p))
	}
}
