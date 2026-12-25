package app

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是文件树的多选：⌘点加减、⇧点一段、⌘A 全选、拖着选都是列表（FileList.Selection）做的，
// 选中和光标都按行的键（FileKey）记，行号变了也跟着项走。动作作用于选中的全部行，跨仓库也行（所有仓库同时可见）；
// 光标（FileSel）是最后点的那行，新建文件放在它的目录。

// FileKey 是文件树一行的键：仓库根、仓库内路径，说明行是它的文字、输入框是 "\x00edit"（新的一行，重新开始）。
type FileKey struct{ Root, Path, Kind string }

// Key 是这一行的键。
func (row TreeRow) Key() FileKey {
	if row.Edit {
		return FileKey{row.Repo.Root, row.Path, "\x00edit"}
	}
	return FileKey{row.Repo.Root, row.Path, row.Note}
}

// OpenAsk 是一次打开这么多个文件以上先问。
const OpenAsk = 20

// ChosenRows 是文件树里选中的行，按显示的顺序；只算看得见的（收起的目录里、筛掉的、移走的不算），
// 说明行和输入框不算。一行都没选（还没点过）就是光标那一行。
func (tr TreeMod) ChosenRows() []TreeRow {
	var out []TreeRow
	if tr.st().Chosen.Len() == 0 {
		if row, ok := tr.CurRow(); ok && row.Note == "" && !row.Edit {
			out = append(out, row)
		}
		return out
	}
	for _, row := range tr.TreeRows() {
		if row.Note == "" && !row.Edit && tr.st().Chosen.Has(row.Key()) {
			out = append(out, row)
		}
	}
	return out
}

// actOn 是对 row 的动作（右键菜单、行内按钮、拖动）作用于哪些项，文件树、Git 栏、贮藏里的文件共用这一个约定：
// row 在选中里（inChosen）、选中的（chosen 按显示的顺序给出）有两项以上时是选中的全部，不然只有 row（右键不改选中）。
// 结果总不空，len > 1 就是对多选。
func actOn[T any](row T, inChosen bool, chosen func() []T) []T {
	if inChosen {
		if rows := chosen(); len(rows) > 1 {
			return rows
		}
	}
	return []T{row}
}

// MenuRows 是右键 row 弹的菜单（拖 row）作用于哪些行，见 actOn。
func (tr TreeMod) MenuRows(row TreeRow) []TreeRow {
	if tr.st().Chosen.Len() < 2 { // 最多选中一行：只有它，不用扫一遍所有行
		return []TreeRow{row}
	}
	return actOn(row, tr.st().Chosen.Has(row.Key()), tr.ChosenRows)
}

// ClearTreeSel 是点了文件树行下面的空白处：一行也不选（光标也去掉），键盘留在树上。
func (tr TreeMod) ClearTreeSel() {
	tr.st().Sel = FileKey{}
	tr.st().Chosen.Clear()
	tr.a.Win().RequestFocus(FocusFiles)
	tr.st().anchor = treeAnchor{own: true} // 之后的 ⇧点只选那一行
}

// ClearTreeChosen 是文件树里的 Esc：不再多选，只留光标那行。
func (tr TreeMod) ClearTreeChosen() {
	if tr.st().Chosen.Len() > 1 {
		tr.chooseCur()
	}
}

// selNeighbor 是仓库 r 的文件列表刚换了：光标那行在磁盘上没了（在终端、别的程序里删掉的，移到废纸篓的），选中它旁边的那行
// （nextTo），不然 ↑ ↓ 又从第一行开始。多选里还有在的就都留着；它是当前标签的文件、键盘又不在树上时也不动：树上标的是当前文件，
// 标到别的文件上反而看错。要在行重算（TreeRows）之前调：旁边是哪一行，只有换之前的行知道。
func (tr TreeMod) selNeighbor(r *Repo) {
	s := tr.st()
	if s.Sel.Root != r.Root || !s.Sel.gone() {
		return
	}
	if d := tr.a.Ed().CurrentDoc(); !s.focused && d != nil && d.Root == r.Root && d.Rel == s.Sel.Path {
		return
	}
	if slices.ContainsFunc(s.Chosen.Keys(), func(k FileKey) bool { return k != s.Sel && !k.gone() }) {
		return
	}
	at := slices.IndexFunc(s.cache.rows, func(row TreeRow) bool { return row.Key() == s.Sel })
	if row, ok := nextTo(s.cache.rows, at); ok { // at 是 -1：本来就没露着（收起来了、筛掉了）
		tr.setTreeSel(rowOf(tr.TreeRows(), r, row.Path, row.Dir))
	}
}

