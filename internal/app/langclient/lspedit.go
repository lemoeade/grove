package langclient

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// 这个文件是语言服务器的写操作（改名符号、代码操作、执行命令引出的 applyEdit）应用 WorkspaceEdit 的唯一的口。
//
//   - 先整个核对（planEdit），有一个文件不行就整个不做、说清哪个文件为什么：仓库外的（解开符号链接再比，.git 下面的也算）、
//     编码会丢字的、不是 UTF-8 的、只读的、大文件 / 十六进制、对着的版本不对、改动重叠、建 / 改名 / 删文件、文件不见了。
//   - 只改这个窗口里一个开着的缓冲区：直接改（一步撤销），不存盘，提示一声。
//   - 改到没开着的文件、或不止一个文件：先开预览标签（docs.RefactorPreview，一个窗口一个），按仓库分组列出每个文件的 diff
//     （涉及的仓库都列着），用户按“应用”才写；关掉预览就是取消，什么都不写。
//   - 按“应用”时再按现在的缓冲区和磁盘核对一遍（recheck），有变的整个不做、在列表里标出是哪几个；重命名的可以按现在的文件
//     重新算一遍（RedoRefactor），代码操作得重新选。开着的缓冲区一个一步撤销、不存盘；
//     没开着的按原来的编码和换行写回（先记本地历史），记进“撤销上次替换或重构”（replaceundo.go，20 MB 上限）。
//
// 不问 AskDanger：预览的“应用”就是用户明确的确认，写盘的能撤销（撤销上次重构、本地历史），和搜索页的替换（ReplaceMatches、
// ReplaceFromPreview，都不在危险清单里）一个规矩。只改一个开着的缓冲区的不写盘，⌘Z 就回去。

// errNoEdit 是编辑什么都不改。
var errNoEdit = errors.New("no edit")

// refactorFile 是一次编辑里的一个文件：要么是这个窗口里开着的缓冲区（buf 不为 nil），要么是磁盘上没开着的文件。
type refactorFile struct {
	root, rel string
	realRel   string // real 相对仓库根的斜杠路径（仓库内符号链接时指向真实目标）
	repo      *repo.Repo
	abs       string     // 原始仓库路径（仓库根 + rel）
	real      string     // 解开符号链接后的规范真实路径：认重复与安全读写用
	n         int        // 改几处
	stale     string     // 按“应用”时核对没过的原因（""：没核对过，或过了）
	es        []lsp.Edit // 改动（偏移是改之前的文字里的）；改之后的文字、要写盘的字节用到时现算（texts、output）

	// 开着的缓冲区
	d     *docs.Doc
	buf   *text.Buffer
	ver   uint64
	edits []text.Edit
	old   string // 核对时缓冲区的文字（预览之后缓冲区再改也按这一版画 diff）

	// 没开着的文件：只留磁盘上原来的字节，解码后的文字、改之后的文字、编好的字节都现算——
	// 跨几百个文件的改名每个文件不再各存四份（refactorBudget 管住 raw 的合计）
	raw  []byte // 磁盘上原来的字节
	sum  [sha256.Size]byte
	mode os.FileMode
	denc textenc.Encoding // 原来的编码（UTF-8，带不带 BOM）
}

// texts 是预览 diff 的两边：改之前、之后的文字（磁盘文件是解码后的、换行原样）。
func (f *refactorFile) texts() (old, nw string) {
	old = f.old
	if f.buf == nil {
		old, _, _ = textenc.Decode(f.raw)
	}
	return old, applyEdits(old, f.es)
}

// output 是没开着的文件要写进去的字节（按原来的编码编好；planDisk 核过编得回）。
func (f *refactorFile) output() []byte {
	_, nw := f.texts()
	return textenc.Encode(nw, f.denc)
}

// refactorPlan 是开着预览、等用户按“应用”的一次编辑。
type refactorPlan struct {
	editOpts // 应用 / 取消时回 req
	files    []*refactorFile
	doc      *docs.Doc   // 预览标签
	sel      int         // 预览里选中的文件
	asking   core.Latest // 正在重新算（redo）

	row  int                 // 列表里选中的行（RefactorRows 按 sel 算；选中的文件所在的仓库收起时 -1）
	fold map[*repo.Repo]bool // 收起的仓库
}

