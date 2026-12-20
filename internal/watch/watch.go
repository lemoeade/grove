// Package watch 盯着一个仓库：工作区里除了 .git、node_modules 和被 git 忽略的目录都看，.git 里只看
// HEAD、index、packed-refs 这些、refs/、reftable/ 和 worktrees/<名字>（objects、logs 等不看）。变化合并 300 ms（一直在变时最多 1 s）
// 之后报一次，由 app 统一重读状态。
//
// 用 mygo.WatchFiles 的 HintsOnly 模式：不留快照、不 stat 文件，只知道哪个目录里有东西变了。
// 这就够了，因为变了之后反正要重读 git status、文件列表和打开的文件；macOS 上整棵树只占一个 FSEvents
// 流，几十万个文件的仓库也不会碰到条目上限。
package watch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 合并时间：最后一次变化之后等 Debounce 再报，一直在变时离第一次变化最多 MaxDelay 就报。
const (
	Debounce = 300 * time.Millisecond
	MaxDelay = time.Second
)

// ignoredTTL 之后再有变化，就重读一次被忽略的目录（.gitignore 可能改了、新建了 dist/ 之类）。
const ignoredTTL = 30 * time.Second

// ErrGone 是仓库目录（或它的 git 目录）被删掉、移走了。
var ErrGone = errors.New("目录不见了")

// MaxDirs 是一批变化最多记几个目录，再多就当 Full。
const MaxDirs = 200

// Change 是合并过的一批变化。
type Change struct {
	Git   bool // .git 里变了：提交、暂存、切分支、拉取……
	Files bool // 工作区里的文件变了
	// Full 是工作区里说不清哪里变了：根下的文件（系统只给 "."）、系统丢了事件要全看、目录超过 MaxDirs 个。
	Full bool
	// Dirs 是 Files 且不 Full 时变了的目录（仓库内路径，去重，祖先在就不记子孙）：这个目录里、或下面
	// 哪一层有东西变了（系统把同一批里的子目录并到祖先上，所以只能当"这棵子树"看）。
	Dirs []string
}

// add 把 d 并进 c：路径取并集，祖先盖住子孙，超过 MaxDirs 个或有一边 Full 就 Full、路径清空。
func (c *Change) add(d Change) {
	c.Git, c.Files, c.Full = c.Git || d.Git, c.Files || d.Files, c.Full || d.Full
	for _, p := range d.Dirs {
		if c.Full {
			break
		}
		if slices.ContainsFunc(c.Dirs, func(q string) bool { return under(p, q) }) {
			continue
		}
		c.Dirs = slices.DeleteFunc(c.Dirs, func(q string) bool { return under(q, p) })
		c.Dirs = append(c.Dirs, p)
		c.Full = len(c.Dirs) > MaxDirs
	}
	if c.Full {
		c.Dirs = nil
	}
}

// under 是 p 就是目录 dir 或在它下面（仓库内路径）。
func under(p, dir string) bool {
	return p == dir || len(p) > len(dir) && p[len(dir)] == '/' && strings.HasPrefix(p, dir)
}

func (c Change) any() bool { return c.Git || c.Files }

// String 是给输出栏看的原因。
func (c Change) String() string {
	switch {
	case c.Git && c.Files:
		return i18n.T("文件和 .git 变了")
	case c.Git:
		return i18n.T(".git 变了")
	default:
		return i18n.T("文件变了")
	}
}

// Watcher 是一个仓库的监听。Close 可在任何 goroutine 调。
type Watcher struct {
	root      string
	ctx       context.Context
	cancel    context.CancelFunc
	events    chan Change
	ignored   atomic.Pointer[map[string]bool]
	loadedAt  time.Time   // 上次开始读忽略目录的时间，只有合并的 goroutine 读写
	reloading atomic.Bool // 后台正在重读忽略目录
	stopOnce  sync.Once
	onStop    func(error)
	wg        sync.WaitGroup
	plain     bool // 普通文件夹（StartPlain）：没有被忽略的目录要读
}

