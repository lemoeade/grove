package app

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
)

// 比较两个文件：文件行右键"选择以进行比较"记下一个，再在别的文件上"与 a.go 比较"，
// 或多选正好两个文件"比较这两个文件"、"与剪贴板比较"。开成只读的 Compare 标签（docs.Compare），
// 读法同 Diff 标签；不记进会话，哪边在仓库里变了跟着重读（syncDocs）。

// SelectForCompare 记下 r 里的 rel，等下一次"与已选项目比较"。
func (tr TreeMod) SelectForCompare(r *Repo, rel string) {
	tr.st().CompareSel = filepath.Join(r.Root, filepath.FromSlash(rel))
	tr.a.Say(i18n.Tf("已选择 %s，在另一个文件上右键“与 %s 比较”", filepath.Base(rel), filepath.Base(rel)))
}

// CanCompareWithSel 是 r 里的 rel 能和已选的比较：选过、不是同一个文件。
func (tr TreeMod) CanCompareWithSel(r *Repo, rel string) bool {
	s := tr.st().CompareSel
	return s != "" && s != filepath.Join(r.Root, filepath.FromSlash(rel))
}

// CompareSelName 是已选的文件名（菜单的"与 a.go 比较"），没选为空。
func (tr TreeMod) CompareSelName() string {
	if tr.st().CompareSel == "" {
		return ""
	}
	return filepath.Base(tr.st().CompareSel)
}

// CompareWithSel 打开已选的（左）和 r 里的 rel（右）的比较，清掉已选的。
func (tr TreeMod) CompareWithSel(r *Repo, rel string) *docs.Doc {
	if !tr.CanCompareWithSel(r, rel) {
		return nil
	}
	left := tr.st().CompareSel
	tr.st().CompareSel = ""
	return tr.CompareFiles(left, filepath.Join(r.Root, filepath.FromSlash(rel)))
}

// CanCompareCurrent 是当前标签是磁盘上的文件、能和已选的比较（命令 diff.compareWithSel）。
func (tr TreeMod) CanCompareCurrent() bool {
	d := tr.a.Ed().CurrentDoc()
	return tr.st().CompareSel != "" && d != nil && d.IsFile() && d.Abs != "" && d.Abs != tr.st().CompareSel
}

// CompareCurrentWithSel 打开已选的（左）和当前文件（右）的比较，清掉已选的。
func (tr TreeMod) CompareCurrentWithSel() {
	if !tr.CanCompareCurrent() {
		return
	}
	left := tr.st().CompareSel
	tr.st().CompareSel = ""
	tr.CompareFiles(left, tr.a.Ed().CurrentDoc().Abs)
}

// CanCompareRows 是文件树里选中的正好是两个文件（多选菜单的"比较这两个文件"）。
func CanCompareRows(rows []TreeRow) bool {
	return len(rows) == 2 && !slices.ContainsFunc(rows, func(row TreeRow) bool {
		return row.Root || row.Dir || row.Note != "" || row.Sub != 0
	})
}

// CompareRows 打开选中的两个文件的比较：先选的在左（rows 按树里的顺序，上面的在左）。
func (tr TreeMod) CompareRows(rows []TreeRow) *docs.Doc {
	if !CanCompareRows(rows) {
		return nil
	}
	abs := func(row TreeRow) string { return filepath.Join(row.Repo.Root, filepath.FromSlash(row.Path)) }
	return tr.CompareFiles(abs(rows[0]), abs(rows[1]))
}

// CompareFiles 打开磁盘上 left ↔ right 的比较标签（固定的）；同样两边的开着就切过去。
func (tr TreeMod) CompareFiles(left, right string) *docs.Doc {
	return tr.openCompare(docs.NewCompare(filepath.Clean(left), filepath.Clean(right), nil), true)
}

// CompareClipboard 打开 r 里的 rel ↔ 剪贴板的文字的比较；剪贴板是空的就只提示。
// 已经开着的同一个文件的剪贴板比较换成这次的文字重读。
func (tr TreeMod) CompareClipboard(r *Repo, rel string) *docs.Doc {
	clip := tr.a.W.Proc.ReadClipboard()
	if clip == "" {
		tr.a.SayNot(i18n.T("剪贴板是空的"))
		return nil
	}
	d := docs.NewCompare(filepath.Join(r.Root, filepath.FromSlash(rel)), "", []byte(clip))
	if old := tr.a.Ed().reuse(tr.compareKey(d), true); old != nil {
		old.Compare.Text = d.Compare.Text
		tr.a.Ed().loadDoc(old)
		return old
	}
	return tr.openCompare(d, true)
}

