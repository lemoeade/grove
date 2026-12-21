package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/workspace"
)

// 这个文件是文件树里的文件操作：新建文件 / 文件夹、行内重命名、移到废纸篓。都只在用户点了菜单或
// 按了快捷键、再在输入框里按回车（或在确认框里点了按钮）之后才做；移到废纸篓先确认。做完马上重读
// 文件列表和 git 状态（监听也会报，这里先读让界面立刻跟上），并在输出栏记一条。

// EditKind 是文件树里正在输入的名字是干什么用的。
type EditKind int

const (
	EditNewFile EditKind = iota + 1
	EditNewDir
	EditRename
)

// TreeEdit 是文件树里正在输入的名字：新建时是插在目标目录下面第一行的输入框，重命名时是那一行本身。
// 回车提交，Esc 或焦点离开取消。
type TreeEdit struct {
	Repo  *Repo
	Kind  EditKind
	Dir   string // 新建：放在哪个目录下（仓库内路径，空为仓库根）
	Path  string // 重命名：原来的路径
	IsDir bool   // 新建文件夹，或重命名的是目录
	Name  string // 输入框里的字
	Err   string // 名字不行的原因，显示在输入框下面

}

// Label 是输入框的无障碍名字。
func (e *TreeEdit) Label() string {
	switch e.Kind {
	case EditNewFile:
		return i18n.T("新文件名")
	case EditNewDir:
		return i18n.T("新文件夹名")
	}
	return i18n.T("新名字")
}

// Placeholder 是空输入框里的提示。
func (e *TreeEdit) Placeholder() string {
	if e.Kind == EditRename {
		return ""
	}
	return i18n.T("可以带子目录，如 docs/a.md")
}

// Stem 是重命名时一开始选中的那段：文件选扩展名之前，目录选全部（rune 计）。
func (e *TreeEdit) Stem() int {
	name := e.Name
	if !e.IsDir {
		if i := strings.LastIndexByte(name, '.'); i > 0 {
			name = name[:i]
		}
	}
	return utf8.RuneCountInString(name)
}

// FileOpTarget 是 ⌘N / ⇧⌘N 把新东西放在哪：文件树有焦点时按选中的那行（目录就是它，文件是它所在的目录，
// 仓库行是仓库根；见 PasteDir），否则是当前标签的文件所在的目录，再不然是当前仓库的根。不往指向目录的链接里放
// （files.Tree.OutsideLinks）。
func (tr TreeMod) FileOpTarget() (*Repo, string) {
	if tr.st().focused {
		if row, ok := tr.TreeRowAt(tr.st().Sel); ok && row.Note == "" && !row.Edit {
			return row.Repo, PasteDir(row)
		}
	}
	if d := tr.a.Ed().CurrentDoc(); d != nil && d.IsFile() {
		if r := tr.a.RepoFor(d.Root); r != nil {
			return r, FilesOf(r).OutsideLinks(files.DirOf(d.Rel))
		}
	}
	return tr.a.Ws.Current(), ""
}

// NewHere 是 ⌘N / ⇧⌘N：在 FileOpTarget 那里新建文件（folder 为 true 时是文件夹）。
func (tr TreeMod) NewHere(folder bool) {
	r, dir := tr.FileOpTarget()
	tr.StartNew(r, dir, folder)
}

// StartNew 在文件树里 dir 下面插一行输入框，输入名字回车后新建文件或文件夹。
func (tr TreeMod) StartNew(r *Repo, dir string, folder bool) {
	if r == nil {
		return
	}
	kind := EditNewFile
	if folder {
		kind = EditNewDir
	}
	tr.startEdit(&TreeEdit{Repo: r, Kind: kind, Dir: dir, IsDir: folder})
}

// StartRename 把文件树里 p 那一行换成输入框，改名字回车后重命名。
func (tr TreeMod) StartRename(r *Repo, p string, isDir bool) {
	if r == nil || p == "" {
		return
	}
	tr.startEdit(&TreeEdit{Repo: r, Kind: EditRename, Path: p, IsDir: isDir, Name: path.Base(p)})
}

