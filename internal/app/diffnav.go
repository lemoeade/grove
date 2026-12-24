package app

import (
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/i18n"
)

// HunkPos 是 Diff 标签（和替换预览、比较）里当前的那处改动（见 DiffModel.CurrentHunk）、一共几处：底栏的"第 i / n 处改动"。
// 不是 Diff、还没建好或没有改动时 n = 0。
func HunkPos(d *docs.Doc) (cur, n int, inside bool) {
	if d == nil || !d.IsDiffView() || d.DiffModel == nil {
		return -1, 0, false
	}
	if n = len(d.DiffModel.Hunks()); n == 0 {
		return -1, 0, false
	}
	cur, inside = d.DiffModel.CurrentHunk()
	return cur, n, inside
}

// hunkTarget 是 GoToHunk(d, dir) 在这个标签里要去的那一处，到头了、没有改动是 -1。
func hunkTarget(d *docs.Doc, dir int) int {
	if _, n, _ := HunkPos(d); n == 0 {
		return -1
	}
	return d.DiffModel.NextHunk(dir)
}

// CanGoToHunk 是标签条上的上 / 下一处改动能不能点：这个文件里还有，或者后面（前面）还有文件；都没有就灰掉。
func (om OpsMod) CanGoToHunk(d *docs.Doc, dir int) bool {
	return hunkTarget(d, dir) >= 0 || d != nil && !d.Loading && om.canStepFile(d, dir)
}

// GoToHunkWhy 是上 / 下一处改动不能点的原因（右键菜单）；能点为空。
func (om OpsMod) GoToHunkWhy(d *docs.Doc, dir int) string {
	switch _, n, _ := HunkPos(d); {
	case om.CanGoToHunk(d, dir):
		return ""
	case n == 0:
		return i18n.T("没有改动")
	case dir > 0:
		return i18n.T("已经是最后一处改动")
	}
	return i18n.T("已经是第一处改动")
}

// GoToHunk 把 Diff 标签的光标挪到上一处（dir < 0）或下一处改动的开头，滚到离顶上三行的地方。最后一处再往下是下一个文件的第一处，
// 第一处再往上是上一个文件的最后一处（比较、替换预览没有下一个文件，就停在原处）。
// J / K（ged 有焦点时 ui 接的键）、⌘F8、标签条按钮和命令面板都是它。
func (om OpsMod) GoToHunk(d *docs.Doc, dir int) {
	_, n, _ := HunkPos(d)
	switch i := hunkTarget(d, dir); {
	case i >= 0:
		d.DiffModel.GoToHunk(i)
	case d == nil || d.Loading || d != om.a.Ed().CurrentDoc(): // 还没读出来：不知道里面有几处，先不走
	case om.canStepFile(d, dir):
		om.stepFile(dir, true)
	case n == 0 && !d.IsChangeDiff(): // 比较的两边一样、预览里没有要换的：本来就没有改动，没什么好说
	case n == 0:
		om.sayNoFile(dir) // 二进制、只改了权限的：没有一处处改动，说文件到头了
	case dir > 0:
		om.a.SayNot(i18n.T("已经是最后一处改动"))
	default:
		om.a.SayNot(i18n.T("已经是第一处改动"))
	}
}