// lspEdit 是这个窗口的写操作状态（State.edit）。
type lspEdit struct {
	plan  *refactorPlan
	cmdBy map[string]int // 在等的 ExecuteCommand 个数，按服务器名：只有在等哪个服务器的命令时才接它发来的 applyEdit（一个文件可以有几个服务器）
	seq   core.Latest    // 改名、代码操作的请求号：只认最后一次
	box   *EditBox       // 光标旁边开着的那一样（editbox.go）
	slow  core.Latest    // 等一会儿再说它在等
}

// editOpts 是 applyWorkspaceEdit 的说明。
type editOpts struct {
	title string                // 提示、预览标签、输出栏里写的
	req   *lsp.ApplyEditRequest // 服务器（执行命令时）发来的请求；用户自己发起的为 nil
	after func()                // 应用之后接着做的（代码操作有编辑又有命令：先应用编辑再执行命令）
	redo  *renameRedo           // 重命名的：预览之后文件又变了时按现在的重新算一遍；代码操作的为 nil
}

// reply 回服务器的 applyEdit（没有请求时什么都不做）。
func (o editOpts) reply(applied bool, reason string) {
	if o.req != nil {
		o.req.Reply(applied, reason)
	}
}

// applied 是应用完了（或没有要改的）：回服务器，接着做后面的。
func (o editOpts) applied() {
	o.reply(true, "")
	if o.after != nil {
		o.after()
	}
}

// applyWorkspaceEdit 是应用语言服务器给的编辑的唯一的口（见文件头）：核对不过整个不做，提示原因；
// 只改一个开着的缓冲区直接改，别的开预览等用户按“应用”。
func (lm Mod) applyWorkspaceEdit(we lsp.WorkspaceEdit, o editOpts) {
	files, err := lm.planEdit(we)
	switch {
	case errors.Is(err, errNoEdit):
		if o.after == nil {
			lm.h.SayNot(i18n.Tf("%s：没有要改的地方", o.title))
		}
		o.applied()
		return
	case err != nil:
		lm.h.SayFailed(i18n.Tf("没有应用“%s”：%v", o.title, err))
		o.reply(false, err.Error())
		return
	}
	if len(files) == 1 && files[0].buf != nil {
		f := files[0]
		f.buf.Edit(f.edits...)
		lm.h.Say(i18n.Tn("%s：改了 %d 处（没保存，⌘Z 撤销）", o.title, f.n))
		o.applied()
		return
	}
	lm.openRefactor(&refactorPlan{editOpts: o, files: files})
}

// ---- 核对 ----