// Start 开始监听仓库 root。变化合并之后在监听的 goroutine 上调 onChange（调用方自己回主线程）；
// 监听停了（目录没了、系统出错）在监听的 goroutine 上调一次 onStop，之后不再调 onChange。
// Close 停掉的不调 onStop。
func Start(root string, onChange func(Change), onStop func(error)) (*Watcher, error) {
	_, commonDir, err := git.GitDirs(root)
	if err != nil {
		return nil, err
	}
	w := newWatcher(root, false, onStop)
	// .git 是 root 下的目录时 HEAD、index、refs 也在工作区这个监听里
	gitHere := within(root, commonDir)
	src := source{classify: workChange}
	if gitHere {
		src.stamp = (&gitStamper{dir: commonDir}).stamp
	}
	err = w.watch(root, func(p string, _ bool) bool { return w.ignoreWork(p, gitHere) }, src)
	// 链接的工作树、子模块：另外看公共的 git 目录，工作树自己的 HEAD、index 在它的 worktrees/<名字> 里
	if err == nil && !gitHere {
		err = w.watch(commonDir, ignoreGitDir, source{classify: func(string) Change { return Change{Git: true} }})
	}
	return w.start(onChange, err)
}

// StartPlain 和 Start 一样，但 root 是个不在 Git 仓库里的普通文件夹：整个目录都看，除了 node_modules 和
// 点开头的目录；没有 .gitignore 可读。根下新出现的 .git（git init 了）也报，调用方据此把它当成仓库重读。
func StartPlain(root string, onChange func(Change), onStop func(error)) (*Watcher, error) {
	w := newWatcher(root, true, onStop)
	hasGit := func() string {
		_, err := os.Lstat(filepath.Join(root, ".git"))
		return strconv.FormatBool(err == nil)
	}
	return w.start(onChange, w.watch(root, ignorePlain, source{classify: workChange, stamp: hasGit}))
}

// StartTree 只看仓库 root 的工作区（被 git 忽略的目录、node_modules 照样不看），不看它的 git 目录，一个 FSEvents 流：
// Git 栏"工作树"块展开时给链接的工作树用——它的 HEAD、index 在主仓库的 .git/worktrees/<名字> 下，
// refs 在主仓库的 .git 里，主仓库自己的监听已经在看。
func StartTree(root string, onChange func(Change), onStop func(error)) (*Watcher, error) {
	w := newWatcher(root, false, onStop)
	ignore := func(p string, _ bool) bool {
		return p == ".git" || strings.HasPrefix(p, ".git/") || w.ignoreWork(p, false) // 主工作树的 .git 是目录，也不看
	}
	return w.start(onChange, w.watch(root, ignore, source{classify: workChange}))
}

func newWatcher(root string, plain bool, onStop func(error)) *Watcher {
	ctx, cancel := context.WithCancel(context.Background())
	w := &Watcher{root: root, ctx: ctx, cancel: cancel, events: make(chan Change, 16), onStop: onStop, plain: plain}
	w.ignored.Store(&map[string]bool{})
	if !plain {
		w.loadedAt = time.Now()
		w.loadIgnored()
	}
	return w
}

// watch 监听目录 dir，变化交给 merge。
func (w *Watcher) watch(dir string, ignore func(string, bool) bool, src source) error {
	if src.stamp != nil {
		src.last = src.stamp() // 在监听开始之前：之后的变化都和它比得出来
	}
	fw, err := mygo.WatchFiles(w.ctx, dir, mygo.FileWatchOptions{Recursive: true, HintsOnly: true, Ignore: ignore})
	if err != nil {
		return err
	}
	w.wg.Go(func() { w.read(fw, src) })
	return nil
}

// start 开始合并、报告；err 是前面哪个监听没开起来，开了的都停掉。
func (w *Watcher) start(onChange func(Change), err error) (*Watcher, error) {
	if err != nil {
		w.Close()
		return nil, err
	}
	w.wg.Go(func() { w.merge(onChange) })
	return w, nil
}

// Close 停掉监听，等它的 goroutine 都退出。
func (w *Watcher) Close() {
	w.stopOnce.Do(func() {})
	w.cancel()
	w.wg.Wait()
}

// stop 是监听自己停了：只报一次，然后把别的监听也停掉。
func (w *Watcher) stop(err error) {
	w.stopOnce.Do(func() {
		if w.onStop != nil {
			w.onStop(err)
		}
	})
	w.cancel()
}