func (tr TreeMod) startEdit(e *TreeEdit) {
	r := e.Repo
	tr.st().Edit = e
	if tr.st().Filter != "" {
		tr.SetFilter("")
	}
	if !TreeOf(r).Expanded {
		TreeOf(r).Expanded = true
	}
	tr.EnsureFiles(r)
	target := e.Dir
	if e.Kind == EditRename {
		target = files.DirOf(e.Path)
	}
	if target != "" {
		FilesOf(r).Reveal(target)
		FilesOf(r).SetOpen(target, true)
	}
	tr.st().cache.ver++
	tr.selectEditRow()
	tr.a.Ed().ShowSidebar(workspace.ModeFiles)
}

// selectEditRow 选中输入框那一行并滚到眼前（文件列表还没读到时读到后再滚）。开输入框时、文件列表变了之后调。
func (tr TreeMod) selectEditRow() {
	if i := slices.IndexFunc(tr.TreeRows(), func(row TreeRow) bool { return row.Edit }); i >= 0 {
		tr.setTreeSel(i)
		tr.a.Win().ListDo(ListFiles, ScrollIntoView, i)
		return
	}
	// 那一行没了：重命名的那个（新建时是目标目录）在外面删了、改了名，就收起来、键盘还给文件树。不收的话界面上没有
	// 输入框，树上的 F2、⌘⌫、⌘Z 却一直当还在输入。还在磁盘上的等着（被忽略的目录那几层重读之后才又有行）
	e := tr.st().Edit
	at := e.Dir
	if e.Kind == EditRename {
		at = e.Path
	}
	if at == "" || !FilesOf(e.Repo).Loaded {
		return
	}
	if _, err := os.Lstat(filepath.Join(e.Repo.Root, filepath.FromSlash(at))); err == nil && files.OnDisk(e.Repo.Root, at) == at {
		return
	}
	tr.CancelEdit()
	if tr.treeShown() {
		tr.a.Win().RequestFocus(FocusFiles)
	}
}

// CancelEdit 收起输入框，什么都不改；选中回到原来那行（新建时是目标目录）。焦点不动（失焦取消时
// 焦点已经去了别处）；按 Esc 取消的由界面把焦点还给文件树。
func (tr TreeMod) CancelEdit() {
	e := tr.st().Edit
	if e == nil {
		return
	}
	tr.st().Edit = nil
	tr.st().cache.ver++
	sel, dir := e.Path, e.IsDir
	if e.Kind != EditRename {
		sel, dir = e.Dir, true
	}
	tr.setTreeSel(rowOf(tr.TreeRows(), e.Repo, sel, dir))
}

// CommitEdit 是在输入框里按回车：名字不行就在输入框下面说为什么、输入框留着；行就新建或重命名。
// 返回做没做成（里面有工作区里别的仓库的文件夹改名先问，问的时候还没做）。
func (tr TreeMod) CommitEdit() bool {
	e := tr.st().Edit
	if e == nil {
		return false
	}
	name := strings.TrimSpace(e.Name)
	if !e.Repo.Plain {
		name = files.GitName(name) // 贴来的名字可能是拆开写的 é：建成、改成树里会列出来的那种写法
	}
	if base := path.Base(e.Path); e.Kind == EditRename && (name == base || e.Name == base) {
		tr.CancelEdit() // 没改（原来的名字前后就带着空格的也算）
		return false
	}
	if err := checkName(name, e.Kind != EditRename); err != nil {
		e.Err = err.Error()
		return false
	}
	r := e.Repo
	var rel string
	var err error
	var op FileOp
	switch e.Kind {
	case EditRename:
		rel = files.JoinPath(files.DirOf(e.Path), name)
		if also := tr.moveAlso(treeItem{r, e.Path}); also != "" {
			if _, _, err = planRename(r, e.Path, rel); err == nil { // 改不成的不用问，照常写在输入框下面
				tr.askRename(e, rel, also)
				return false
			}
			break
		}
		err = tr.rename(r, e.Path, rel)
		op = renameOp(r, e.Path, rel)
	default:
		// 已经有 docs 时敲的 DOCS/a.md 是 docs/a.md：照敲的记，树里多出一个 DOCS，标签也和 git 报的对不上
		rel = relOnDisk(r, files.JoinPath(e.Dir, strings.Trim(name, "/")))
		top := topNew(r.Root, rel) // 缺的上级目录一起建：撤销时整个拿走
		err = tr.create(r, rel, e.IsDir)
		what := i18n.T("新建文件 ")
		if e.IsDir {
			what = i18n.T("新建文件夹 ")
		}
		op = FileOp{Repo: r, Kind: OpCreate, To: []string{top}, Label: what + rel}
	}
	if err != nil {
		e.Err = err.Error()
		return false
	}
	tr.pushUndo(op)
	tr.st().Edit = nil
	tr.st().cache.ver++
	tr.st().revealLater = &revealReq{repo: r, rel: rel} // 文件列表重读好了再选中
	tr.LoadFiles(r)
	tr.a.Repos().RefreshRepo(r, WhyFileOp)
	if e.Kind == EditNewFile {
		tr.a.Ed().OpenFile(r, rel, true)
		tr.a.Win().RequestFocus(FocusEditor) // 新文件打开就能写
	} else {
		tr.a.Win().RequestFocus(FocusFiles)
	}
	return true
}