// openCompare 把比较标签填上左边所在的仓库，开过的切过去，没开过的加上读；pin 为 false 时是预览标签（本地历史的行单击）。
func (tr TreeMod) openCompare(d *docs.Doc, pin bool) *docs.Doc {
	if old := tr.a.Ed().reuse(tr.compareKey(d), pin); old != nil {
		return old
	}
	tr.a.Ed().addDoc(d, pin)
	tr.a.Ed().loadDoc(d)
	return d
}

// compareKey 填好 d 的 Root、Rel（左边在列表里某个仓库下时），返回它的 Key。
func (tr TreeMod) compareKey(d *docs.Doc) docs.Key {
	if r, rel := tr.a.Ws.repoOfPath(d.Abs); r != nil {
		d.Root, d.Rel = r.Root, rel
	}
	return d.Key()
}

// compareMoved 是应用里把 from（磁盘路径，文件或目录）改名成了 to：已选的和开着的比较标签跟着换，不然标签重读时
// 说读不到，"与 … 比较"也去找没了的那个。本地历史的比较标签在 localMoved 里换。
func (tr TreeMod) compareMoved(from, to string) {
	moved := func(p string) string {
		if files.Under(filepath.ToSlash(p), filepath.ToSlash(from)) {
			return to + p[len(from):]
		}
		return p
	}
	for _, d := range tr.a.Ed().AllDocs() {
		if !IsCompare(d) || IsLocalCompare(d) {
			continue
		}
		if left, right := moved(d.Abs), moved(d.Compare.Right); left != d.Abs || right != d.Compare.Right {
			d.SetCompared(left, right)
			tr.compareKey(d)
		}
	}
	tr.st().CompareSel = moved(tr.st().CompareSel)
}

// compareTouches 是比较标签 d 的某一边在仓库 r 下。
func compareTouches(d *docs.Doc, r *Repo) bool {
	for _, p := range []string{d.Abs, d.Compare.Right} {
		if rel, err := filepath.Rel(r.Root, p); p != "" && err == nil && !isUp(rel) {
			return true
		}
	}
	return false
}

// CompareLeft 打开比较标签左边的文件（标签栏的"在编辑器中打开"）。
func (tr TreeMod) CompareLeft(d *docs.Doc) *docs.Doc {
	if r := tr.a.RepoFor(d.Root); r != nil && d.Rel != "" {
		return tr.a.Ed().OpenFile(r, d.Rel, true)
	}
	return tr.a.Ed().OpenPath(d.Abs)
}

// compareReader 在主线程取下比较标签 d 读两边要用的（右边的路径、剪贴板的文字、是不是本地历史），
// 返回在后台读的函数；left 是左边的绝对路径。
func compareReader(d *docs.Doc, left string) func() (git.DiffContent, error) {
	right, clip, snap := d.Compare.Right, d.Compare.Text, d.Snapshot != 0
	return func() (git.DiffContent, error) {
		dc, err := docs.ReadCompare(left, right, clip)
		if snap {
			dc.OldName = right // 本地历史的内容文件没有扩展名：语言按工作区的文件认
		}
		return dc, err
	}
}

// IsCompare 是比较两个文件的标签（文件 ↔ 文件、文件 ↔ 剪贴板、本地历史 ↔ 工作区）。
func IsCompare(d *docs.Doc) bool { return d.Kind == docs.Compare }

// CompareNames 是比较两个文件的标签两边各是什么：在列表里的仓库下写仓库里的路径（几个仓库时带仓库名），别的写全路径，剪贴板写剪贴板。
func (tr TreeMod) CompareNames(d *docs.Doc) (names [2]string) {
	for i, abs := range [2]string{d.Abs, CompareRight(d)} {
		if names[i] = abs; abs == "" {
			names[i] = i18n.T("剪贴板")
		} else if r, rel := tr.a.Ws.repoOfPath(abs); r != nil {
			names[i] = repo.Path(tr.a.Ws.Repos, r.Name, rel)
		}
	}
	return names
}

// CompareRight 是比较标签右边的文件（绝对路径）；和剪贴板比、不是比较标签为空。
func CompareRight(d *docs.Doc) string {
	if !IsCompare(d) {
		return ""
	}
	return d.Compare.Right
}

// isUp 是相对路径 rel 跑到了上一级外面（filepath.Rel 的结果）。
func isUp(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
