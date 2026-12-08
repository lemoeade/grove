package app

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
)

// 这个文件是在 Diff 里直接编辑，照 VS Code 和 Zed：右边是工作区里的文件的 Diff（未暂存、未跟踪、有冲突的，还有比较两个
// 文件、和本地历史比），点进新的一边就能打字，没有要先打开的开关。改的是那个文件的缓冲区：文件开着标签就是同一份，没开着
// 由 Diff 标签自己拿着（held.go）。一改标签就固定、亮圆点，⌘S 在 Diff 里存，关掉时问。已暂存的、提交里的右边不是磁盘上
// 的文件，只能看，打字时说一句。
//
// 没放光标时 J / K 照旧跳改动；放了光标就是打字，⌘F8 / ⇧⌘F8 跳改动，Esc 收掉光标回到 J / K。
//
// 暂存、丢弃一块（几行）按看到的来：有没保存的字先保存再暂存；丢弃是改缓冲区，⌘Z 能撤回，所以不问，原来没有别的没存的字就接着存盘。

// diffEditState 是 Diff 标签的编辑状态，挂在标签上。
type diffEditState struct {
	touched bool // 在这个 Diff 里改过
	asked   int  // 第几次读完时看过是不是符号链接（Doc.Gen）
	link    bool // 是符号链接：Diff 里是它指向哪，文件标签里是那个文件的内容，不能当同一份改
}

func diffEditExtKey() docs.ExtKey[diffEditState] {
	return docs.ExtKey[diffEditState]{Name: "app.diffEdit"}
}

// diffTouched 是在这个 Diff 里改过文件。
func diffTouched(d *docs.Doc) bool {
	st := docs.ExtIf(d, diffEditExtKey())
	return st != nil && st.touched
}

// editPath 是 Diff 标签 d 新的一边在磁盘上的文件（绝对路径）；新的一边不是磁盘上的文件（已暂存、提交里的、和剪贴板比、
// 删掉的、子模块）为空。
func editPath(d *docs.Doc) string {
	if IsCompare(d) {
		return CompareRight(d)
	}
	ch := d.Change
	if !d.IsChangeDiff() || ch.Code == 'D' || ch.Dir || ch.Sub != "" {
		return ""
	}
	if ch.Kind == git.Unstaged || ch.Kind == git.Untracked || ch.Kind == git.Conflict && ch.Code != 'S' {
		return filepath.Join(d.Root, filepath.FromSlash(ch.Path))
	}
	return ""
}

// BindDiffEdit 每帧画 Diff 之前调：新的一边是磁盘上的文件就接上那个文件现在的缓冲区（重读会换缓冲区，ApplyDiff 会换
// Diff 模型）。文件还没读完、不能编辑（编码写不回去、十六进制）时只能看。
func (om OpsMod) BindDiffEdit(d *docs.Doc) {
	m := d.DiffModel
	if m == nil {
		return
	}
	p := editPath(d)
	if p == "" {
		return
	}
	st := docs.Ext(d, diffEditExtKey())
	if n := d.Gen.Count(); d.EditDoc == nil && d.IsChangeDiff() && st.asked != n {
		fi, err := os.Lstat(p)
		st.asked, st.link = n, err == nil && fi.Mode()&os.ModeSymlink != 0
	}
	if st.link {
		return
	}
	f := om.edFiles().holdFile(d, p)
	if f.Buf == nil || f.Loading || !f.Editable() {
		m.Editable = false
		return
	}
	m.New, m.Editable = f.Buf, true
	if f.Modified() {
		st.touched, d.Pinned = true, true // 正改着的不该被下一个预览顶掉
	}
}

// diffFile 是 Diff 标签 d 正接着、能改的文件；只能看时为 nil。
func diffFile(d *docs.Doc) *docs.Doc {
	if d == nil || d.DiffModel == nil || !d.DiffModel.Editable || d.EditDoc == nil || d.DiffModel.New != d.EditDoc.Buf {
		return nil
	}
	return d.EditDoc
}

// DiffEditable 是这个 Diff 标签新的一边能改。
func DiffEditable(d *docs.Doc) bool { return diffFile(d) != nil }