// renameOp 是把 r 的 from 改名成 to 的那一条撤销。
func renameOp(r *Repo, from, to string) FileOp {
	return FileOp{Repo: r, Kind: OpRename, From: []string{from}, To: []string{to}, Label: i18n.Tf("重命名 %s → %s", path.Base(from), path.Base(to))}
}

// askRename 收起输入框，问过再把 e 改名成 rel；also 是连带着的（moveAlso）。
func (tr TreeMod) askRename(e *TreeEdit, rel, also string) {
	r, from := e.Repo, e.Path
	tr.CancelEdit()
	tr.a.Win().ShowDialog(&ConfirmReq{Title: i18n.Tf("把“%s”改名为“%s”？", path.Base(from), path.Base(rel)), Message: also, Button: i18n.T("重命名"), back: FocusFiles, Fn: func() {
		if r.Gone() {
			return
		}
		op := renameOp(r, from, rel)
		if err := tr.rename(r, from, rel); err != nil {
			tr.a.Log(r, op.Label, err.Error(), true)
			tr.a.Fail(i18n.T("重命名失败"), err)
			return
		}
		tr.pushUndo(op)
		tr.landed(r, files.DirOf(rel), []string{rel})
	}})
}

// checkName 检查输入的名字：新建时可以带子目录（a/b.txt），重命名只能是一段。
func checkName(name string, slash bool) error {
	if name == "" {
		return errors.New(i18n.T("要有名字"))
	}
	if !slash && strings.Contains(name, "/") {
		return errors.New(i18n.T("名字里不能有 /"))
	}
	if strings.ContainsAny(name, "\x00\\") {
		return errors.New(i18n.T(`名字里不能有 \ 或 NUL`))
	}
	for _, part := range strings.Split(strings.Trim(name, "/"), "/") {
		switch {
		case part == "" || part == "." || part == "..":
			return errors.New(i18n.T("路径里不能有空的、. 或 .. 这样的一段"))
		case strings.EqualFold(part, ".git"):
			return errDotGit()
		case len(part) > 255:
			return errors.New(i18n.T("名字太长了"))
		}
	}
	return nil
}

// errDotGit 是名字或路径碰到 .git 时跟用户说的。
func errDotGit() error { return errors.New(i18n.T("不能用 .git 这个名字")) }

// confined 是 files.ConfinedPath，碰到 .git 的换成 errDotGit 那句。
func confined(root, target string) (real, rel string, err error) {
	if real, rel, err = files.ConfinedPath(root, target); errors.Is(err, files.ErrDotGit) {
		err = errDotGit()
	}
	return real, rel, err
}

// confinedEntry 找 root 里 rel 这一项在磁盘上的位置：上级目录解开链接、限制在仓库里（dir，相对仓库根是 dirRel），
// 最后一段 name 照原样，不跟着链接走——改名、移到废纸篓动的是链接本身，不是它指向的。
func confinedEntry(root, rel string) (dir, dirRel, name string, err error) {
	if files.HasDotGit(rel) {
		return "", "", "", errDotGit()
	}
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if dir, dirRel, err = confined(root, filepath.Dir(abs)); err != nil {
		return "", "", "", err
	}
	if name = filepath.Base(abs); name == "." || name == ".." || name == string(filepath.Separator) {
		return "", "", "", files.ErrOutsideRoot
	}
	return dir, dirRel, name, nil
}