// nextTo 是没了的第 at 行旁边还在的那行：同一层下面的一行，没有就是上面的一行（同一层的，或所在的目录）；
// 所在的目录也没了就看那个目录的旁边。
func nextTo(rows []TreeRow, at int) (TreeRow, bool) {
	stays := func(row TreeRow) bool { return row.Note == "" && !row.Edit && !row.Key().gone() }
	for ; at >= 0; at = rows[at].Parent {
		r, depth := rows[at].Repo, rows[at].Depth
		for _, row := range rows[at+1:] {
			if row.Repo != r || row.Depth < depth {
				break
			}
			if row.Depth == depth && stays(row) {
				return row, true
			}
		}
		if p := rows[at].Parent; p >= 0 && !stays(rows[p]) {
			continue
		}
		for i := at - 1; i >= 0 && rows[i].Repo == r; i-- {
			if stays(rows[i]) {
				return rows[i], true
			}
		}
		break
	}
	return TreeRow{}, false
}

// gone 是这一行（文件、目录）在磁盘上没了；仓库行、说明行、输入框不算。
func (k FileKey) gone() bool {
	if k.Path == "" || k.Kind != "" {
		return false
	}
	_, err := os.Lstat(filepath.Join(k.Root, filepath.FromSlash(k.Path)))
	return errors.Is(err, fs.ErrNotExist)
}

// chooseCur 把多选换成只有光标那一行（没有光标就清空），⇧点从它选起。
func (tr TreeMod) chooseCur() {
	s := tr.st()
	s.Chosen.Clear()
	s.anchor = treeAnchor{key: s.Sel, own: true}
	if s.Sel != (FileKey{}) {
		s.Chosen.Add(s.Sel)
	}
}

// OpenRows 把 rows 里的文件都开成固定标签（目录、仓库行跳过），多于 OpenAsk 个先问。
func (tr TreeMod) OpenRows(rows []TreeRow) {
	tr.openRows(rows, func(rows []TreeRow) {
		for _, row := range rows {
			tr.a.Ed().OpenFile(row.Repo, row.Path, true)
		}
	})
}

// OpenRowsSide 把 rows 里的文件按顺序都在侧边打开（OpenFileSide）：进同一个侧边的组，最后一个是当前标签；
// 一个标签都没有时就是 OpenRows。多于 OpenAsk 个先问。
func (tr TreeMod) OpenRowsSide(rows []TreeRow) {
	if len(tr.a.Ed().AllDocs()) == 0 {
		tr.OpenRows(rows)
		return
	}
	tr.openRows(rows, func(rows []TreeRow) { tr.a.Ed().openFilesSide(rowFiles(rows)) })
}

// openRows 用 open 打开 rows 里的文件，最后一个所在的仓库成为当前仓库；多于 OpenAsk 个先问。
func (tr TreeMod) openRows(rows []TreeRow, open func(rows []TreeRow)) {
	rows = slices.DeleteFunc(slices.Clone(rows), func(row TreeRow) bool { return row.Dir || row.Sub != 0 }) // 子模块不是文件
	run := func() {
		open(rows)
		if len(rows) > 0 {
			tr.a.UseRepo(rows[len(rows)-1].Repo)
		}
	}
	if len(rows) > OpenAsk {
		tr.a.Ask(i18n.Tn("打开 %d 个文件？", len(rows)), i18n.T("每个文件开一个标签。"), i18n.T("打开"), run)
		return
	}
	run()
}

// rowFiles 是 rows 指的文件（交给编辑器模块一起打开）。
func rowFiles(rows []TreeRow) []repoFile {
	files := make([]repoFile, len(rows))
	for i, row := range rows {
		files[i] = repoFile{row.Repo, row.Path}
	}
	return files
}

// DiffRows 打开 rows 里有改动的文件的 Diff。
func (tr TreeMod) DiffRows(rows []TreeRow) {
	for _, row := range rows {
		if !row.Dir && row.Code != 0 {
			tr.a.Ed().ShowDiffFor(row.Repo, row.Path)
		}
	}
}

// Changed 是 rows 里有改动的文件数。
func Changed(rows []TreeRow) int {
	n := 0
	for _, row := range rows {
		if !row.Dir && row.Code != 0 {
			n++
		}
	}
	return n
}

// Files 是 rows 里的文件数（目录、仓库行不算）。
func Files(rows []TreeRow) int {
	n := 0
	for _, row := range rows {
		if !row.Dir {
			n++
		}
	}
	return n
}

// HasRoot 是 rows 里有仓库行。
func HasRoot(rows []TreeRow) bool {
	return slices.ContainsFunc(rows, func(row TreeRow) bool { return row.Root })
}

// DirLink 是这一行是指向目录、画成目录行的符号链接（files.Tree.DirLink）：它自己是个文件（重命名、删掉、
// 复制的都是链接），里面的行 Linked。
func (row TreeRow) DirLink() bool {
	return row.Dir && !row.Root && row.Repo != nil && FilesOf(row.Repo).DirLink(row.Path)
}

