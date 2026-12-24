package docs

import "github.com/lemoeade/grove/internal/git"

// 这个文件是按标签能做什么问的问题：各处问“这个标签能不能 X”，不再自己列 d.Kind == …。
// 种类本身的分类（会不会记进会话、能不能 ⇧⌘T 再开、写标题还是路径）在 docs.go 的 Kind 方法上；
// 只属于某一种标签的问题（并排预览跟着谁、比较的右边、搜索编辑器几行上下文）由打开它的 app 模块回答。

// IsFile 是磁盘上的文件标签（仓库里的、仓库外的、本地历史的内容文件）：能编辑、交给语言服务器、
// 和别的文件比较、在文件树里定位。
func (d *Doc) IsFile() bool { return d.Kind == File }

// IsTerm 是开在编辑器区的终端标签：内容是一格终端，没有文字也没有要留的缓存。
func (d *Doc) IsTerm() bool { return d.Kind == Term }

// IsSearch 是搜索结果开成的文本标签：回车、双击打开那一处。
func (d *Doc) IsSearch() bool { return d.Kind == SearchDoc }

// WholeFile 是一个文件的全文：磁盘上的文件或历史里某次提交的版本（能看追溯、照十六进制开、当图片看）。
func (d *Doc) WholeFile() bool { return d.Kind == File || d.Kind == Version }

// IsChangeDiff 是一项变更（已暂存 / 未暂存 / 未跟踪 / 某次提交里的）的 Diff 标签：能暂存、丢弃、
// 跳到下一个文件。比较、替换预览、重构预览也是 diff（IsDiffView），但没有这些。
func (d *Doc) IsChangeDiff() bool { return d.Kind == Diff }

// IsReplacePreview 是搜索的替换预览：结果、替换词变了它跟着变，一个窗口一个。
func (d *Doc) IsReplacePreview() bool { return d.Kind == ReplacePreview }

// FromGit 是内容从 Git 读出来、带着那一项变更（Change）的标签：某次提交里的版本、一项变更的 Diff。
func (d *Doc) FromGit() bool { return d.Kind == Version || d.Kind == Diff }

// OpensInWorkTree 是 diff 的一行能在编辑器里打开工作区那个文件的同一行：没提交、没删掉的改动的 Diff
// （新的一边就是工作区的文件），替换预览（替换后的一边照着工作区的文件排）。
func (d *Doc) OpensInWorkTree() bool {
	return d.Kind == Diff && d.Change.Code != 'D' && d.Change.Kind != git.InCommit || d.Kind == ReplacePreview
}

// InTree 是标签对着工作区里的一个文件，文件树能跟到它、定位它：文件，没提交、没删掉的改动的 Diff。
func (d *Doc) InTree() bool { return d.IsFile() || d.Kind == Diff && d.OpensInWorkTree() }

// Generated 是内容由 Grove 生成、不对应磁盘上哪个文件的文本标签：终端输出的快照、搜索编辑器、设置的 JSON。
// 它们用和文件一样的编辑器画，但没有编码、换行符这些文件的属性。
func (d *Doc) Generated() bool {
	switch d.Kind {
	case TermText, SearchDoc, SettingsDoc:
		return true
	}
	return false
}

// TextTab 是用单栏的文本编辑器画的标签：文件的全文和生成的文本（WholeFile、Generated）。
// diff、预览、终端、变基向导这些有自己的视图，每帧给编辑器做的同步（app 的 docFrame）不管它们。
func (d *Doc) TextTab() bool { return d.WholeFile() || d.Generated() }