// create 新建空文件（O_EXCL，已经有了就失败）或文件夹，缺的上级目录一起建；
// 建的目录记进 Extra，空的时候 git ls-files 列不出来也能在树里看到。
func (tr TreeMod) create(r *Repo, rel string, dir bool) error {
	abs := filepath.Join(r.Root, filepath.FromSlash(rel))
	real, _, err := confined(r.Root, abs)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(abs); err == nil {
		return fmt.Errorf(i18n.T("已经有 %s 了"), path.Base(rel))
	}
	if _, err := os.Lstat(real); err == nil {
		return fmt.Errorf(i18n.T("已经有 %s 了"), path.Base(rel))
	}
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		return err
	}
	what := i18n.T("新建文件 ")
	if dir {
		what = i18n.T("新建文件夹 ")
		if err := os.Mkdir(real, 0o755); err != nil {
			return friendly(err)
		}
	} else {
		f, err := os.OpenFile(real, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return friendly(err)
		}
		f.Close()
	}
	if FilesOf(r).Extra == nil {
		FilesOf(r).Extra = map[string]bool{}
	}
	FilesOf(r).Extra[rel] = dir
	for d := files.DirOf(rel); d != ""; d = files.DirOf(d) {
		if _, ok := FilesOf(r).Extra[d]; !ok {
			FilesOf(r).Extra[d] = true
		}
	}
	tr.a.Log(r, what+rel, "", false)
	return nil
}

// planRename 看 r 的 from 能不能改名成 to（磁盘上还没动），能就返回怎么改、是不是目录：目标已经有了的不行
// （files.RenameNew：看完之后才冒出来的也不盖），只改大小写的除外；源父目录与目标路径均经 files.ConfinedPath 限制在仓库根内
// （仍允许重命名仓库内的叶子符号链接）。
func planRename(r *Repo, from, to string) (do func() error, isDir bool, err error) {
	oldDir, _, oldName, err := confinedEntry(r.Root, from)
	if err != nil {
		return nil, false, err
	}
	oldReal := filepath.Join(oldDir, oldName)
	oldFi, err := os.Lstat(oldReal)
	if err != nil {
		return nil, false, friendly(err)
	}
	newDir, _, newName, err := confinedEntry(r.Root, to)
	if err != nil {
		return nil, false, err
	}
	newReal, move := filepath.Join(newDir, newName), files.RenameNew
	if fi, err := os.Lstat(newReal); err == nil {
		// 同一个文件也可能是它的另一个硬链接：那时系统的 rename 什么都不做就算成功
		if !os.SameFile(oldFi, fi) || hasEntry(newDir, newName) {
			return nil, false, fmt.Errorf(i18n.T("已经有 %s 了"), path.Base(to))
		}
		move = os.Rename // 只改大小写（包括仓库里的符号链接）
	} else if newReal, _, err = confined(r.Root, filepath.Join(r.Root, filepath.FromSlash(to))); err != nil {
		return nil, false, err
	}
	return func() error { return move(oldReal, newReal) }, oldFi.IsDir(), nil
}

// rename 改名（只改最后一段）或移动，能不能改见 planRename；打开着的标签跟着换路径，没保存的改动留着。
func (tr TreeMod) rename(r *Repo, from, to string) error {
	do, isDir, err := planRename(r, from, to)
	if err != nil {
		return err
	}
	if err := do(); err != nil {
		return friendly(err)
	}
	tr.a.Hist().localMoved(filepath.Join(r.Root, filepath.FromSlash(from)), filepath.Join(r.Root, filepath.FromSlash(to)), isDir)
	tr.a.Ed().filesMoved(r, from, to)
	FilesOf(r).Moved(from, to)
	if files.DirOf(from) != files.DirOf(to) { // 文件树里拖到别的目录
		tr.a.Log(r, i18n.Tf("移动 %s → %s", from, to), "", false)
	} else {
		tr.a.Log(r, i18n.Tf("重命名 %s → %s", from, to), "", false)
	}
	return nil
}