// source 说明一个监听的提示怎么算成变化。
type source struct {
	classify func(p string) Change
	// stamp 是 .git 的指纹（可以没有），last 是上一次的。根下的文件和 .git 一起变时 mygo 只给一个 "."，
	// 分不出有没有动 .git：比一下指纹，没动就不用重读 git 的东西。
	stamp func() string
	last  string
}

// change 把一批提示并成一个变化。
func (s *source) change(evs []mygo.FileEvent) Change {
	var c Change
	for _, e := range evs {
		if e.Op == mygo.FileRemove && e.Path == "." {
			continue // 目录没了：下一次 Next 返回 io.EOF
		}
		c.add(s.classify(e.Path))
	}
	if s.stamp != nil && (c.Full || c.Git) {
		now := s.stamp()
		c.Git = c.Git || now != s.last
		s.last = now
	}
	return c
}

// read 把一个 FileWatcher 的提示归类后交给 merge。
func (w *Watcher) read(fw *mygo.FileWatcher, src source) {
	defer fw.Close()
	for {
		evs, err := fw.Next(w.ctx)
		if err != nil {
			if w.ctx.Err() != nil {
				return
			}
			if errors.Is(err, io.EOF) {
				err = ErrGone
			}
			w.stop(err)
			return
		}
		c := src.change(evs)
		if !c.any() {
			continue
		}
		select {
		case w.events <- c:
		case <-w.ctx.Done():
			return
		}
	}
}

// merge 合并变化：最后一次之后等 Debounce，一直在变时离第一次最多 MaxDelay。
func (w *Watcher) merge(onChange func(Change)) {
	var pending Change
	var first time.Time
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	for {
		select {
		case <-w.ctx.Done():
			return
		case c := <-w.events:
			if !pending.any() {
				first = time.Now()
			}
			pending.add(c)
			timer.Reset(max(min(Debounce, MaxDelay-time.Since(first)), 0))
		case <-timer.C:
			if w.ctx.Err() != nil {
				return
			}
			c := pending
			pending = Change{}
			onChange(c)
			// 另起 goroutine：大仓库要读一阵子，后面的变化不等它
			if !w.plain && time.Since(w.loadedAt) > ignoredTTL && w.reloading.CompareAndSwap(false, true) {
				w.loadedAt = time.Now()
				w.wg.Go(func() {
					defer w.reloading.Store(false)
					w.loadIgnored()
				})
			}
		}
	}
}

// loadIgnored 重读被 git 忽略的目录；读不出来就沿用上一次的。
func (w *Watcher) loadIgnored() {
	if dirs, err := git.IgnoredCtx(w.ctx, w.root); err == nil {
		w.ignored.Store(&dirs)
	}
}

// ignoreWork 是工作区监听不看的目录（p 相对仓库根）。gitHere 为 .git 是根下的目录：看它的
// HEAD、index、refs/，别的子目录（objects、logs、hooks……）不看。
func (w *Watcher) ignoreWork(p string, gitHere bool) bool {
	if p == ".git" {
		return !gitHere
	}
	if rest, ok := strings.CutPrefix(p, ".git/"); ok {
		return ignoreGitDir(rest, true)
	}
	switch path.Base(p) {
	case ".git", "node_modules": // 嵌套的仓库；没被忽略的 node_modules 也太大
		return true
	}
	return (*w.ignored.Load())[p]
}

// ignorePlain 是普通文件夹的监听不看的目录（p 相对根）：node_modules 和点开头的，但根下的 .git 要看
// （和仓库一样只看 refs/），git init 了好知道。
func ignorePlain(p string, isDir bool) bool {
	if p == ".git" {
		return false
	}
	if rest, ok := strings.CutPrefix(p, ".git/"); ok {
		return ignoreGitDir(rest, isDir)
	}
	name := path.Base(p)
	return isDir && (name == "node_modules" || strings.HasPrefix(name, "."))
}

// ignoreGitDir 是 git 目录里不看的子目录（p 相对 git 目录）：只看 refs/、reftable/（换了存法的引用），和 worktrees/ 下一层
// （链接的工作树各自的 HEAD、index：新建 / 移除工作树、在工作树里切分支，主仓库的工作树列表要跟着变）。
func ignoreGitDir(p string, _ bool) bool {
	if p == "refs" || strings.HasPrefix(p, "refs/") || p == "reftable" || p == "worktrees" {
		return false
	}
	if rest, ok := strings.CutPrefix(p, "worktrees/"); ok {
		_, sub, deep := strings.Cut(rest, "/")
		return deep && sub != "reftable"
	}
	return true
}

