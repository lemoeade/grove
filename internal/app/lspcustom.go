package app

import (
	"errors"
	"maps"
	"strings"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是设置页加、改、删自定义语言服务器（langserver.Custom）用的：检查（langserver.ValidateCustom，加上设置自己的限制），
// 换一张新的 Settings.LangServers 表（窗口间共用，不能就地改），SettingsChanged 让所有窗口跟着、存进 state.json。
// 进程不在这里停：生效集合变了，Manager.SetSpecs 停掉去掉的、改了的服务器（lspHub.apply）。
//
// 自定义服务器只从这里（设置窗口）、设置 JSON（编辑、导入）和 state.json 来；工作区文件、仓库里的文件都定义不了它。
// 它和内置的一样走 Manager：只在开着、打开了它管的扩展名的文件时起，每个仓库一个进程（Spec.Folders 为 false）；
// 不执行它的任何命令（Spec.EditCommands 为空），改名、代码操作、格式化的改动走和内置的一样的检查和预览。

// 设置自己的限制（langserver.ValidateCustom 不管的）。
var (
	ErrLSPCommandLong = errors.New("lsp: 命令太长或带换行")
	ErrLSPTooMany     = errors.New("lsp: 语言服务器的设置太多了")
	ErrLSPNoCustom    = errors.New("lsp: 没有这个自定义服务器")
)

// LSPAddCustom 加一个自定义服务器 c，on 为 true 时加上就开着（打开它管的文件时才起）。c 不对时返回具体的错误
// （*langserver.CustomError 或上面的 ErrLSP…，LSPCustomErrorText 给界面看），什么都不存。
func (lm LSPMod) LSPAddCustom(c langserver.Custom, on bool) error {
	name, e, err := lm.lspCheckCustom(c, "")
	if err != nil {
		return err
	}
	e.On = on
	if err := lm.lspPutCustom("", name, e); err != nil {
		return err
	}
	lm.a.Ws.Toast = i18n.Tf("已添加语言服务器 %s", name)
	return nil
}

// LSPEditCustom 把名为 name 的自定义服务器改成 c（可以改名；开关不变）。改了的服务器的进程停掉，下次按新的样子起。
// c 不对、name 不是自定义服务器时返回错误，什么都不改。
func (lm LSPMod) LSPEditCustom(name string, c langserver.Custom) error {
	old, ok := lm.a.W.Shared.Settings.LangServers[name]
	if !ok || !workspace.IsCustomServer(name, old) {
		return &langserver.CustomError{Err: ErrLSPNoCustom, Value: name}
	}
	to, e, err := lm.lspCheckCustom(c, name)
	if err != nil {
		return err
	}
	e.On = old.On
	if to == name && e.Equal(old) {
		return nil
	}
	if err := lm.lspPutCustom(name, to, e); err != nil {
		return err
	}
	lm.a.Ws.Toast = i18n.Tf("已保存语言服务器 %s", to)
	return nil
}

// LSPRemoveCustom 去掉名为 name 的自定义服务器（它的进程停掉、问题清掉）。name 不是自定义服务器时返回错误。
func (lm LSPMod) LSPRemoveCustom(name string) error {
	s := &lm.a.W.Shared.Settings
	if !workspace.IsCustomServer(name, s.LangServers[name]) {
		return &langserver.CustomError{Err: ErrLSPNoCustom, Value: name}
	}
	m := maps.Clone(s.LangServers)
	delete(m, name)
	if len(m) == 0 {
		m = nil
	}
	s.LangServers = m
	lm.prefs().SettingsChanged()
	lm.a.Ws.Toast = i18n.Tf("已移除语言服务器 %s", name)
	return nil
}

// lspCheckCustom 检查要存的 c（old 是正在改的那个的名字，加的时候为空）：整理好（名字、命令去掉前后空白，扩展名
// 小写去重），过 langserver.ValidateCustom，再看命令的长度、和别的自定义服务器重名（不分大小写）、设置的个数。
func (lm LSPMod) lspCheckCustom(c langserver.Custom, old string) (string, workspace.LangServer, error) {
	name := strings.TrimSpace(c.Name)
	e := workspace.LangServer{Cmd: strings.TrimSpace(c.Command), Exts: workspace.NormExts(c.Exts), LangID: strings.TrimSpace(c.LangID)}
	if err := langserver.Check(e.Custom(name)); err != nil {
		return "", e, err
	}
	if len(e.Cmd) > workspace.MaxLangServerCmd || strings.ContainsAny(e.Cmd, "\x00\r\n") {
		return "", e, &langserver.CustomError{Err: ErrLSPCommandLong}
	}
	set := lm.a.W.Shared.Settings.LangServers
	for k, v := range set {
		if k != old && strings.EqualFold(k, name) && workspace.IsCustomServer(k, v) {
			return "", e, &langserver.CustomError{Err: langserver.ErrCustomNameDup, Value: name}
		}
	}
	n := len(set)
	if _, renamed := set[old]; renamed && old != "" {
		n-- // 改名：旧名字那项会拿掉，个数不变
	}
	if _, there := set[name]; !there && n >= workspace.MaxLangServers {
		return "", e, &langserver.CustomError{Err: ErrLSPTooMany}
	}
	return name, e, nil
}

// lspPutCustom 把 old（为空是新加的）换成 name → e，换一张新表、过一遍 Clamp，让所有窗口跟着。
func (lm LSPMod) lspPutCustom(old, name string, e workspace.LangServer) error {
	s := &lm.a.W.Shared.Settings
	m := maps.Clone(s.LangServers)
	if m == nil {
		m = map[string]workspace.LangServer{}
	}
	if old != "" {
		delete(m, old)
	}
	m[name] = e
	m = workspace.ClampLangServers(m)
	if got, ok := m[name]; !ok || !got.Equal(e) {
		return &langserver.CustomError{Err: ErrLSPTooMany} // 检查过了，只剩个数超了被 Clamp 挤掉这一种
	}
	s.LangServers = m
	lm.prefs().SettingsChanged()
	return nil
}

// LSPCustomErrorText 是 LSPAddCustom / LSPEditCustom 的错误给人看的样子（已经过 i18n）。
func LSPCustomErrorText(err error) string {
	if err == nil {
		return ""
	}
	v := ""
	var ce *langserver.CustomError
	if errors.As(err, &ce) {
		v = ce.Value
	}
	switch {
	case errors.Is(err, langserver.ErrCustomName):
		return i18n.T("名字不能空着")
	case errors.Is(err, langserver.ErrCustomNameBuiltin):
		return i18n.Tf("“%s”是内置语言服务器的名字，换一个", v)
	case errors.Is(err, langserver.ErrCustomNameDup):
		return i18n.Tf("已经有叫“%s”的自定义服务器了", v)
	case errors.Is(err, langserver.ErrCustomNameBad):
		return i18n.Tn("名字最多 %d 个字符，不能带控制字符", langserver.MaxCustomName)
	case errors.Is(err, langserver.ErrCustomCommand):
		return i18n.T("命令不能空着")
	case errors.Is(err, langserver.ErrCustomProgram):
		return i18n.Tf("程序带路径时要写绝对路径：%s", v)
	case errors.Is(err, langserver.ErrCustomNoExt):
		return i18n.T("至少填一个扩展名，如 .zig")
	case errors.Is(err, langserver.ErrCustomTooManyExts):
		return i18n.Tn("扩展名最多 %d 个", langserver.MaxCustomExts)
	case errors.Is(err, langserver.ErrCustomExtDot):
		return i18n.Tf("扩展名要以点开头：%s", v)
	case errors.Is(err, langserver.ErrCustomExtSep):
		return i18n.Tf("扩展名里不能有 / 或 \\：%s", v)
	case errors.Is(err, langserver.ErrCustomExtLong):
		return i18n.Tn("扩展名最长 %d 个字节：%s", langserver.MaxCustomExt, v)
	case errors.Is(err, langserver.ErrCustomExtBad):
		return i18n.Tf("扩展名只能有一个点，不能有空白：%s", v)
	case errors.Is(err, langserver.ErrCustomLangID):
		return i18n.Tf("languageId 只能用字母、数字和 . _ + -：%s", v)
	case errors.Is(err, ErrLSPCommandLong):
		return i18n.Tn("命令最长 %d 个字节，不能换行", workspace.MaxLangServerCmd)
	case errors.Is(err, ErrLSPTooMany):
		return i18n.Tf("语言服务器的设置最多 %d 项", workspace.MaxLangServers)
	case errors.Is(err, ErrLSPNoCustom):
		return i18n.Tf("没有叫“%s”的自定义服务器", v)
	}
	return err.Error()
}