// planEdit 核对 we 并算好每个文件改成什么样（主线程）：有一个文件不行就返回错误（带文件名），什么都不做；
// 什么都不改是 errNoEdit。结果按仓库在列表里的顺序、路径排。
func (lm Mod) planEdit(we lsp.WorkspaceEdit) ([]*refactorFile, error) {
	if len(we.ResourceOps) > 0 {
		return nil, errors.New(i18n.Tf("要建、改名或删文件（%s），Grove 不做这种编辑", we.ResourceOps[0]))
	}
	seen := map[string]bool{}
	var out []*refactorFile
	size, budget := 0, lm.h.Env().MaxRefactorBytes // 没开着的文件 raw 的合计和上限
	for _, fe := range we.Files {
		f, err := lm.planFile(we, fe)
		if err != nil {
			return nil, fmt.Errorf("%s%s%w", lm.shownPath(fe.Path), i18n.Colon(), err)
		}
		if f == nil {
			continue
		}
		key := f.real
		if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if seen[key] {
			return nil, fmt.Errorf("%s%s%s", lm.shownPath(fe.Path), i18n.Colon(), i18n.T("同一个文件出现了两次"))
		}
		seen[key] = true
		if size += len(f.raw); size > budget {
			return nil, errors.New(i18n.Tf("要改的没打开的文件合计超过 %d MB", budget>>20))
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		return nil, errNoEdit
	}
	rank := map[*repo.Repo]int{}
	for i, r := range lm.h.Repos() {
		rank[r] = i
	}
	slices.SortStableFunc(out, func(x, y *refactorFile) int {
		return cmp.Or(cmp.Compare(rank[x.repo], rank[y.repo]), strings.Compare(x.rel, y.rel))
	})
	return out, nil
}

// shownPath 是提示里写的路径：仓库里的写 仓库/路径（repo.Path），别的写 ~ 开头的绝对路径。
func (lm Mod) shownPath(abs string) string {
	if r, rel := lm.h.RepoOfPath(filepath.Clean(abs)); r != nil {
		return repo.Path(lm.h.Repos(), r.Name, rel)
	}
	return files.Tilde(abs)
}

// planFile 核对 we 里的一个文件 fe（见 planEdit）；没有改动时返回 nil, nil。
func (lm Mod) planFile(we lsp.WorkspaceEdit, fe lsp.FileEdit) (*refactorFile, error) {
	if len(fe.Edits) == 0 && len(fe.Positions) == 0 {
		return nil, nil
	}
	if fe.Path == "" || !filepath.IsAbs(fe.Path) {
		return nil, errors.New(i18n.T("不是本机上的文件"))
	}
	abs := filepath.Clean(fe.Path)
	r, rel := lm.h.RepoOfPath(abs)
	if r == nil {
		return nil, errors.New(i18n.T("不在工作区的仓库里"))
	}
	if files.HasDotGit(rel) {
		return nil, errors.New(i18n.T("在 .git 里面"))
	}
	real, realRel, err := files.ConfinedPath(r.Root, fe.Path)
	if err != nil {
		switch {
		case errors.Is(err, files.ErrDotGit):
			return nil, errors.New(i18n.T("在 .git 里面"))
		case errors.Is(err, files.ErrOutsideRoot):
			return nil, errors.New(i18n.T("是指向仓库外的符号链接"))
		case os.IsNotExist(err):
			return nil, errors.New(i18n.T("文件不见了"))
		}
		return nil, err
	}
	if _, err := filepath.EvalSymlinks(abs); err != nil {
		if os.IsNotExist(err) {
			return nil, errors.New(i18n.T("文件不见了"))
		}
		return nil, err
	}
	f := &refactorFile{
		root:    r.Root,
		rel:     rel,
		realRel: realRel,
		repo:    r,
		abs:     filepath.Join(r.Root, filepath.FromSlash(rel)),
		real:    real,
	}
	if fe.Open {
		return f, lm.planOpen(f, fe)
	}
	if tabs := lm.h.DocsOn(real); len(tabs) > 0 {
		d := tabs[max(0, slices.IndexFunc(tabs, func(d *docs.Doc) bool { return d.Rel == rel }))]
		if i := slices.IndexFunc(tabs, (*docs.Doc).Modified); i >= 0 {
			d = tabs[i] // 同一个文件开了两个标签（链接和它指着的）：改了没存的那个说了算
		}
		if !d.Loading {
			return f, lm.planUnsent(f, d, we, fe)
		}
	}
	if lm.h.Unsaved(real) {
		return nil, errors.New(i18n.T("在编辑器里改了还没保存"))
	}
	return f, lm.planDisk(f, we, fe)
}

// planOpen 是服务器打开着的文档：对着的要是这个窗口的缓冲区、还是那一版。
func (lm Mod) planOpen(f *refactorFile, fe lsp.FileEdit) error {
	b, _ := fe.Holder.(*text.Buffer)
	var d *docs.Doc
	for _, x := range lm.h.AllDocs() {
		if x.IsFile() && x.Buf != nil && x.Buf == b {
			d = x
			break
		}
	}
	switch {
	case b == nil || d == nil:
		return errors.New(i18n.T("在别的窗口里开着，或者标签已经关了"))
	case filepath.Clean(d.Abs) != filepath.Clean(fe.Path):
		return errors.New(i18n.T("标签换了文件"))
	case !d.Editable():
		return errors.New(i18n.T("只读"))
	case b.Version() != fe.Version:
		return errors.New(i18n.T("语言服务器算完之后又改了"))
	}
	return lm.planBuffer(f, d, fe.Edits)
}

// planUnsent 是这个窗口开着、但服务器没打开的文件（服务器按磁盘算的）：缓冲区要和磁盘一样（没改、磁盘没在别处改），
// 位置按缓冲区的文字换算。
func (lm Mod) planUnsent(f *refactorFile, d *docs.Doc, we lsp.WorkspaceEdit, fe lsp.FileEdit) error {
	switch {
	case !d.Editable():
		return errors.New(i18n.T("只读"))
	case d.Modified():
		return errors.New(i18n.T("在编辑器里改了还没保存，语言服务器是按磁盘上的算的"))
	case d.NeedsOverwrite():
		return errors.New(i18n.T("磁盘上的在别处改了，编辑器里的是旧的"))
	}
	edits, err := diskEdits(we, fe, d.Buf.String(), d.Enc)
	if err != nil {
		return err
	}
	return lm.planBuffer(f, d, edits)
}

// planBuffer 记下对缓冲区的改动（偏移是缓冲区现在的文字里的）。
func (lm Mod) planBuffer(f *refactorFile, d *docs.Doc, es []lsp.Edit) error {
	txt := d.Buf.String()
	if err := checkEdits(es, len(txt)); err != nil {
		return err
	}
	f.d, f.buf, f.ver, f.n, f.es, f.old = d, d.Buf, d.Buf.Version(), len(es), es, txt
	f.edits = make([]text.Edit, len(es))
	for i, e := range es {
		f.edits[i] = text.Edit{Start: e.Start, End: e.End, Text: normalizeEditText(e.NewText, "\n")}
	}
	return nil
}

// planDisk 是没开着的文件：按已限域的 f.real 经 ReadRegular 安全读盘、认编码（只改 UTF-8 的，带不带 BOM 都行），
// 在解出来的文字上改（换行原样），按原来的编码编回。
func (lm Mod) planDisk(f *refactorFile, we lsp.WorkspaceEdit, fe lsp.FileEdit) error {
	raw, fi, err := files.ReadRegular(f.real, lspMaxBytes)
	switch {
	case os.IsNotExist(err):
		return errors.New(i18n.T("文件不见了"))
	case errors.Is(err, files.ErrNotRegular):
		return errors.New(i18n.T("不是普通文件"))
	case errors.Is(err, files.ErrTooLarge):
		return errors.New(i18n.T("文件超过 2 MB"))
	case err != nil:
		return err
	case fi.Mode().Perm()&0o200 == 0:
		return errors.New(i18n.T("只读"))
	}
	text, denc, editable := textenc.Decode(raw)
	switch {
	case denc == textenc.Binary:
		return errors.New(i18n.T("是二进制文件"))
	case !editable:
		return errors.New(i18n.T("编码编不回原样（会丢字）"))
	case denc.Family() != textenc.UTF8:
		return errors.New(i18n.Tf("编码是 %s，只改 UTF-8 的文件", denc.Label()))
	}
	es, err := diskEdits(we, fe, text, denc)
	if err != nil {
		return err
	}
	if err := checkEdits(es, len(text)); err != nil {
		return err
	}
	if textenc.Encode(applyEdits(text, es), denc) == nil { // 只核对编得回：结果不留，应用时现算
		return errors.New(i18n.Tf("编不回 %s", denc.Label()))
	}
	f.raw, f.sum, f.mode, f.denc, f.n, f.es = raw, sha256.Sum256(raw), fi.Mode().Perm(), denc, len(es), es
	return nil
}

// diskEdits 把服务器按磁盘上的算的改动（fe.Positions）换成 s 里的字节偏移；s 是那个文件按 enc 解出来的文字（去掉了 BOM）。
func diskEdits(we lsp.WorkspaceEdit, fe lsp.FileEdit, s string, enc textenc.Encoding) ([]lsp.Edit, error) {
	ps := fe.Positions
	if enc == textenc.UTF8BOM {
		ps = slices.Clone(ps)
		for i := range ps {
			r := &ps[i].Range
			r.Start, r.End = lsp.TrimBOM(we.Server, r.Start, we.Encoding), lsp.TrimBOM(we.Server, r.End, we.Encoding)
		}
	}
	return lsp.ResolveEdits(s, ps, we.Encoding)
}

// checkEdits 核对改动排好序、互不重叠、都在文字里（n 是文字的长度）。
func checkEdits(es []lsp.Edit, n int) error {
	at := 0
	for _, e := range es {
		if e.Start < at || e.End < e.Start || e.End > n {
			return errors.New(i18n.T("改动重叠或超出文件"))
		}
		at = e.End
	}
	return nil
}

// normalizeEditText 把编辑的新文本里的换行都写成 eol：\r\n、单独的 \r、\n 都算换行（LSP 规定的三种，同编辑器）。
// 开着的缓冲区给 "\n"，没开着的文件给它多数行用的那种（applyEdits）。
func normalizeEditText(s, eol string) string {
	s = textenc.LF(s)
	if eol != "\n" {
		s = strings.ReplaceAll(s, "\n", eol)
	}
	return s
}

// applyEdits 把排好序、互不重叠的改动套到 text 上：新文本里的换行写成 text 这个文件用的那种（textenc.LineEnding：
// 多数行的，状态栏显示的那种；有新文本带换行才数，它要把 text 看一遍）。
func applyEdits(text string, es []lsp.Edit) string {
	var b strings.Builder
	b.Grow(len(text))
	at, eol := 0, ""
	for _, e := range es {
		b.WriteString(text[at:e.Start])
		nt := e.NewText
		if strings.ContainsAny(nt, "\r\n") {
			if eol == "" {
				eol = textenc.LineEnding(text)
			}
			nt = normalizeEditText(nt, eol)
		}
		b.WriteString(nt)
		at = e.End
	}
	b.WriteString(text[at:])
	return b.String()
}

// ---- 预览 ----

// openRefactor 开（或换掉）这个窗口的重构预览：之前那个没应用的算取消。先看的是从哪个文件开始的（改名的、选代码操作的
// 那个），它不在里面时是第一个。
func (lm Mod) openRefactor(p *refactorPlan) {
	lm.cancelRefactor(i18n.T("被新的编辑顶掉了"))
	from := lm.h.CurrentDoc()
	if p.redo != nil {
		from = p.redo.d
	}
	d := docs.NewRefactorPreview(i18n.Tf("预览: %s", p.title))
	d = lm.h.ShowTab(d)
	p.doc = d
	lm.st().edit.plan = p
	lm.showRefactorFile(p, max(0, slices.IndexFunc(p.files, func(f *refactorFile) bool { return f.buf != nil && f.d == from })))
}

// showRefactorFile 在预览里显示第 i 个文件的 diff。
func (lm Mod) showRefactorFile(p *refactorPlan, i int) {
	if i < 0 || i >= len(p.files) {
		return
	}
	p.sel = i
	f := p.files[i]
	crlf := func(s string) []byte { return []byte(strings.ReplaceAll(s, "\r\n", "\n")) } // 磁盘文件的换行原样留着，diff 里按行比
	old, nw := f.texts()
	p.doc.SetRefactorDiff(f.rel, crlf(old), crlf(nw))
}

// planOf 是预览标签 d 的那次编辑（d 不是现在的预览时 nil）。
func (lm Mod) planOf(d *docs.Doc) *refactorPlan {
	if p := lm.st().edit.plan; p != nil && d != nil && p.doc == d {
		return p
	}
	return nil
}

// RefactorFile 是预览里列的一个文件。
type RefactorFile struct {
	Rel  string
	N    int    // 几处
	Open bool   // 改的是开着的缓冲区（不写盘）
	Sel  bool   // 现在显示的
	I    int    // 给 SelectRefactorFile 的下标
	Why  string // 预览之后变了，不能照着改：怎么变的（"" 是没变）
}

// Row 是画在列表里的那一行：现在显示的是哪个文件不算，换一个不用重做行。
func (f RefactorFile) Row() RefactorFile {
	f.Sel = false
	return f
}

// RefactorGroup 是预览里一个仓库的那几个文件（涉及的仓库都列，按仓库在列表里的顺序）。
type RefactorGroup struct {
	Repo   string
	R      *repo.Repo
	Files  []RefactorFile
	N      int  // 这个仓库里一共几处
	Head   bool // 列表里有它的标题行；工作区只有一个仓库时没有，也就收不起来
	Folded bool // 在列表里收起了
	Stale  int  // 几个文件在预览之后变了
}

// RefactorGroups 是预览 d 按仓库分好组的文件（d 不是现在的预览时 nil）。
func (lm Mod) RefactorGroups(d *docs.Doc) []RefactorGroup {
	p := lm.planOf(d)
	if p == nil {
		return nil
	}
	var out []RefactorGroup
	var last *repo.Repo
	head := len(lm.h.Repos()) > 1
	for i, f := range p.files {
		if len(out) == 0 || last != f.repo {
			out = append(out, RefactorGroup{Repo: f.repo.Name, R: f.repo, Head: head, Folded: head && p.fold[f.repo]})
			last = f.repo
		}
		g := &out[len(out)-1]
		g.N += f.n
		why := f.why()
		if why != "" {
			g.Stale++
		}
		g.Files = append(g.Files, RefactorFile{Rel: f.rel, N: f.n, Open: f.buf != nil, Sel: i == p.sel, I: i, Why: why})
	}
	return out
}

// RefactorRow 是预览左边列表的一行：仓库标题（Head）或文件（Groups[G].Files[F]）。
type RefactorRow struct {
	Head bool
	G, F int
}

// RefactorRows 是预览 d 左边列表的行（收起的仓库只有标题，只有一个仓库时只有文件），顺带按选中的文件定列表的选中行（RefactorSel）。
func (lm Mod) RefactorRows(d *docs.Doc) ([]RefactorGroup, []RefactorRow) {
	p := lm.planOf(d)
	gs := lm.RefactorGroups(d)
	if p == nil {
		return nil, nil
	}
	var rows []RefactorRow
	p.row = -1
	for g, gr := range gs {
		if gr.Head {
			rows = append(rows, RefactorRow{Head: true, G: g, F: -1})
		}
		if gr.Folded {
			continue
		}
		for f, fl := range gr.Files {
			if fl.Sel {
				p.row = len(rows)
			}
			rows = append(rows, RefactorRow{G: g, F: f})
		}
	}
	return gs, rows
}

// RefactorSel 是预览 d 左边列表选中的行（RefactorRows 算的那行；d 不是现在的预览时 nil）。列表的控件状态归界面。
func (lm Mod) RefactorSel(d *docs.Doc) *int {
	p := lm.planOf(d)
	if p == nil {
		return nil
	}
	return &p.row
}

// FoldRefactorRepo 收起 / 展开预览 d 列表里第 g 个仓库（点了它的标题）。
func (lm Mod) FoldRefactorRepo(d *docs.Doc, g int) {
	p := lm.planOf(d)
	if p == nil {
		return
	}
	n := -1
	var last *repo.Repo
	for _, f := range p.files {
		if f.repo != last {
			n++
			last = f.repo
		}
		if n == g {
			if p.fold == nil {
				p.fold = map[*repo.Repo]bool{}
			}
			p.fold[f.repo] = !p.fold[f.repo]
			return
		}
	}
}

// RefactorTitle 是预览 d 那次编辑的名字（"重命名 a → b"、代码操作的标题）。
func (lm Mod) RefactorTitle(d *docs.Doc) string {
	if p := lm.planOf(d); p != nil {
		return p.title
	}
	return ""
}

// RefactorSummary 是预览顶栏的计数：N 处改动 · M 个文件 · K 个仓库（工作区只有一个仓库时不写）。
func (lm Mod) RefactorSummary(d *docs.Doc) string {
	p := lm.planOf(d)
	if p == nil {
		return i18n.T("这个预览已经用过或取消了")
	}
	n, repos := 0, map[*repo.Repo]bool{}
	for _, f := range p.files {
		n += f.n
		repos[f.repo] = true
	}
	text := i18n.Tn("%d 处改动", n) + " · " + i18n.Tn("%d 个文件", len(p.files))
	if len(lm.h.Repos()) > 1 {
		text += " · " + i18n.Tn("%d 个仓库", len(repos))
	}
	return text
}

// RefactorEffect 是预览顶栏的第二行：还没改，按“应用”会怎样——开着的改在编辑器里（只有一个时写名字），没开着的写盘。
// short 是地方窄时写的，只有数。
func (lm Mod) RefactorEffect(d *docs.Doc) (full, short string) {
	p := lm.planOf(d)
	if p == nil {
		return "", ""
	}
	var open []*refactorFile
	for _, f := range p.files {
		if f.buf != nil {
			open = append(open, f)
		}
	}
	n, disk := len(open), len(p.files)-len(open)
	switch {
	case n == 0:
		return i18n.Tn("还没改。应用后 %d 个文件写进磁盘。能撤销", disk), i18n.Tf("还没改。%d 个写盘，能撤销", disk)
	case disk == 0:
		short = i18n.T("还没改。只改编辑器里的，能撤销")
	default:
		short = i18n.Tf("还没改。%d 个改在编辑器里，%d 个写盘，都能撤销", n, disk)
	}
	name := path.Base(open[0].rel)
	switch {
	case n == 1 && disk == 0:
		full = i18n.Tf("还没改。应用后 %s 改在编辑器里，不保存。能撤销", name)
	case n == 1:
		full = i18n.Tn("还没改。应用后 %s 改在编辑器里，不保存；另外 %d 个文件写进磁盘。都能撤销", name, disk)
	case disk == 0:
		full = i18n.Tn("还没改。应用后 %d 个开着的文件改在编辑器里，不保存。能撤销", n)
	default:
		full = i18n.Tn("还没改。应用后 %d 个开着的文件改在编辑器里，不保存；另外 %d 个文件写进磁盘。都能撤销", n, disk)
	}
	return full, short
}

// why 是文件 f 现在不能照着预览改的原因（空 = 能）：核对没过，或者开着的在预览之后改了（便宜的检查，每帧画）。
func (f *refactorFile) why() string {
	if f.stale == "" && f.buf != nil && (f.d.Buf != f.buf || f.buf.Version() != f.ver) {
		return i18n.T("在预览之后改了")
	}
	return f.stale
}

// staleWhy 是 p 现在不能应用的原因（空 = 能）：哪个文件怎么了，不止一个时只写几个（列表里标着）。
func (lm Mod) staleWhy(p *refactorPlan) string {
	n, one := 0, ""
	for _, f := range p.files {
		if why := f.why(); why != "" {
			if n++; n == 1 {
				one = repo.Path(lm.h.Repos(), f.repo.Name, f.rel) + i18n.Colon() + why
			}
		}
	}
	if n > 1 {
		one = i18n.Tn("%d 个文件在预览之后变了", n)
	}
	if n > 0 && p.redo == nil {
		return i18n.Tf("%s。关掉预览，再选一次这个操作", one)
	}
	return one
}

// RefactorWhy 是预览 d 现在不能应用的原因（空 = 能）：用过了、正在重新算、有文件在预览之后变了。
func (lm Mod) RefactorWhy(d *docs.Doc) string {
	p := lm.planOf(d)
	switch {
	case p == nil:
		return i18n.T("这个预览已经用过或取消了")
	case p.asking.Waiting():
		return i18n.Tf("正在等 %s 给出要改的地方…", p.redo.srv)
	}
	return lm.staleWhy(p)
}

// SelectRefactorFile 是预览左边点了第 i 个文件。
func (lm Mod) SelectRefactorFile(d *docs.Doc, i int) {
	if p := lm.planOf(d); p != nil && i != p.sel {
		lm.showRefactorFile(p, i)
	}
}

// SelectRefactorRow 是预览左边的列表选中了第 row 行（↑ ↓、点击）：是文件行就换成它的 diff。
func (lm Mod) SelectRefactorRow(d *docs.Doc, row int) {
	gs, rows := lm.RefactorRows(d)
	if row < 0 || row >= len(rows) || rows[row].Head {
		return
	}
	r := rows[row]
	lm.SelectRefactorFile(d, gs[r.G].Files[r.F].I)
}

// CancelRefactor 是预览顶栏的“取消”：关掉预览（RemoveDoc 里算取消，什么都不写）。
func (lm Mod) CancelRefactor(d *docs.Doc) {
	if lm.h.HasTab(d) {
		lm.h.RemoveDoc(d)
	}
}

// RefactorClosed 是标签 d 关了（RemoveDoc）：是现在的预览就算取消。
func (lm Mod) RefactorClosed(d *docs.Doc) {
	if lm.planOf(d) != nil {
		lm.cancelRefactor(i18n.T("用户取消"))
	}
}

// cancelRefactor 取消没应用的那次（回服务器 applied=false），预览标签留给调用的处理。
func (lm Mod) cancelRefactor(why string) {
	p := lm.st().edit.plan
	if p == nil {
		return
	}
	lm.st().edit.plan = nil
	p.asking.Cancel()
	p.reply(false, why)
}

// ApplyRefactor 是预览顶栏的“应用”：再核对一遍，都没变才改——开着的改缓冲区（一个一步撤销、不存），没开着的写盘
// （记本地历史、记进撤销上次重构）。核对没过整个不做，预览留着：顶栏写原因，列表里标出是哪几个。
func (lm Mod) ApplyRefactor(d *docs.Doc) {
	p := lm.planOf(d)
	if p == nil || p.asking.Waiting() || slices.ContainsFunc(p.files, func(f *refactorFile) bool { return f.stale != "" }) {
		return
	}
	if !lm.recheck(p) {
		why := lm.staleWhy(p)
		lm.h.SayNot(i18n.Tf("没有应用：%v", why))
		p.reply(false, why)
		p.req = nil
		return
	}
	var done []Refactored
	for i, f := range p.files {
		res := Refactored{Repo: f.repo, Rel: f.rel, N: f.n}
		if f.buf != nil {
			f.buf.Edit(f.edits...)
		} else {
			res.Disk, res.Err = lm.writeRefactored(f)
		}
		done = append(done, res)
		if res.Err != nil { // 写不了就停：后面的一个都不写
			for _, f := range p.files[i+1:] {
				done = append(done, Refactored{Repo: f.repo, Rel: f.rel, Skipped: true})
			}
			break
		}
	}
	lm.st().edit.plan = nil
	lm.h.RemoveDoc(p.doc)
	if err := lm.h.Refactored(p.title, done); err != nil {
		p.reply(false, err.Error())
		return
	}
	p.applied()
}

// Refactored 是应用重构时一个文件做得怎么样，交给 Host.Refactored 说给用户、记下怎么撤销。
type Refactored struct {
	Repo    *repo.Repo
	Rel     string     // 仓库内的路径
	N       int        // 改了几处
	Disk    *Rewritten // 没开着、直接写了盘的；nil 是改在编辑器的缓冲区里，没保存
	Err     error      // 没写成
	Skipped bool       // 前面有一个没写成，没轮到它
}

// Rewritten 是一个直接写了盘的文件，撤销要的：（链接指着的）仓库内路径、原来的字节、写进去的字节的摘要、权限。
type Rewritten struct {
	Rel    string
	Before []byte
	Sum    [sha256.Size]byte
	Mode   os.FileMode
}

// writeRefactored 把没开着的文件 f 改好写盘（记本地历史），返回撤销要的。
func (lm Mod) writeRefactored(f *refactorFile) (*Rewritten, error) {
	out, rel := f.output(), cmp.Or(f.realRel, f.rel)
	err := lm.h.Recorded(filepath.Join(f.root, filepath.FromSlash(rel)), history.WhyRefactor, func() error { return files.WriteAtomicNoSync(f.real, out, f.mode) })
	return &Rewritten{Rel: rel, Before: f.raw, Sum: sha256.Sum256(out), Mode: f.mode}, err
}

// recheck 按现在的缓冲区和磁盘核对预览里的每个文件，都能照着改时为真；不能的在列表里标出来。
func (lm Mod) recheck(p *refactorPlan) bool {
	ok := true
	for _, f := range p.files {
		f.stale = lm.staleFile(f)
		ok = ok && f.stale == ""
	}
	return ok
}

// staleFile 是文件 f 现在不能照着预览改的原因（空 = 能）：要仓库还在，开着的还是那个缓冲区那一版，没开着的磁盘上还是那些字节、
// 权限没变，期间没在哪个窗口里开着改了。
func (lm Mod) staleFile(f *refactorFile) string {
	if lm.h.RepoFor(f.root) != f.repo {
		return i18n.T("仓库已经不在列表里了")
	}
	if f.buf != nil {
		if !slices.Contains(lm.h.LiveDocs(), f.d) || f.d.Buf != f.buf {
			return i18n.T("标签已经关了")
		}
		if f.buf.Version() != f.ver {
			return i18n.T("在预览之后改了")
		}
		if !f.d.Editable() {
			return i18n.T("只读")
		}
		return ""
	}
	if tabs := lm.h.DocsOn(f.real); len(tabs) > 0 {
		if slices.ContainsFunc(tabs, (*docs.Doc).Modified) {
			return i18n.T("在编辑器里改了还没保存")
		}
		return i18n.T("在预览之后打开了")
	}
	if lm.h.Unsaved(f.real) {
		return i18n.T("在编辑器里改了还没保存")
	}
	if real, _, err := files.ConfinedPath(f.root, f.abs); err != nil || real != f.real {
		return i18n.T("路径在预览之后变了")
	}
	raw, fi, err := files.ReadRegular(f.real, lspMaxBytes)
	switch {
	case os.IsNotExist(err):
		return i18n.T("文件不见了")
	case errors.Is(err, files.ErrTooLarge):
		return i18n.T("文件超过 2 MB")
	case errors.Is(err, files.ErrNotRegular) || err == nil && fi.Mode().Perm() != f.mode:
		return i18n.T("权限或类型在预览之后变了")
	case err != nil:
		return err.Error()
	case sha256.Sum256(raw) != f.sum:
		return i18n.T("磁盘上的在预览之后改了")
	}
	return ""
}

// ---- 服务器发来的 applyEdit ----

// lspApplyEdit 是服务器在执行命令之后发来的 workspace/applyEdit（主线程，lsp 已经核过令牌）：
// 这个窗口在等自己发给这个服务器的命令时才接，走同一个口（applyWorkspaceEdit），结果回给服务器；别的时候
// （包括在等的是另一个服务器的命令）一律拒绝。
func (lm Mod) lspApplyEdit(req *lsp.ApplyEditRequest) {
	if lm.st().edit.cmdBy[req.Server] == 0 {
		req.Reply(false, "Grove 不接受语言服务器主动改文件")
		return
	}
	lm.applyWorkspaceEdit(req.Edit, editOpts{title: cmp.Or(req.Title, req.Label, req.Command), req: req})
}
