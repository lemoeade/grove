package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/version"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是设置（二）：界面缩放（⌘= / ⌘- / ⌘0）、编辑器区的 settings.json 文档、导出 / 导入 / 恢复默认。
// 设置还是 state.json 里的 settings 一份（workspace.Settings），这里只是换几种方式看它、改它。

// ZoomFactor 是界面缩放给 c.SetZoom 的倍数（100% 是 1）。每个窗口（工作台、设置、关于）每帧自己设一次：mygo 的缩放是按窗口的。
func (ps PrefsMod) ZoomFactor() float32 { return float32(ps.a.W.Shared.Settings.ZoomPercent()) / 100 }

// SetZoom 把界面缩放换成 p%（夹到 50–300），所有窗口一起，存进设置；提示一行 "125%"。
// 不走 Clamp：设置窗口里正在填的终端配置不能被它丢掉。
func (ps PrefsMod) SetZoom(p int) {
	ps.a.W.Shared.Settings.SetZoom(p)
	ps.SettingsChanged()
	ps.a.Say(fmt.Sprintf("%d%%", ps.a.W.Shared.Settings.ZoomPercent()))
}

// ZoomIn、ZoomOut 是 ⌘=、⌘-：缩放表里比现在大 / 小的下一档（现在不在表上的，比如设置里填的 105，也是挨着的那档），到头了不动。
func (ps PrefsMod) ZoomIn() {
	cur := ps.a.W.Shared.Settings.ZoomPercent()
	for _, z := range workspace.ZoomSteps {
		if z > cur {
			ps.SetZoom(z)
			return
		}
	}
	ps.SetZoom(cur)
}

func (ps PrefsMod) ZoomOut() {
	cur := ps.a.W.Shared.Settings.ZoomPercent()
	for i := len(workspace.ZoomSteps) - 1; i >= 0; i-- {
		if z := workspace.ZoomSteps[i]; z < cur {
			ps.SetZoom(z)
			return
		}
	}
	ps.SetZoom(cur)
}

// ZoomReset 是 ⌘0：回到 100%（已经是 100% 就不动）。
func (ps PrefsMod) ZoomReset() {
	if ps.Zoomed() {
		ps.SetZoom(100)
	}
}

// Zoomed 是界面缩放不是 100%（⌘0 能用、状态栏有缩放的那一格）。
func (ps PrefsMod) Zoomed() bool { return ps.a.W.Shared.Settings.ZoomPercent() != 100 }

// OpenSettingsDoc 在编辑器区开设置文档（settings.json：全部设置键，零值也写），键盘给它；已经开着就切过去，
// 没改过的按现在的设置重新生成。⌘S 是套用（applySettingsDoc），不写盘。
func (ps PrefsMod) OpenSettingsDoc() {
	text := string(workspace.SettingsJSON(ps.a.W.Shared.Settings))
	if d := ps.a.Ed().reuse(docs.Key{Kind: docs.SettingsDoc}, true); d != nil {
		if !d.Modified() {
			d.SetSettingsText(text)
		}
	} else {
		ps.a.Ed().addDoc(docs.NewSettingsDoc(text), true)
	}
	ps.a.Win().RequestFocus(FocusEditor)
}

// RegenSettingsDoc 是设置文档上面那条的“恢复成现在的设置”：内容换回现在的设置。改了没保存的先问（换了不能撤销）。
func (ps PrefsMod) RegenSettingsDoc(d *docs.Doc) {
	regen := func() {
		d.SetSettingsText(string(workspace.SettingsJSON(ps.a.W.Shared.Settings)))
		ps.a.Say(i18n.T("已换回现在的设置"))
	}
	if !d.Modified() {
		regen()
		return
	}
	ps.a.AskDanger(i18n.T("丢掉设置文档里的改动？"), i18n.T("内容换回现在的设置，这里没保存的改动不能撤销。"), i18n.T("丢掉改动"), regen)
}

// syncSettingsDocs 让没改过的设置文档跟上现在的设置（设置窗口、⌘=、导入改了之后，SettingsChanged 里调）：
// 不然开着一份旧的，改别的键一保存就把刚改的盖回去。改过没保存的不动（保存时整份套上，提示里报改了几项）。
func (ps PrefsMod) syncSettingsDocs() {
	var text string
	for _, d := range ps.a.Ed().AllDocs() {
		if d.Kind == docs.SettingsDoc && !d.Modified() {
			if text == "" {
				text = string(workspace.SettingsJSON(ps.a.W.Shared.Settings))
			}
			d.SetSettingsText(text)
		}
	}
}