// HasLinked 是 rows 里有没有在链接目录里面的行（files.Row.Linked）：它们只能打开、复制路径、在访达中显示。
func HasLinked(rows []TreeRow) bool {
	return slices.ContainsFunc(rows, func(row TreeRow) bool { return row.Linked })
}

// linkedToast 是对链接目录里面的行做了写磁盘的事（重命名、删掉、创建副本…）时说的。
func (tr TreeMod) linkedToast() {
	tr.a.SayNot(i18n.T("链接目录里面的只能打开、复制路径、在访达中显示"))
}

// FullPath 是这一行在磁盘上的路径（仓库行是仓库根）。
func (row TreeRow) FullPath() string {
	return filepath.Join(row.Repo.Root, filepath.FromSlash(row.Path))
}

// RevealRows 在访达里显示 rows：每个目录只显示其中第一项（每显示一次访达就换一次选中，多了只是一串窗口）。
func (tr TreeMod) RevealRows(rows []TreeRow) {
	seen := map[string]bool{}
	for _, row := range rows {
		p := row.FullPath()
		if dir := filepath.Dir(p); !seen[dir] {
			seen[dir] = true
			tr.a.W.Host.InFinder(p)
		}
	}
}

// RowPaths 是 rows 的路径，一行一个：完整路径，或仓库内路径（rel；仓库行是 "."）。
func RowPaths(rows []TreeRow, rel bool) string {
	lines := make([]string, len(rows))
	for i, row := range rows {
		switch {
		case !rel:
			lines[i] = row.FullPath()
		case row.Root:
			lines[i] = "."
		default:
			lines[i] = row.Path
		}
	}
	return strings.Join(lines, "\n")
}

// RenameChosen 是 F2：恰好选了一个文件或目录时重命名它。
func (tr TreeMod) RenameChosen() {
	rows := tr.ChosenRows()
	switch {
	case len(rows) != 1 || tr.st().Edit != nil || rows[0].Root:
	case rows[0].Linked:
		tr.linkedToast()
	default:
		tr.StartRename(rows[0].Repo, rows[0].Path, rows[0].Dir && !rows[0].DirLink())
	}
}

// TrashChosen 是 ⌘⌫：把选中的都移到废纸篓（先确认）；选中里有仓库行就不做。
func (tr TreeMod) TrashChosen() {
	if tr.st().Edit == nil {
		tr.TrashRows(tr.ChosenRows())
	}
}

// TrashRows 把 rows 移到废纸篓：一项时照旧问"把文件“x”移到废纸篓？"，多项时只问一次、列出前 5 个名字。
// 选了目录又选了它里面的东西，只移目录。有仓库行就不做（菜单里是灰的）；有链接目录里面的行也不做（说一声）。
// 指向目录的链接移走的是链接自己。
func (tr TreeMod) TrashRows(rows []TreeRow) {
	if len(rows) == 0 || HasRoot(rows) {
		return
	}
	if HasLinked(rows) {
		tr.linkedToast()
		return
	}
	if len(rows) == 1 {
		tr.TrashPath(rows[0].Repo, rows[0].Path, rows[0].Dir && !rows[0].DirLink())
		return
	}
	rows = outermost(rows)
	names, items := make([]string, 0, 6), make([]treeItem, len(rows))
	for i, row := range rows {
		if i < 5 {
			names = append(names, "  "+path.Base(row.Path))
		}
		items[i] = treeItem{row.Repo, row.Path}
	}
	if len(rows) > 5 {
		names = append(names, "  "+i18n.Tf("…还有 %d 项", len(rows)-5))
	}
	msg := strings.Join(names, "\n") + "\n" + i18n.T("可以在废纸篓里找回。") + tr.trashAlso(items)
	tr.a.Ask(i18n.Tn("把 %d 项移到废纸篓？", len(rows)), msg, i18n.T("移到废纸篓"), func() { tr.trashAll(items) })
}

// outermost 去掉在别的选中目录里面的行（同一个仓库），顺序不变。
// 先记下选中的目录，每行只往上查自己的上级目录：⌘A 选了上万行时不是两两比（那样每帧拖的东西要算上亿次）。
func outermost(rows []TreeRow) []TreeRow {
	type dirKey struct {
		r *Repo
		p string
	}
	dirs := map[dirKey]bool{}
	for _, d := range rows {
		if d.Dir && d.Path != "" {
			dirs[dirKey{d.Repo, d.Path}] = true
		}
	}
	out := make([]TreeRow, 0, len(rows))
	for _, row := range rows {
		inside := false
		for p := path.Dir(row.Path); len(dirs) > 0 && p != "." && p != "/" && p != ""; p = path.Dir(p) {
			if dirs[dirKey{row.Repo, p}] {
				inside = true
				break
			}
		}
		if !inside {
			out = append(out, row)
		}
	}
	return out
}
