package app

import (
	"slices"
	"strconv"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 状态栏里能点的语言、换行、缩进：都只管这一个标签。语言、缩进记进会话（Tab.Lang / Tab.Indent），
// 换行是文件内容，保存了就在。界面在 ui/statusdoc.go 的 docBar。

// restoreLook 把会话、⇧⌘T 记着的语言和缩进放回文件标签上。
func restoreLook(d *docs.Doc, lang, indent string) {
	if d == nil || !d.IsFile() {
		return
	}
	if lang != "" {
		d.SetLang(lang)
	}
	if indent == docs.IndentAuto || slices.Contains(workspace.Indents, indent) {
		d.Indent = indent
	}
}

// DocIndent 是 d 现在用的缩进，写法同设置里的（"" 跟文件里用的、"tab"、"2"、"4"、"8"）：这个文件选过的，没选按项目的
// .editorconfig，那里没定的跟设置。
func (rm ReposMod) DocIndent(d *docs.Doc) string {
	switch d.Indent {
	case "":
		return rm.baseIndent(d)
	case docs.IndentAuto:
		return ""
	}
	return d.Indent
}

// baseIndent 是没给 d 选过时的缩进：.editorconfig 定的，没定的跟设置。
func (rm ReposMod) baseIndent(d *docs.Doc) string {
	if s, ok := rm.a.MD().ruleIndent(d); ok {
		return s
	}
	return rm.a.W.Shared.Settings.Indent
}

// RuleIndent 是 .editorconfig 给 d 定的缩进（"" 为没定），picked 是状态栏里给它另选过。
func (rm ReposMod) RuleIndent(d *docs.Doc) (indent string, picked bool) {
	s, _ := rm.a.MD().ruleIndent(d)
	return s, d.Indent != ""
}

// SetDocLang 是状态栏语言菜单里选的（"" 为按文件名认，docs.PlainLang 为纯文本）。
func (rm ReposMod) SetDocLang(d *docs.Doc, name string) {
	d.SetLang(name)
	if d.IsFile() {
		rm.a.MarkDirty()
	}
}

// SetDocIndent 是状态栏缩进菜单里选的这个文件的缩进（写法同设置里的，"" 为跟文件里用的）：和没选时一样的不另记。
func (rm ReposMod) SetDocIndent(d *docs.Doc, indent string) {
	switch {
	case indent == rm.baseIndent(d):
		d.Indent = ""
	case indent == "":
		d.Indent = docs.IndentAuto
	default:
		d.Indent = indent
	}
	rm.a.MarkDirty()
}

// ConvertIndent 把 d 每行开头的缩进按现在的宽度换成空格或 Tab（一步撤销），之后这个文件的缩进也跟着换。
func (rm ReposMod) ConvertIndent(d *docs.Doc, toTabs bool) {
	if !d.Editable() {
		return
	}
	size, _ := rm.a.MD().IndentOf(d)
	n := d.ConvertIndent(size, toTabs)
	if toTabs {
		rm.SetDocIndent(d, "tab")
	} else {
		rm.SetDocIndent(d, strconv.Itoa(size))
	}
	switch {
	case n == 0:
		rm.a.SayNot(i18n.T("没有要转的缩进"))
	case toTabs:
		rm.a.Say(i18n.Tn("%d 行的缩进转成了 Tab", n))
	default:
		rm.a.Say(i18n.Tn("%d 行的缩进转成了空格", n))
	}
}
