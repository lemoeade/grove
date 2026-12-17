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
	if tr.a.Ws.Tree.focused {
		if row, ok := tr.TreeRowAt(tr.a.Ws.Tree.Sel); ok && row.Note == "" && !row.Edit {
			return row.Repo, PasteDir(row)
		}
	}
	if d := tr.edTabs().CurrentDoc(); d != nil && d.IsFile() && d.Root != "" {
		if r := tr.repoByRoot(d.Root); r != nil {
			return r, FilesOf(r).OutsideLinks(files.DirOf(d.Rel))
		}
	}
	return tr.a.Ws.Current(), ""
}

func (tr TreeMod) repoByRoot(root string) *Repo {
	for _, r := range tr.a.Ws.Repos {
		if r.Root == root {
			return r
		}
	}
	return nil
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
	tr.a.Ws.Tree.Edit = e
	if tr.a.Ws.Tree.Filter != "" {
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
	tr.a.Ws.Tree.cache.ver++
	tr.selectEditRow()
	tr.edOpen().ShowSidebar(workspace.ModeFiles)
}

// selectEditRow 选中输入框那一行并滚到眼前（文件列表还没读到时读到后再滚）。
func (tr TreeMod) selectEditRow() {
	if i := slices.IndexFunc(tr.TreeRows(), func(row TreeRow) bool { return row.Edit }); i >= 0 {
		tr.setTreeSel(i)
		tr.win().ListDo(ListFiles, ScrollIntoView, i)
	}
}

// CancelEdit 收起输入框，什么都不改；选中回到原来那行（新建时是目标目录）。焦点不动（失焦取消时
// 焦点已经去了别处）；按 Esc 取消的由界面把焦点还给文件树。
func (tr TreeMod) CancelEdit() {
	e := tr.a.Ws.Tree.Edit
	if e == nil {
		return
	}
	tr.a.Ws.Tree.Edit = nil
	tr.a.Ws.Tree.cache.ver++
	sel, dir := e.Path, e.IsDir
	if e.Kind != EditRename {
		sel, dir = e.Dir, true
	}
	tr.setTreeSel(rowOf(tr.TreeRows(), e.Repo, sel, dir))
}

// CommitEdit 是在输入框里按回车：名字不行就在输入框下面说为什么、输入框留着；行就新建或重命名。
// 返回做没做成。
func (tr TreeMod) CommitEdit() bool {
	e := tr.a.Ws.Tree.Edit
	if e == nil {
		return false
	}
	name := strings.TrimSpace(e.Name)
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
		err = tr.rename(r, e.Path, rel)
		op = FileOp{Repo: r, Kind: OpRename, From: []string{e.Path}, To: []string{rel},
			Label: i18n.Tf("重命名 %s → %s", path.Base(e.Path), name)}
	default:
		rel = files.JoinPath(e.Dir, strings.Trim(name, "/"))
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
	tr.a.Ws.Tree.Edit = nil
	tr.a.Ws.Tree.cache.ver++
	tr.a.Ws.Tree.revealLater = &revealReq{repo: r, rel: rel} // 文件列表重读好了再选中
	tr.LoadFiles(r)
	tr.repos().RefreshRepo(r, WhyFileOp)
	if e.Kind == EditNewFile {
		tr.edOpen().OpenFile(r, rel, true)
		tr.win().RequestFocus(FocusEditor) // 新文件打开就能写
	} else {
		tr.win().RequestFocus(FocusFiles)
	}
	return true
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
			return errors.New(i18n.T("不能用 .git 这个名字"))
		case len(part) > 255:
			return errors.New(i18n.T("名字太长了"))
		}
	}
	return nil
}