// applySettingsDoc 是设置文档的保存（WriteDoc 里分出来的，不写盘）：严格地解（不认识的键、类型不对的值报错、
// 光标跳到出错的地方，什么都不改），Clamp，整份换成它，所有窗口套上、存进 state.json；内容换成规范格式（Clamp 过的），算已保存。
// 值读不懂、被 Clamp 换回默认的键在提示里说出来（不然手写的值悄悄没了，还提示"设置没变"）。
func (ps PrefsMod) applySettingsDoc(d *docs.Doc) error {
	s, err := workspace.ParseSettings([]byte(d.Buf.String()))
	if err != nil {
		var se *workspace.SettingsError
		if errors.As(err, &se) && se.Line > 0 {
			d.JumpTo(docs.Jump{Line: se.Line - 1, Col: se.Col - 1})
		}
		ps.a.Fail(i18n.T("settings.json 不对"), settingsErrText(err))
		return err
	}
	bad := workspace.ClampedKeys(s)
	s.Clamp()
	n := len(workspace.ChangedKeys(ps.a.W.Shared.Settings, s))
	ps.a.W.Shared.Settings = s
	d.SetSettingsText(string(workspace.SettingsJSON(s)))
	if n > 0 {
		ps.SettingsChanged()
	}
	ps.a.Say(i18n.T("设置没变"))
	if n > 0 {
		ps.a.Say(i18n.Tn("已应用 %d 项设置", n))
	}
	if len(bad) > 0 {
		keys := i18n.List(bad)
		ps.a.SayNot(i18n.Tf("%s 的值用不了，换回了默认", keys))
		if n > 0 {
			ps.a.SayNot(i18n.Tn("已应用 %d 项设置；%s 的值用不了，换回了默认", n, keys))
		}
	}
	return nil
}

// settingsErrText 是设置 JSON 出错的那句人话：第几行第几列、哪里不对。
func settingsErrText(err error) error {
	var e *workspace.SettingsError
	if !errors.As(err, &e) {
		return err
	}
	var what string
	switch e.Kind {
	case "unknown":
		what = i18n.Tf("不认识的键“%s”", e.Key)
	case "type":
		what = i18n.Tf("“%s”要的是%s，写的是%s", e.Key, jsonKindName(e.Want), jsonKindName(e.Got))
	case "trailing":
		what = i18n.T("设置对象后面还有别的东西")
	case "notObject":
		what = i18n.T("最外面要是一个 { } 对象")
	default:
		what = i18n.Tf("JSON 写得不对（%s）", e.Msg)
	}
	return humanErr(i18n.Tf("第 %d 行第 %d 列：%s", e.Line, e.Col, what))
}

// jsonKindName 是 SettingsError 的 Want / Got 的名字。
func jsonKindName(k string) string {
	switch k {
	case "string":
		return i18n.T("字符串")
	case "number":
		return i18n.T("数字")
	case "bool":
		return "true / false"
	case "array":
		return i18n.T("列表 [ ]")
	case "object":
		return i18n.T("对象 { }")
	case "null":
		return "null"
	}
	return k
}

// SettingsExport 是导出文件的内容：{"workbench": 版本, "exported": 时间（RFC 3339）, "settings": {全部键}}，两格缩进。
func SettingsExport(s workspace.Settings, now time.Time) []byte {
	ver, _ := json.Marshal(version.App)
	at, _ := json.Marshal(now.Format(time.RFC3339))
	body := strings.ReplaceAll(strings.TrimSuffix(string(workspace.SettingsJSON(s)), "\n"), "\n", "\n  ")
	return []byte("{\n  \"workbench\": " + string(ver) + ",\n  \"exported\": " + string(at) + ",\n  \"settings\": " + body + "\n}\n")
}