// hasEntry 是目录 dir 里有没有名字一字不差是 name 的一项；Lstat 在不分大小写的卷上 a.txt 也认作 A.txt。
func hasEntry(dir, name string) bool {
	ents, _ := os.ReadDir(dir)
	return slices.ContainsFunc(ents, func(e os.DirEntry) bool { return e.Name() == name })
}

// friendly 把文件系统的错误换成一句中文（路径用户已经知道，不再重复）。
func friendly(err error) error {
	switch {
	case errors.Is(err, fs.ErrExist):
		return errors.New(i18n.T("已经有同名的了"))
	case errors.Is(err, fs.ErrNotExist):
		return errors.New(i18n.T("原来的文件已经不在了"))
	case errors.Is(err, fs.ErrPermission):
		return errors.New(i18n.T("没有权限"))
	case errors.Is(err, syscall.ENOTDIR):
		return errors.New(i18n.T("路径里有一段是文件，不是目录"))
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err
	}
	return err
}

// TrashPath 先确认，再把仓库里的文件或目录移到废纸篓（Finder 里能找回）。没改过的标签跟着关掉，
// 改了没保存的留着。
func (tr TreeMod) TrashPath(r *Repo, p string, isDir bool) {
	what, msg := i18n.T("文件"), i18n.T("可以在废纸篓里找回。")
	if isDir {
		what, msg = i18n.T("文件夹"), i18n.Tf("里面的文件会一起移过去，%s", msg)
	}
	msg += tr.trashAlso([]treeItem{{r, p}})
	tr.a.Ask(i18n.Tf("把%s“%s”移到废纸篓？", what, path.Base(p)), msg, i18n.T("移到废纸篓"), func() {
		if r.Gone() {
			return
		}
		tr.trash(r, p)
	})
}

// trashAlso 是移到废纸篓的问话里 items 连带着的：里面还有工作区里的别的仓库（外层的树不列它，看不出来会一起走）、
// 改了没保存的标签（那些仓库里的也算）。没有就是空。
func (tr TreeMod) trashAlso(items []treeItem) string {
	inner := repoNames(tr.innerRepos(items))
	dirty := 0
	for _, d := range tr.a.Ed().LiveDocs() {
		if d.IsFile() && d.Copy == 0 && d.Modified() && slices.ContainsFunc(items, func(it treeItem) bool { return it.holds(d.Abs) }) {
			dirty++
		}
	}
	msg := ""
	if len(inner) > 0 {
		msg += "\n" + i18n.Tf("里面还有工作区里的仓库，会一起移过去：%s", strings.Join(inner, ", "))
	}
	if dirty > 0 {
		msg += i18n.Tn("\n有 %d 个打开的标签改了没保存，它们会留着。", dirty)
	}
	return msg
}

// moveAlso 是改名、移动、撤销它们的问话里 items 连带着的：里面还有工作区里的别的仓库。工作区按路径记着它们，路径一变就打不开了，
// 那里没保存的标签也存不回去；改回原来的路径就又好了。没有就是空，不用为这个问。
func (tr TreeMod) moveAlso(items ...treeItem) string {
	inner := tr.innerRepos(items)
	if len(inner) == 0 {
		return ""
	}
	msg := i18n.Tf("里面还有工作区里的仓库：%s。路径变了它们就打不开了，要在新的位置重新添加；改回原来的路径就恢复。", strings.Join(repoNames(inner), ", "))
	dirty := 0
	for _, d := range tr.a.Ed().LiveDocs() {
		if d.IsFile() && d.Copy == 0 && d.Modified() && slices.ContainsFunc(inner, func(r *Repo) bool { return r.Root == d.Root }) {
			dirty++
		}
	}
	if dirty > 0 {
		msg += i18n.Tn("\n那里有 %d 个打开的标签改了没保存，路径变了就存不回去，先保存它们。", dirty)
	}
	return msg
}

// innerRepos 是工作区里套在 items 里面的别的仓库：外层的树不列它们，看不出来会一起走。
func (tr TreeMod) innerRepos(items []treeItem) []*Repo {
	var out []*Repo
	for _, r := range tr.a.Ws.Repos {
		if slices.ContainsFunc(items, func(it treeItem) bool { return it.repo != r && it.holds(r.Root) }) {
			out = append(out, r)
		}
	}
	return out
}

