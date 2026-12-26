package app

import (
	"path"
	"path/filepath"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/workspace"
)

// 打开的编辑器（gaps 1.4）：侧栏文件模式“仓库”头上面一段，所有组的标签各一行（ui/openeditors.go）。
// 默认关（设置 → 文件树“显示打开的编辑器”、视图菜单），折叠记在工作区的布局里（Panels.OpenEditorsFolded）。

// OpenEditorsMax 是这一段最多露出几行，再多在段里滚：第十行只露半行，看得出下面还有。
const OpenEditorsMax = 9.5

// OpenEditorRow 是打开的编辑器里的一行：拆分了时每组前面一个小标题（Doc 为 nil，N 是第几组，1 起），然后是这组的标签（I 是在组里的下标）。
type OpenEditorRow struct {
	G   *Group
	N   int
	Doc *docs.Doc
	I   int
}

// Head 是不是组的小标题。
func (r OpenEditorRow) Head() bool { return r.Doc == nil }

// OpenEditorRows 是打开的编辑器的行：组按从左到右、从上到下，组里按标签条的顺序；只有一组时不出小标题。
func (em EdMod) OpenEditorRows() []OpenEditorRow {
	gs := em.Groups()
	var out []OpenEditorRow
	for n, g := range gs {
		ds, _ := em.GroupDocs(g)
		if len(gs) > 1 {
			out = append(out, OpenEditorRow{G: g, N: n + 1})
		}
		for i, d := range ds {
			out = append(out, OpenEditorRow{G: g, N: n + 1, Doc: d, I: i})
		}
	}
	return out
}

// OpenEditorCurrent 是不是有键盘那组的当前标签（这一行画成选中的）；别的组的当前标签不另标。
func (em EdMod) OpenEditorCurrent(r OpenEditorRow) bool {
	return r.Doc != nil && r.G == em.st().Grp && r.I == em.st().Sel
}

// PickOpenEditor 是点了打开的编辑器的一行：换到那组、那个标签，键盘给编辑器（这一段不拿键盘）。
func (em EdMod) PickOpenEditor(r OpenEditorRow) {
	if r.Doc == nil {
		return
	}
	ds, _ := em.GroupDocs(r.G)
	if r.I >= len(ds) || ds[r.I] != r.Doc {
		return // 这一帧里组变了（关掉、拖走），行是旧的
	}
	em.SelectIn(r.G, r.I)
	em.a.Win().RequestFocus(FocusEditor)
}

// OpenEditorDetail 是一行右边的灰字：仓库名 / 所在目录（仓库根下的只有仓库名；只有一个仓库时不写它的名字；提交里的带上短哈希），
// 仓库外的文件是 ~ 开头的目录；终端、搜索、设置这类没有。
func (em EdMod) OpenEditorDetail(d *docs.Doc) string {
	if !listsLocation(d) {
		return ""
	}
	if d.Rel == "" {
		if d.Abs == "" {
			return ""
		}
		return files.Tilde(filepath.Dir(d.Abs))
	}
	s := ""
	if r := em.RepoOf(d); r != nil && em.a.Ws.OneRepo() != r {
		s = r.Name
	}
	if dir := path.Dir(d.Rel); dir != "." {
		if s != "" {
			s += "/"
		}
		s += dir
	}
	if rev := d.Rev(); d.FromGit() && rev != "" {
		s += " @ " + rev
	}
	return s
}

// CloseAllEditors 是打开的编辑器头上的“关闭全部”：所有组的标签照“关闭全部标签”的规矩关（那个命令 ⌘K ⌘W 只关有键盘的那组），
// 改过的、终端还在跑的留着，合起来提示一次。
func (em EdMod) CloseAllEditors() { em.closeDocs(em.AllDocs(), nil) }

// CloseSavedEditors 是那里的“关闭已保存的”：所有组里没改过的标签（⌥⌘W 只关有键盘的那组）。
func (em EdMod) CloseSavedEditors() { em.closeSaved(em.AllDocs()) }

// UnsavedEditors 是有几个标签有没保存的改动（和每一行的圆点数的一样，Diff 里改着的也算）。
func (em EdMod) UnsavedEditors() int {
	n := 0
	for _, d := range em.AllDocs() {
		if unsaved(d) {
			n++
		}
	}
	return n
}

// ToggleOpenEditors 开关打开的编辑器（视图菜单、设置 → 文件树）；打开时侧栏切到文件，看得见它。
func (em EdMod) ToggleOpenEditors() {
	em.a.W.Shared.Settings.ShowOpenEditors = !em.a.W.Shared.Settings.ShowOpenEditors
	if em.a.W.Shared.Settings.ShowOpenEditors {
		em.ShowSidebar(workspace.ModeFiles)
	}
	em.a.Prefs().SettingsChanged()
}

// ToggleOpenEditorsFolded 收起 / 展开这一段（头一行的三角），按工作区记。
func (em EdMod) ToggleOpenEditorsFolded() {
	em.a.W.Lay.OpenEditorsFolded = !em.a.W.Lay.OpenEditorsFolded
	em.a.MarkDirty()
}
