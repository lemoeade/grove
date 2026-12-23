package app

import (
	"context"
	"slices"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/style"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// PrefsMod 是设置模块：设置、settings.json、自定义快捷键。零值不能用：从 App.Prefs() 拿。
type PrefsMod struct{ a *App }

// Prefs 是设置模块：设置、settings.json、自定义快捷键。
func (a *App) Prefs() PrefsMod { return PrefsMod{a} }

// 这个文件是设置（⌘, 的设置窗口）怎么生效。设置窗口每改一项调 SettingsChanged：外观和语言马上换，
// 已经开着的终端换字体、配色和选中即复制（shell、回滚大小、光标闪烁、⌥ 作 Meta 和后台运行新开的终端才用），编辑器的选项每帧从设置里读
// （EditorOptions），拉取方式、提交后推送、作者在下次操作时用，自动保存见 AutoSaveTick。

// SettingsChanged 在设置改了之后调：抄给别的窗口，套到界面和每个窗口的终端上，存进 state.json，窗口都重画。
func (ps PrefsMod) SettingsChanged() {
	for _, o := range ps.a.Space().peers() {
		o.W.Shared.Settings = ps.a.W.Shared.Settings
	}
	ps.ApplySettings()
	for _, o := range ps.a.Space().peers() {
		o.Tree().rowsChanged() // 合并目录的开关
		o.Tree().reloadIgnored()
		o.Tree().reloadExclude()
		o.Hist().dropInlineBlames()
		o.Git().syncShownGroups()
		o.Term().applyLook()
		o.Prefs().syncSettingsDocs()
		o.LSP().LSPCheckSettings() // 语言服务器的开关、命令、空闲时长（langclient）
	}
	ps.a.MarkDirty()
	for _, o := range ps.a.Space().peers() {
		o.W.Update(func() {})
	}
}

// BottomOnRight 是底栏放在右边（设置里的“终端位置”）。
func (ps PrefsMod) BottomOnRight() bool { return ps.a.W.Shared.Settings.TermDock == "right" }

// ToggleBottomDock 把底栏换到右边 / 放回下面；没开着就打开，好看见它在哪。
func (ps PrefsMod) ToggleBottomDock() {
	dock := "right"
	if ps.BottomOnRight() {
		dock = ""
	}
	ps.a.W.Shared.Settings.TermDock = dock
	if !ps.a.W.Lay.BottomBar {
		ps.a.Win().ToggleArea(&ps.a.W.Lay.BottomBar)
	}
	ps.SettingsChanged()
}

// ApplySettings 换语言，把外观和语言交给窗口（main 里给的 OnSettings，套到每个窗口上）；启动时和设置改了之后调。
func (ps PrefsMod) ApplySettings() {
	i18n.Set(ps.a.W.Shared.Settings.Lang)
	if ps.a.W.Main.OnSettings != nil {
		ps.a.W.Main.OnSettings(&ps.a.W.Shared.Settings)
	}
}

// TermFont 是终端的字体：没设就跟编辑器一样的家族，12.5 号。
func (ps PrefsMod) TermFont() terminal.Font {
	s := &ps.a.W.Shared.Settings
	f := terminal.Font{Family: s.TermFont, Size: s.TermSize, LineHeight: 1.1}
	if f.Family == "" {
		f.Family = ps.a.MD().EditorFont().Family
	}
	if f.Size == 0 {
		f.Size = 12.5
	}
	return f
}

// EditorDark 是深色外观里编辑器和终端的底色（VS Code 2026 Dark 的 editor.background）。
var EditorDark = style.Hex("#141517")

// termLight、termDark 是内置的终端配色：mygo 的配色，深色的底换成 EditorDark，终端和编辑器一色（前景色表不动）；
// 查找的命中是灰的（当前那处深一档），和编辑器里一样，不用 Ghostty 默认的橙黄。
// 各只有一份：终端按指针认配色，换了才重新套。
var termLight, termDark = func() (light, dark *terminal.Theme) {
	dark = terminal.DarkTheme()
	dark.Background = EditorDark
	dark.Search, dark.SearchText = style.Hex("#3a3b3f"), style.Hex("#ffffff")
	dark.SearchSelected, dark.SearchSelectedText = style.Hex("#6a6b70"), style.Hex("#ffffff")
	light = terminal.LightTheme()
	light.Search, light.SearchText = style.Hex("#dededf"), light.Foreground
	light.SearchSelected, light.SearchSelectedText = style.Hex("#a8a8ad"), light.Foreground
	return light, dark
}()

// TermTheme 是终端的配色：没设就跟着窗口的浅色 / 深色走（两份都给）；Ghostty 的主题名找不到（主题文件删了）也跟着外观。
func (ps PrefsMod) TermTheme() (theme, dark *terminal.Theme) {
	switch name := ps.a.W.Shared.Settings.TermTheme; name {
	case "":
	case "light":
		return termLight, termLight
	case "dark":
		return termDark, termDark
	default:
		if t, err := terminal.GhosttyTheme(name); err == nil {
			return t, t
		}
	}
	return termLight, termDark
}

// termOptions 是新开的终端用的 shell、字体、配色、回滚大小和光标闪不闪；profile 是终端配置的名字（"" 默认）：
// 有这个配置就跑它的命令、加它的环境，没有（删了）用设置里的 shell。
func (ps PrefsMod) termOptions(o *terminal.Options, profile string) {
	s := &ps.a.W.Shared.Settings
	if pr := s.Profile(profile); pr != nil {
		o.Command = pr.Command()
		o.Env = append(o.Env, pr.Env...)
	} else if cmd := workspace.DefaultShellCommand(s.Shell); len(cmd) > 0 {
		o.Command = cmd
	}
	o.Font = ps.TermFont()
	o.Theme, o.DarkTheme = ps.TermTheme()
	if s.Scrollback > 0 {
		o.Scrollback = s.Scrollback << 20
	}
	o.NoBlink = !s.TermBlink
	o.OptionAsAlt = s.TermOptionAsAlt
	o.CopyOnSelect = ps.copyOnSelect()
}

// copyOnSelect 是设置里的"选中即复制"：开着时终端里选中的字松手就进剪贴板。
func (ps PrefsMod) copyOnSelect() terminal.CopyOnSelect {
	if ps.a.W.Shared.Settings.TermCopyOnSelect {
		return terminal.CopyOnSelectClipboard
	}
	return terminal.CopyOnSelectNone
}

// TermDaemonChanged 在设置里开关"关掉窗口后终端继续在后台运行"之后调：只对新开的终端生效，
// 已经开着的另一种终端提示一句。
func (ps PrefsMod) TermDaemonChanged() {
	on := ps.a.W.Shared.Settings.TermDaemon
	other := 0
	for _, o := range ps.a.Space().peers() {
		other += o.Term().otherDaemonPanes(on)
	}
	switch {
	case other == 0:
	case on:
		ps.a.Say(i18n.T("已经开着的终端重新启动后才会在后台运行"))
	default:
		ps.a.Say(i18n.T("已经开着的终端重新启动后才会在进程内运行"))
	}
}

// PullArgs 是设置里的拉取方式对应的 git 参数：默认只快进。变基的带 --autostash：有没提交的改动时不带它 git 一律拒绝
// （cannot pull with rebase），哪怕改的是不相干的文件；快进和合并只在改到同一个文件时才拒绝，用不着。
func PullArgs(mode string) []string {
	switch mode {
	case "rebase":
		return []string{"pull", "--rebase", "--autostash"}
	case "merge":
		return []string{"pull", "--no-rebase"}
	}
	return []string{"pull", "--ff-only"}
}

// commitArgs 是提交的 git 参数；设置里填了作者（名字和邮箱都要有）就用 --author 换掉 git 配置里的。
func (ps PrefsMod) commitArgs(msg string) []string {
	args := []string{"commit", "-q", "-m", msg}
	if s := &ps.a.W.Shared.Settings; s.AuthorName != "" && s.AuthorEmail != "" {
		args = append(args, "--author="+s.AuthorName+" <"+s.AuthorEmail+">")
	}
	return args
}

// GitAuthor 在后台读各仓库的 git 配置里的作者（只读；一个仓库也没有时读全局的），读到了在主线程上交给 got：名字、邮箱
// 各有哪几种，没设的是空的。设置里没填作者时框里的灰字用它。
func (ps PrefsMod) GitAuthor(got func(names, emails []string)) {
	var roots []string
	for _, r := range ps.a.Ws.Repos {
		if !r.Plain {
			roots = append(roots, r.Root)
		}
	}
	if len(roots) == 0 {
		roots = []string{""}
	}
	core.Go(wsScope(ps.a), func(ctx context.Context) (kinds [2][]string, err error) {
		for _, root := range roots {
			name, email := git.Author(ctx, root)
			for i, v := range [2]string{name, email} {
				if !slices.Contains(kinds[i], v) {
					kinds[i] = append(kinds[i], v)
				}
			}
		}
		return kinds, ctx.Err()
	}, func(kinds [2][]string, err error) {
		if err == nil {
			got(kinds[0], kinds[1])
		}
	})
}

// OnBlur 在窗口切走时调：存标签和展开状态，自动保存是"切走时"就保存改过的文件。
func (ps PrefsMod) OnBlur() {
	ps.a.MarkDirty()
	ps.a.Term().noteTermDirsLater()
	if ps.a.W.Shared.Settings.AutoSave == "blur" {
		for _, d := range ps.a.Ed().LiveDocs() {
			if canAutoSave(d) {
				ps.a.Ed().autoWrite(d, true)
			}
		}
	}
}
