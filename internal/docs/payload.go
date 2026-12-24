package docs

import "time"

// 这个文件是几种只在内存里的标签各自的内容（payload）：一种标签一个结构体，挂在 Doc 上同名的字段里，别的种类的标签
// 那个字段是零值。读写它们的只有开这种标签的那个模块（dispatch 在 app 里按 Kind 分）和画它的那块界面；
// arch 的 docs/payload-files 数着引用它们的文件，不能涨。Diff 的几样（Change、DiffModel、Raw…）不在这里：
// Diff、比较、替换预览、本地历史的对比都用，是 Doc 自己的。

// ReplaceInfo 是替换预览（Kind == ReplacePreview）的内容：按哪一版搜索结果（app 的搜索 ver）、哪个替换词、
// 保不保留大小写生成的（对不上就是旧的），Hunk 是从一处进来时要滚到的那块改动（从 1 起，0 是不指定：界面在 ToHunk 时用掉）。
type ReplaceInfo struct {
	Ver      int
	Text     string
	KeepCase bool
	Hunk     int
}

// SearchInfo 是搜索编辑器（Kind == SearchDoc）的内容：Hits 是每一行指向的地方（下标是行号），Src 是 app 记的
// 怎么重新生成（查询、范围、结果：docs 不认 search 的类型），Lines 是生成时的上下文行数。
type SearchInfo struct {
	Hits  []SearchHit
	Src   any
	Lines int
}

// CompareInfo 是比较标签（Kind == Compare）右边：磁盘路径，"" 是剪贴板，内容在 Text（左边是 Abs）。
type CompareInfo struct {
	Right string
	Text  []byte
}

// SidePreview 是并排预览（Kind == MDPreview）：跟着的 Markdown 标签；Locked 是锁定了，不跟着换到别的 Markdown
// 标签（照 VS Code 的“锁定的预览”）。
type SidePreview struct {
	Source *Doc
	Locked bool
}

// TermTextInfo 是终端输出标签（Kind == TermText）：哪一格（TermPane.ID，窗口里唯一）、快照什么时候取的
// （有几行是 Doc.Lines，设置和搜索编辑器也用它）。
type TermTextInfo struct {
	Pane int
	At   time.Time
}