// DiffDirty 是 Diff 标签新的一边的文件有没保存的改动。
func DiffDirty(d *docs.Doc) bool { return d != nil && d.EditDoc != nil && d.EditDoc.Modified() }

// SayDiffLocked 是在改不了的 Diff 里打字：说为什么。
func (om OpsMod) SayDiffLocked(d *docs.Doc) {
	switch {
	case IsCompare(d) && editPath(d) == "":
		om.a.Ws.Toast = i18n.T("剪贴板里的内容只能看")
	case !IsCompare(d) && !d.IsChangeDiff():
		om.a.Ws.Toast = i18n.T("预览只能看")
	case d.Change.Kind == git.Staged:
		om.a.Ws.Toast = i18n.T("暂存区里的内容只能看，要改请在编辑器中打开")
	case d.Change.Kind == git.InCommit:
		om.a.Ws.Toast = i18n.T("提交里的内容只能看，要改请在编辑器中打开")
	default:
		om.a.Ws.Toast = i18n.T("这个文件不能在 Diff 里改")
	}
}

// newSide 是 d 新的一边现在看到的内容（原样的字节）：能改的是缓冲区里的，不然是读到的。
func newSide(d *docs.Doc) []byte {
	if f := diffFile(d); f != nil {
		if b, err := f.Encoded(); err == nil {
			return b
		}
	}
	return d.Raw[1]
}

// afterSave 在 d 里没保存的字存盘以后跑 then（没有就马上跑）：暂存的是看到的，磁盘上也得是。不整理、不格式化（行号会变）；
// 磁盘上被别处改过的先问要不要覆盖，没存上就不跑。
func (om OpsMod) afterSave(d *docs.Doc, then func()) {
	f := diffFile(d)
	if f == nil || !f.Modified() {
		then()
		return
	}
	write := func() {
		if om.edFiles().WriteDoc(f, false) == nil {
			then()
		}
	}
	if !om.edFiles().askOverwrite(f, write) {
		write()
	}
}

// discardIn 是在能改的 Diff 里丢弃：把 edits 套到文件的缓冲区上（一步撤销，所以不问）。原来没有没保存的字就接着存盘，
// 有的话只改不存（不替用户存别的字）。
func (om OpsMod) discardIn(d *docs.Doc, label string, edits ...text.Edit) {
	f := diffFile(d)
	dirty := f.Modified()
	if !dirty && f.NeedsOverwrite() { // 磁盘上刚变了、还没重读：看到的是旧的
		om.a.Fail(label, errHunkStale())
		return
	}
	f.Buf.Edit(edits...)
	docs.Ext(d, diffEditExtKey()).touched, d.Pinned = true, true
	if dirty {
		om.a.Ws.Toast = i18n.T("已丢弃，还没保存")
		return
	}
	if om.edFiles().WriteDoc(f, false) == nil {
		om.a.Ws.Toast = i18n.T("已丢弃，可以撤销")
	}
}

// RevertDiffHunk 把能改的 Diff 里光标（新的一边第 line 行）所在的那处改动换回旧的（⌥⌘Z，和文件标签一样）；不在改动里返回 false。
func (om OpsMod) RevertDiffHunk(d *docs.Doc, line int) bool {
	f := diffFile(d)
	if f == nil {
		return false
	}
	hs := d.DiffModel.Hunks()
	i := HunkAt(hs, line, f.Buf.LineCount())
	if i < 0 {
		return false
	}
	om.discardIn(d, i18n.T("丢弃这一块"), docs.RevertHunkEdit(d.DiffModel.Old.Snapshot(), f.Buf.Snapshot(), hs[i]))
	return true
}

// withEdits 是把 edits 套到 lines（git.Lines 分的，带着换行）上的全文；中间的行都得有换行。
func withEdits(lines []string, edits []git.LineEdit) string {
	var out []string
	at := 0
	for _, e := range edits {
		out = append(append(out, lines[at:e.Start]...), e.With...)
		at = e.End
	}
	out = append(out, lines[at:]...)
	var b strings.Builder
	for i, l := range out {
		b.WriteString(l)
		if i < len(out)-1 && !strings.HasSuffix(l, "\n") {
			b.WriteByte('\n')
		}
	}
	return b.String()
}
