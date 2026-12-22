package ged

import "github.com/lemoeade/grove/internal/linediff"

// Collapse 是并排、统一视图里没改的长段怎么折：显示全文还是只看改动附近、哪几段展开了多少、现在的折叠行是哪段折起来的。
// 单栏编辑器不折（full）；它自己的折叠在 folder（fold.go）。
type Collapse struct {
	d     *Diff
	open  map[int]Reveal   // 展开了的折叠段（按那段没改的行在旧的一边的第一行）
	folds map[int]foldInfo // 现在的 Fold 行（按 Old）的来历
	full  bool             // 不折
}

// Collapse 是没改的长段怎么折。
func (d *Diff) Collapse() *Collapse { return &d.coll }

// FoldStep 是折叠条上点一下箭头再露几行（VS Code 也是 20）。
const FoldStep = 20

// reset 把展开的段都收回去（内容整个换了、重新对齐以后）。
func (cl *Collapse) reset() { cl.open = map[int]Reveal{} }

// rows 是 aligned 按 full、open 折过以后的行，跟着记下每个折叠行的来历。
func (cl *Collapse) rows(aligned []Row) []Row {
	if cl.full {
		return aligned
	}
	var rows []Row
	rows, cl.folds = linediff.FoldRows(aligned, Context, cl.open)
	return rows
}

// SetFull 换成显示全文（on）或只看改动附近（没改的长段折起来）。
func (cl *Collapse) SetFull(on bool) {
	if cl.full != on {
		cl.full = on
		cl.d.refold()
	}
}

// fold 是显示的第 i 行那条折叠；不是折叠时 ok 是 false。
func (cl *Collapse) fold(i int) (r Row, ok bool) {
	d := cl.d
	if i < 0 || i >= d.nrows() || d.row(i).Kind != Fold {
		return Row{}, false
	}
	return d.row(i), true
}

// Expand 展开 rows[i] 那段折叠；不是折叠时返回 false。
func (cl *Collapse) Expand(i int) bool { return cl.ExpandMore(i, 0) }

// ExpandMore 展开 rows[i] 那段折叠：dir 0 整段，-1 接着上面那处改动往下露 FoldStep 行，1 接着下面那处改动往上露；
// 露完剩的不够再折时整段展开。不是折叠时返回 false。
func (cl *Collapse) ExpandMore(i, dir int) bool {
	r, ok := cl.fold(i)
	if !ok {
		return false
	}
	f, ok := cl.folds[r.Old]
	if !ok {
		f = foldInfo{Key: r.Old}
	}
	rv := cl.open[f.Key]
	switch {
	case dir == 0 || !steps(r.N):
		rv.All = true
	case dir < 0:
		rv.Top += FoldStep
	default:
		rv.Bottom += FoldStep
	}
	if cl.open == nil {
		cl.open = map[int]Reveal{}
	}
	cl.open[f.Key] = rv
	cl.d.refold()
	return true
}

// steps 是藏着 n 行的折叠能一次露 FoldStep 行：露完剩下的还够折（linediff.FoldMin）。
func steps(n int) bool { return n >= FoldStep+linediff.FoldMin }

// Dirs 是 rows[i] 那段折叠能往哪一步步露：up 是上面挨着改动（能接着它往下露），down 是下面挨着改动。不是折叠、藏的不够一步步露
// （steps，点哪都是整段展开）时都是 false。折叠条上的箭头和右键菜单都看它。
func (cl *Collapse) Dirs(i int) (up, down bool) {
	r, ok := cl.fold(i)
	if !ok || !steps(r.N) {
		return false, false
	}
	f := cl.folds[r.Old]
	return f.Up, f.Down
}
