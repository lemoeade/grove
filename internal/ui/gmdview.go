package ui

import (
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/gmd"
	"github.com/lemoeade/grove/internal/i18n"
)

// mdShow 画一段 Markdown（Grove 自己的 internal/gmd 视图）。
func mdShow(c *wui.Context, src string, o *gmd.Options) wui.Element {
	return gmd.View(c, src, o)
}

// mdStringsFor 按窗口与当前界面语言缓存 gmd 视图里的几句文案，避免稳态帧每帧查翻译表。
func mdStringsFor(win *winState) gmd.Strings {
	lang := i18n.Lang()
	if win != nil && win.mdStrReady && win.mdStrLang == lang {
		return win.mdStr
	}
	s := gmd.Strings{
		Copy:           i18n.T("复制"),
		Copied:         i18n.T("已复制"),
		CopyCode:       i18n.T("复制代码"),
		CopyAsMarkdown: i18n.T("复制为 Markdown"),
		Image:          i18n.T("图片"),
		Code:           i18n.T("代码"),
		Details:        i18n.T("详情"),
	}
	if win != nil {
		win.mdStrLang, win.mdStrReady, win.mdStr = lang, true, s
	}
	return s
}

// styles 是整理后全文的 <style>（HTML 块按它排）：整理结果没换不重收。
func (v *mdView) styles() string {
	if v.cssPrep != v.prep {
		v.cssPrep, v.css = v.prep, ""
		if v.prep != nil {
			v.css = gmd.DocCSS(v.prep.Src)
		}
	}
	return v.css
}