func repoNames(rs []*Repo) []string {
	names := make([]string, len(rs))
	for i, r := range rs {
		names[i] = r.Name
	}
	return names
}

// dirtyUnder 是 r 的 p（或它下面）有几个标签改了没保存。
func (tr TreeMod) dirtyUnder(r *Repo, p string) int {
	n := 0
	for _, d := range tr.a.Ed().LiveDocs() {
		if d.IsFile() && d.Root == r.Root && files.Under(d.Rel, p) && d.Modified() && d.Copy == 0 {
			n++
		}
	}
	return n
}

func (tr TreeMod) trash(r *Repo, p string) { tr.trashAll([]treeItem{{r, p}}) }

// treeItem 是要移走（废纸篓、改名、移动）的一项：仓库和仓库内路径。
type treeItem struct {
	repo *Repo
	path string
}

// holds 是磁盘路径 abs 是不是这一项或在它下面：套在里面的别的仓库里的也算，和它一起移走。
func (it treeItem) holds(abs string) bool {
	return files.Under(filepath.ToSlash(abs), filepath.ToSlash(filepath.Join(it.repo.Root, filepath.FromSlash(it.path))))
}

// treeItems 是 r 的这些路径。
func treeItems(r *Repo, paths []string) []treeItem {
	items := make([]treeItem, len(paths))
	for i, p := range paths {
		items[i] = treeItem{r, p}
	}
	return items
}

// trashAll 在后台依次把 items 移到废纸篓，遇到移不动的就停下（前面的已经移了）。每项记一条日志，
// 没改过的标签跟着关掉，最后每个碰过的仓库重读一次文件列表和状态。
func (tr TreeMod) trashAll(items []treeItem) {
	trash := tr.a.W.Host.Trash
	ws := wsScope(tr.a)
	// 写操作：换了工作区、关了窗口也照样记日志、报错，所以不挂会取消的 scope；但只在同一工作区仍活着时改标签和文件树状态
	core.Go(keepScope(tr.a), func(context.Context) (int, error) {
		n := 0
		for ; n < len(items); n++ {
			it := items[n]
			dir, dirRel, name, err := confinedEntry(it.repo.Root, it.path)
			if err != nil {
				return n, err
			}
			target := filepath.Join(dir, name)
			// 仓库根仅因 darwin 系统根符号链接（/var、/tmp）不同于 realRoot 时，仍保留根前缀并沿已展开的 dirRel 拼目标
			if realRoot, rerr := filepath.EvalSymlinks(it.repo.Root); rerr == nil && normalizeDarwinRoot(filepath.Clean(it.repo.Root)) == filepath.Clean(realRoot) {
				target = filepath.Join(it.repo.Root, filepath.FromSlash(dirRel), name)
			}
			if err := trash(target); err != nil {
				return n, err
			}
		}
		return n, nil
	}, func(n int, err error) {
		var repos []*Repo
		for _, it := range items[:n] {
			r, p := it.repo, it.path
			tr.a.Log(r, i18n.Tf("移到废纸篓 %s", p), "", false)
			if ws.Alive() {
				for _, d := range slices.Clone(tr.a.Ed().AllDocs()) {
					if d.IsFile() && it.holds(d.Abs) && !d.Modified() {
						tr.a.Ed().RemoveDoc(d)
					}
				}
			}
			FilesOf(r).Removed(p)
			if !slices.Contains(repos, r) {
				repos = append(repos, r)
			}
		}
		if err != nil {
			it := items[n]
			tr.a.Log(it.repo, i18n.Tf("移到废纸篓 %s", it.path), err.Error(), true)
			tr.a.Fail(i18n.T("移到废纸篓失败"), err)
		}
		if !ws.Alive() {
			return
		}
		for _, r := range repos {
			if !r.Gone() {
				tr.LoadFiles(r)
				tr.a.Repos().RefreshRepo(r, WhyFileOp)
			}
		}
	})
}

// Input 是输入框里的名字（控件绑着它，改了调 EditChanged）。
func (e *TreeEdit) Input() *string { return &e.Name }

// EditChanged 是文件树输入框里的名字改了：先不说名字哪里不行，等再回车。
func (tr TreeMod) EditChanged() {
	if tr.st().Edit != nil {
		tr.st().Edit.Err = ""
	}
}