// ExportSettings 是"导出设置…"：系统的存储面板（默认 ~/Downloads/grove-settings.json），写全部设置；parent 是面板挂在哪个窗口上
// （设置窗口的 ⋯ 菜单里点的挂设置窗口，命令面板来的挂工作台窗口）。
func (ps PrefsMod) ExportSettings(parent *mygo.Window) {
	def := "grove-settings.json"
	if home, err := os.UserHomeDir(); err == nil {
		def = filepath.Join(home, "Downloads", def)
	}
	data := SettingsExport(ps.a.W.Shared.Settings, time.Now())
	save := ps.a.W.Host.SaveDialog
	// 不挂工作区：面板可能挂在设置窗口上，换了工作区用户选好的文件也照样写
	core.Go(keepScope(ps.a), func(context.Context) (string, error) {
		return save(mygo.SaveDialogOptions{Parent: parent, Title: i18n.T("导出设置"), DefaultPath: def, ButtonLabel: i18n.T("导出"),
			Filters: []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}}, CreateDirectories: true})
	}, func(path string, err error) {
		switch {
		case err != nil:
			ps.a.Fail(i18n.T("导出设置失败"), err)
		case path == "": // 取消了
		default:
			if err := files.WriteAtomic(path, data, 0o600); err != nil {
				ps.a.Fail(i18n.T("导出设置失败"), err)
				return
			}
			ps.a.Say(i18n.Tf("已导出到 %s", files.Tilde(path)))
		}
	})
}

// maxSettingsImportBytes 是导入设置文件的大小上限（4 MiB），防止非普通文件或超大文件耗尽内存。
const maxSettingsImportBytes = 4 << 20

// readSettingsImport 安全读取待导入的设置文件：要求是普通文件且不超过 maxSettingsImportBytes。
func readSettingsImport(path string) ([]byte, error) {
	data, _, err := files.ReadRegular(path, maxSettingsImportBytes)
	if errors.Is(err, files.ErrTooLarge) {
		return nil, errors.New(i18n.Tf("设置文件超过 %d MB", maxSettingsImportBytes>>20))
	}
	return data, err
}

// isCommandSetting 报告设置键 key 是否会执行外部命令或启动程序（导入确认里始终置顶展示并显式警告）。
func isCommandSetting(key string) bool {
	switch key {
	case "shell", "termProfiles", "formatOnSave", "formatters", "lintOnSave", "linters", "languageServers":
		return true
	}
	return false
}

// ImportSettings 是"导入设置…"：系统的打开面板挑一个 JSON（导出的文件；有 "settings" 键的取它，所以整份 state.json 也行，
// 不然整个对象当设置），宽松地读（不认识的键、类型不对的跳过、数出来），Clamp，和现在一样就只提示；不一样先问
// （列出会改的几项、跳过了几个键），确认了整份换成它，提示上有“撤销”。
func (ps PrefsMod) ImportSettings(parent *mygo.Window) {
	open := ps.a.W.Host.OpenDialog
	type picked struct {
		paths []string
		data  []byte
	}
	// 不挂工作区：设置是全局的，面板可能挂在设置窗口上
	core.Go(keepScope(ps.a), func(context.Context) (picked, error) {
		paths, err := open(mygo.OpenDialogOptions{Parent: parent, Title: i18n.T("导入设置"), ButtonLabel: i18n.T("导入"),
			Filters: []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}}})
		var data []byte
		if err == nil && len(paths) > 0 {
			data, err = readSettingsImport(paths[0])
		}
		return picked{paths, data}, err
	}, func(p picked, err error) {
		switch {
		case err != nil:
			ps.a.Fail(i18n.T("导入设置失败"), err)
		case len(p.paths) == 0: // 取消了
		default:
			ps.importSettings(p.data)
		}
	})
}

// importSettings 是 ImportSettings 读到文件之后的那半。
func (ps PrefsMod) importSettings(data []byte) {
	s, ignored, err := workspace.ReadSettingsFile(data)
	if err != nil {
		ps.a.Fail(i18n.T("导入设置失败"), settingsErrText(err))
		return
	}
	s.Clamp()
	changed := workspace.ChangedKeys(ps.a.W.Shared.Settings, s)
	if len(changed) == 0 {
		ps.a.Say(i18n.T("和现在的设置一样"))
		if len(ignored) > 0 {
			ps.a.SayMore(" · " + i18n.Tn("忽略了 %d 个不认识的键", len(ignored)))
		}
		return
	}
	var cmdKeys, otherKeys []string
	for _, k := range changed {
		if isCommandSetting(k) {
			cmdKeys = append(cmdKeys, k)
		} else {
			otherKeys = append(otherKeys, k)
		}
	}
	ordered := append(slices.Clone(cmdKeys), otherKeys...)
	msg := i18n.Tn("会改 %d 项：%s", len(ordered), SettingNames(ordered, max(5, len(cmdKeys))))
	if len(ignored) > 0 {
		msg += i18n.Tn("；忽略了 %d 个不认识的键", len(ignored))
	}
	msg += i18n.T("。现在的设置整份换掉，不合并。")
	if len(cmdKeys) > 0 {
		msg += "\n" + i18n.Tf("注意：包含会执行外部命令的设置（%s），请确认文件来源可信。", SettingNames(cmdKeys, len(cmdKeys)))
	}
	ps.a.askSettings(i18n.T("导入设置？"), msg, i18n.T("导入"), len(cmdKeys) > 0, func() {
		ps.replaceSettings(s, func() string { return i18n.Tn("已导入 %d 项设置", len(changed)) })
	})
}