// create 新建空文件（O_EXCL，已经有了就失败）或文件夹，缺的上级目录一起建；
// 建的目录记进 Extra，空的时候 git ls-files 列不出来也能在树里看到。
func (tr TreeMod) create(r *Repo, rel string, dir bool) error {
	abs := filepath.Join(r.Root, filepath.FromSlash(rel))
	real, _, err := files.ConfinedPath(r.Root, abs)
	if err != nil {
		if errors.Is(err, files.ErrDotGit) {
			return errors.New(i18n.T("不能用 .git 这个名字"))
		}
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

// rename 改名（只改最后一段）：目标已经有了就不改（macOS 的 rename 会覆盖），只改大小写的除外；
// 源父目录与目标路径均经 files.ConfinedPath 限制在仓库根内（仍允许重命名仓库内的叶子符号链接）；打开着的标签跟着换路径，没保存的改动留着。
func (tr TreeMod) rename(r *Repo, from, to string) error {
	if files.HasDotGit(from) || files.HasDotGit(to) {
		return errors.New(i18n.T("不能用 .git 这个名字"))
	}
	oldAbs := filepath.Join(r.Root, filepath.FromSlash(from))
	newAbs := filepath.Join(r.Root, filepath.FromSlash(to))
	parentReal, _, err := files.ConfinedPath(r.Root, filepath.Dir(oldAbs))
	if err != nil {
		if errors.Is(err, files.ErrDotGit) {
			return errors.New(i18n.T("不能用 .git 这个名字"))
		}
		return err
	}
	oldBase := filepath.Base(oldAbs)
	if oldBase == "." || oldBase == ".." || oldBase == string(filepath.Separator) || files.HasDotGit(oldBase) {
		return files.ErrOutsideRoot
	}
	oldReal := filepath.Join(parentReal, oldBase)
	oldFi, err := os.Lstat(oldReal)
	if err != nil {
		return friendly(err)
	}
	newParentReal, _, err := files.ConfinedPath(r.Root, filepath.Dir(newAbs))
	if err != nil {
		if errors.Is(err, files.ErrDotGit) {
			return errors.New(i18n.T("不能用 .git 这个名字"))
		}
		return err
	}
	newBase := filepath.Base(newAbs)
	if newBase == "." || newBase == ".." || newBase == string(filepath.Separator) || files.HasDotGit(newBase) {
		return files.ErrOutsideRoot
	}
	newCand := filepath.Join(newParentReal, newBase)
	var newReal string
	if fi, serr := os.Lstat(newCand); serr == nil {
		// 同一个文件也可能是它的另一个硬链接：那时系统的 rename 什么都不做就算成功
		if !os.SameFile(oldFi, fi) || hasEntry(newParentReal, newBase) {
			return fmt.Errorf(i18n.T("已经有 %s 了"), path.Base(to))
		}
		// 仅大小写改名（包括仓库内的叶子符号链接）：直接落在已校验的 newParentReal 内，不展开叶子链接
		newReal = newCand
	} else {
		newReal, _, err = files.ConfinedPath(r.Root, newAbs)
		if err != nil {
			if errors.Is(err, files.ErrDotGit) {
				return errors.New(i18n.T("不能用 .git 这个名字"))
			}
			return err
		}
	}
	if err := os.Rename(oldReal, newReal); err != nil {
		return friendly(err)
	}
	tr.hist().localMoved(oldAbs, newAbs, oldFi.IsDir())
	for _, d := range tr.edTabs().LiveDocs() {
		if d.IsFile() && d.Root == r.Root && files.Under(d.Rel, from) {
			d.Moved(to + d.Rel[len(from):])
		}
	}
	tr.edTabs().sidePreviewsMoved()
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
	if n := tr.dirtyUnder(r, p); n > 0 {
		msg += i18n.Tn("\n有 %d 个打开的标签改了没保存，它们会留着。", n)
	}
	tr.a.Ask(i18n.Tf("把%s“%s”移到废纸篓？", what, path.Base(p)), msg, i18n.T("移到废纸篓"), func() {
		if r.Gone() {
			return
		}
		tr.trash(r, p)
	})
}

func (tr TreeMod) dirtyUnder(r *Repo, p string) int {
	n := 0
	for _, d := range tr.edTabs().LiveDocs() {
		if d.IsFile() && d.Root == r.Root && files.Under(d.Rel, p) && d.Modified() && d.Copy == 0 {
			n++
		}
	}
	return n
}

func (tr TreeMod) trash(r *Repo, p string) { tr.trashAll([]trashItem{{r, p}}) }

// trashItem 是要移到废纸篓的一项：仓库和仓库内路径。
type trashItem struct {
	repo *Repo
	path string
}

// trashAll 在后台依次把 items 移到废纸篓，遇到移不动的就停下（前面的已经移了）。每项记一条日志，
// 没改过的标签跟着关掉，最后每个碰过的仓库重读一次文件列表和状态。
func (tr TreeMod) trashAll(items []trashItem) {
	trash := tr.a.W.Host.Trash
	ws := wsScope(tr.a)
	// 写操作：换了工作区、关了窗口也照样记日志、报错，所以不挂会取消的 scope；但只在同一工作区仍活着时改标签和文件树状态
	core.Go(keepScope(tr.a), func(context.Context) (int, error) {
		n := 0
		for ; n < len(items); n++ {
			it := items[n]
			if files.HasDotGit(it.path) {
				return n, errors.New(i18n.T("不能用 .git 这个名字"))
			}
			abs := filepath.Join(it.repo.Root, filepath.FromSlash(it.path))
			parentReal, parentRel, err := files.ConfinedPath(it.repo.Root, filepath.Dir(abs))
			if err != nil {
				if errors.Is(err, files.ErrDotGit) {
					return n, errors.New(i18n.T("不能用 .git 这个名字"))
				}
				return n, err
			}
			base := filepath.Base(abs)
			if base == "." || base == ".." || base == string(filepath.Separator) || files.HasDotGit(base) {
				return n, files.ErrOutsideRoot
			}
			target := filepath.Join(parentReal, base)
			// 仓库根仅因 darwin 系统根符号链接（/var、/tmp）不同于 realRoot 时，仍保留根前缀并沿已展开的 parentRel 拼目标
			if realRoot, rerr := filepath.EvalSymlinks(it.repo.Root); rerr == nil && normalizeDarwinRoot(filepath.Clean(it.repo.Root)) == filepath.Clean(realRoot) {
				target = filepath.Join(it.repo.Root, filepath.FromSlash(parentRel), base)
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
				for _, d := range slices.Clone(tr.edTabs().AllDocs()) {
					if d.IsFile() && d.Root == r.Root && files.Under(d.Rel, p) && !d.Modified() {
						tr.edTabs().RemoveDoc(d)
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
			tr.a.Fail(i18n.T("没能移到废纸篓"), err)
		}
		if !ws.Alive() {
			return
		}
		for _, r := range repos {
			if !r.Gone() {
				tr.LoadFiles(r)
				tr.repos().RefreshRepo(r, WhyFileOp)
			}
		}
	})
}

// Input 是输入框里的名字（控件绑着它，改了调 EditChanged）。
func (e *TreeEdit) Input() *string { return &e.Name }

// EditChanged 是文件树输入框里的名字改了：先不说名字哪里不行，等再回车。
func (tr TreeMod) EditChanged() {
	if tr.a.Ws.Tree.Edit != nil {
		tr.a.Ws.Tree.Edit.Err = ""
	}
}