// workChange 是工作区监听里目录 p 的提示算哪种变化。"." 可能是根下的文件变了，也可能是系统丢了事件、
// 要全看一遍，工作区按 Full；.git 里的变化会走 .git 路径单独报，不因根下文件改动误标 Git。
func workChange(p string) Change {
	switch {
	case p == ".":
		return Change{Files: true, Full: true}
	case p == ".git" || strings.HasPrefix(p, ".git/"):
		return Change{Git: true}
	}
	return Change{Files: true, Dirs: []string{p}}
}

// gitStamper 算 git 目录 dir 的指纹：看得出"有没有动过"的那些文件和目录的大小、时间。HEAD 和它指的分支、index、
// config（远程、上游分支记在里面）、打了包的引用、进行到一半的合并……看文件；松散的引用看目录：git 改一个引用是先写 <名字>.lock 再改名换上，它所在的
// 那一层目录的时间跟着变。refs 下每一层都看（feature/x 这样带斜杠的分支、origin/main 这样的远程分支在更下面一层），
// worktrees/<名字> 和它的 reftable 也看（链接的工作树各自的 HEAD、index），就是 ignoreGitDir 放进来的那些目录：只看到
// refs/heads 这一层的话，这些动了、同一批里根下又正好有文件变，就认不出动了 git。
// 有哪些目录记在 dirs 里，指纹变了才重走一遍（多了、少了一个目录，它上一层的时间一定变）：没变的时候只 stat 这些目录，
// 不把几千个松散的引用每批都列一遍。只在一个 goroutine 上用。
type gitStamper struct {
	dir  string
	dirs []string // refs、worktrees 和上次走到的它们下面的目录（相对 dir）
	last string
}

func (g *gitStamper) stamp() string {
	var b strings.Builder
	line := func(n string, fi os.FileInfo, err error) {
		if err == nil {
			fmt.Fprintln(&b, n, fi.Size(), fi.ModTime().UnixNano())
		}
	}
	lstat := func(n string) {
		fi, err := os.Lstat(filepath.Join(g.dir, filepath.FromSlash(n)))
		line(n, fi, err)
	}
	stat := func(n string) { // 目录：refs 是符号链接的看它指的那个
		fi, err := os.Stat(filepath.Join(g.dir, filepath.FromSlash(n)))
		line(n, fi, err)
	}
	for _, n := range []string{
		"HEAD", "index", "config", "packed-refs", "reftable/tables.list",
		"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply",
	} {
		lstat(n)
	}
	head, _ := os.ReadFile(filepath.Join(g.dir, "HEAD"))
	if ref, ok := strings.CutPrefix(string(head), "ref: "); ok {
		lstat(strings.TrimSpace(ref))
	}
	files := b.String()
	for _, n := range g.dirs {
		stat(n)
	}
	if b.String() == g.last {
		return g.last
	}
	// 动过了（或第一次）：目录可能多了、少了，重走一遍
	b.Reset()
	b.WriteString(files)
	g.dirs = g.dirs[:0]
	for _, top := range []string{"refs", "worktrees"} {
		g.dirs = append(g.dirs, top) // 现在没有的也记着：之后有了看得出来
		root := filepath.Join(g.dir, top)
		if real, err := filepath.EvalSymlinks(root); err == nil {
			root = real // .git/refs 是符号链接的（git-new-workdir 建的工作区，引用放在别处）：跟过去
		}
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			rel = path.Join(top, filepath.ToSlash(rel))
			if ignoreGitDir(rel, true) {
				return fs.SkipDir // worktrees/<名字> 下面只看 reftable，logs 这些不看
			}
			fi, err := d.Info() // 先 stat 再列它下面的：列的时候又变了的，下次比得出来
			line(rel, fi, err)
			if rel != top {
				g.dirs = append(g.dirs, rel)
			}
			return nil
		})
	}
	g.last = b.String()
	return g.last
}

// within 是 dir 在 root 下（或就是 root），符号链接解开了比（临时目录 /var → /private/var）。
func within(root, dir string) bool {
	rel, err := filepath.Rel(git.RealPath(root), git.RealPath(dir))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