// ResetSettings 是"恢复默认设置…"：先问（几项会回到默认），确认了整份换成零值（默认），提示上有“撤销”。
func (ps PrefsMod) ResetSettings() {
	n := len(workspace.CustomizedKeys(&ps.a.W.Shared.Settings))
	if n == 0 {
		ps.a.SayNot(i18n.T("已经是默认设置"))
		return
	}
	ps.a.askSettings(i18n.T("恢复默认设置？"), i18n.Tn("%d 项会回到默认，界面语言和缩放也会。", n), i18n.T("恢复默认"), false, func() {
		ps.replaceSettings(workspace.Settings{}, func() string { return i18n.T("已恢复默认设置") })
	})
}

// ResetSetting 把设置键 key 一项放回默认（设置窗口里那一项的“恢复默认”），不问，提示上有“撤销”。表格一样的几项（其他配置、
// 自建的 Git 网站）是整张表。
func (ps PrefsMod) ResetSetting(key string) {
	s := ps.a.W.Shared.Settings
	if !workspace.SettingChanged(&s, key) {
		return
	}
	workspace.ResetSetting(&s, key)
	ps.replaceSettings(s, func() string { return i18n.Tf("“%s”已恢复默认", SettingName(key)) })
}

// ResetPart 是 ResetSetting 只放回一张表里的一行（格式化命令里的一种语言）：name 是它的名字，reset 放回默认，undo 换回来。
func (ps PrefsMod) ResetPart(name string, reset, undo func()) {
	ps.swapSettings(reset, undo, func() string { return i18n.Tf("“%s”已恢复默认", name) })
}

// replaceSettings 把设置整份换成 s，说一句 said；撤销只把这次换掉的几项放回原来的，之后又改过的别的项不动。
func (ps PrefsMod) replaceSettings(s workspace.Settings, said func() string) {
	was := ps.a.W.Shared.Settings
	keys := workspace.ChangedKeys(was, s)
	put := func(from workspace.Settings) func() {
		return func() { workspace.CopySettings(&ps.a.W.Shared.Settings, &from, keys) }
	}
	ps.swapSettings(put(s), put(was), said)
	if len(keys) == 1 && keys[0] == "termDaemon" { // 和拨那个开关一样，说一声开着的终端还没换
		ps.TermDaemonChanged()
	}
}

// swapSettings 用 do 改设置，说一句 said（改完再取：界面语言可能也换了），配上“撤销”，点了用 undo 换回来。
func (ps PrefsMod) swapSettings(do, undo func(), said func() string) {
	do()
	ps.SettingsChanged()
	ps.a.Say(said())
	ps.a.Offer(i18n.T("撤销"), func() {
		undo()
		ps.SettingsChanged()
		ps.a.Say(i18n.T("设置换回来了"))
	})
}

// settingLabels 是设置键（json 名）在导入确认里的名字：设置窗口里那一项的名字，几处同名的（字体、字号）带上是哪一页的。
// SettingName 是设置键 key 在导入确认里的名字（workspace 设置表里的，过了 i18n）；不是设置键的就是键本身。
func SettingName(key string) string {
	if l := workspace.SettingLabel(key); l != "" {
		return i18n.T(l)
	}
	return key
}

// SettingNames 是几个设置键的名字，顿号分开（英文是逗号），最多列 n 个，多的写“等 N 项”。
func SettingNames(keys []string, n int) string {
	names := make([]string, 0, min(len(keys), n))
	for _, k := range keys[:min(len(keys), n)] {
		names = append(names, SettingName(k))
	}
	s := i18n.List(names)
	if len(keys) > n {
		more := i18n.Tn("等 %d 项", len(keys))
		if last := s[len(s)-1]; last < utf8.RuneSelf && last != ' ' && !strings.HasPrefix(more, " ") { // “Shell 等 9 项”：西文和汉字之间空一格
			s += " "
		}
		s += more
	}
	return s
}
