// Package watch 盯着一个仓库：工作区里除了 .git、node_modules 和被 git 忽略的目录都看，.git 里只看
// HEAD、index、packed-refs 这些、refs/ 和 worktrees/<名字>（objects、logs 等不看）。变化合并 300 ms（一直在变时最多 1 s）
// 之后报一次，由 app 统一重读状态。
//
// 用 mygo.WatchFiles 的 HintsOnly 模式：不留快照、不 stat 文件，只知道哪个目录里有东西变了。
// 这就够了，因为变了之后反正要重读 git status、文件列表和打开的文件；macOS 上整棵树只占一个 FSEvents
// 流，几十万个文件的仓库也不会碰到条目上限。
package watch

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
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
	if c.Full {
		c.Dirs = nil
		return
	}
	for _, p := range d.Dirs {
		c.addDir(p)
		if c.Full {
			return
		}
	}
}

// addDir 把单个工作区目录 p 并进 c：祖先在就跳过，否则删掉其子孙再追加，超 MaxDirs 置 Full。
func (c *Change) addDir(p string) {
	if c.Full {
		return
	}
	hasDesc := false
	for _, q := range c.Dirs {
		if len(q) <= len(p) {
			if under(p, q) {
				return
			}
		} else if !hasDesc && under(q, p) {
			hasDesc = true
		}
	}
	if hasDesc {
		dst := c.Dirs[:0]
		for _, q := range c.Dirs {
			if !under(q, p) {
				dst = append(dst, q)
			}
		}
		clear(c.Dirs[len(dst):])
		c.Dirs = dst
	}
	if len(c.Dirs) >= MaxDirs {
		c.Full = true
		c.Dirs = nil
		return
	}
	c.Dirs = append(c.Dirs, p)
}

// dirIndex 帮 read / merge 以 O(目录深度) 去重并覆盖子孙，保持原有插入顺序；
// 同一批满 dirSetThreshold 个目录才启用哈希表，批次重置后复用底层桶内存。
type dirIndex struct {
	present   map[string]struct{}
	hasDesc   map[string]struct{}
	depthMask uint64 // present 里出现过的目录斜杠深度位图（只增不减，reset 清零），跳过无对应深度的祖先查表
	indexed   bool
}

const dirSetThreshold = 8

func (idx *dirIndex) reset() {
	if !idx.indexed {
		return
	}
	clear(idx.present)
	clear(idx.hasDesc)
	idx.depthMask = 0
	idx.indexed = false
}

func (idx *dirIndex) ensureIndexed(dirs []string) {
	if idx.indexed {
		return
	}
	if idx.present == nil {
		idx.present = make(map[string]struct{}, 32)
		idx.hasDesc = make(map[string]struct{}, 32)
	}
	for _, p := range dirs {
		idx.record(p)
	}
	idx.indexed = true
}

func (idx *dirIndex) record(p string) {
	idx.present[p] = struct{}{}
	depth := 0
	for off := 0; ; {
		i := strings.IndexByte(p[off:], '/')
		if i < 0 {
			idx.depthMask |= uint64(1) << min(depth, 63)
			return
		}
		idx.hasDesc[p[:off+i]] = struct{}{}
		depth++
		off += i + 1
	}
}

func (idx *dirIndex) covered(p string) bool {
	if _, ok := idx.present[p]; ok {
		return true
	}
	depth := 0
	for off := 0; ; {
		i := strings.IndexByte(p[off:], '/')
		if i < 0 {
			return false
		}
		if idx.depthMask&(uint64(1)<<min(depth, 63)) != 0 {
			if _, ok := idx.present[p[:off+i]]; ok {
				return true
			}
		}
		depth++
		off += i + 1
	}
}

func (idx *dirIndex) addDir(c *Change, p string) {
	if c.Full {
		return
	}
	if !idx.indexed {
		if len(c.Dirs) < dirSetThreshold {
			c.addDir(p)
			return
		}
		idx.ensureIndexed(c.Dirs)
	}
	if idx.covered(p) {
		return
	}
	if _, mayHave := idx.hasDesc[p]; mayHave {
		dst := c.Dirs[:0]
		for _, q := range c.Dirs {
			if under(q, p) {
				delete(idx.present, q)
				continue
			}
			dst = append(dst, q)
		}
		clear(c.Dirs[len(dst):])
		c.Dirs = dst
		delete(idx.hasDesc, p)
	}
	if len(c.Dirs) >= MaxDirs {
		c.Full = true
		c.Dirs = nil
		return
	}
	c.Dirs = append(c.Dirs, p)
	idx.record(p)
}

func (idx *dirIndex) addChange(c *Change, d Change) {
	c.Git, c.Files, c.Full = c.Git || d.Git, c.Files || d.Files, c.Full || d.Full
	if c.Full {
		c.Dirs = nil
		return
	}
	if len(c.Dirs) == 0 && len(d.Dirs) > 0 {
		c.Dirs = make([]string, 0, min(len(d.Dirs), MaxDirs))
	}
	for _, p := range d.Dirs {
		idx.addDir(c, p)
		if c.Full {
			return
		}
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
	root           string
	ctx            context.Context
	cancel         context.CancelFunc
	events         chan Change
	ignored        atomic.Pointer[map[string]bool]
	loadedAt       atomic.Int64 // 上次开始重读忽略目录的 UnixNano，原子读写避免并发竞态
	loadingIgnored atomic.Bool  // 是否已有后台 goroutine 在重读忽略目录
	stopOnce       sync.Once
	onStop         func(error)
	wg             sync.WaitGroup
	plain          bool // 普通文件夹（StartPlain）：没有被忽略的目录要读
}

// batchClassifier 把一批 FSEvents 归并成一个 Change：复用 dirIndex 且每批最多核对一次 gitStamp / .git。
type batchClassifier struct {
	gitOnly   bool   // 仅监听 gitDir / commonDir：任何有效事件都记 Git
	gitDir    string // 非空时：gitHere 模式下每批最多算一次 gitStamp
	headPath  string
	statPaths [len(gitStampNames)]string // 预拼好的 gitStampNames 完整路径，避免每批重复 filepath.Join
	stampPrev []byte
	stampCur  []byte
	dotGit    string // 非空时：StartPlain / StartTree 每批最多检查一次根下 .git 是否变化
	hadGit    bool
}

func newGitRootClassifier(gitDir string) batchClassifier {
	bc := batchClassifier{
		gitDir:   gitDir,
		headPath: filepath.Join(gitDir, "HEAD"),
		stampCur: make([]byte, 0, 512),
	}
	for i, n := range gitStampNames {
		bc.statPaths[i] = filepath.Join(gitDir, filepath.FromSlash(n))
	}
	bc.stampPrev = bc.appendStamp(make([]byte, 0, 512))
	return bc
}

func (bc *batchClassifier) appendStamp(dst []byte) []byte {
	var headBuf [256]byte
	head := readHead256Path(bc.headPath, &headBuf)
	dst = append(dst, head...)
	dst = append(dst, '\n')
	for i, n := range gitStampNames {
		dst = appendStatPath(dst, n, bc.statPaths[i])
	}
	if ref, ok := bytes.CutPrefix(head, []byte("ref: ")); ok && len(ref) > 0 && !bytes.Contains(ref, []byte("..")) {
		rel := string(ref)
		dst = appendStatPath(dst, rel, filepath.Join(bc.gitDir, filepath.FromSlash(rel)))
	}
	return dst
}

func newDotGitClassifier(root string) batchClassifier {
	dotGit := filepath.Join(root, ".git")
	return batchClassifier{
		dotGit: dotGit,
		hadGit: pathExists(dotGit),
	}
}

func (bc *batchClassifier) classify(evs []mygo.FileEvent, idx *dirIndex) Change {
	var c Change
	if bc.gitOnly {
		for _, e := range evs {
			if e.Op == mygo.FileRemove && e.Path == "." {
				continue // 目录没了：下一次 Next 返回 io.EOF
			}
			c.Git = true
			break
		}
		return c
	}
	idx.reset()
	var sawDot, sawGit bool
	for _, e := range evs {
		if e.Op == mygo.FileRemove && e.Path == "." {
			continue // 目录没了：下一次 Next 返回 io.EOF
		}
		p := e.Path
		switch {
		case p == ".":
			c.Files = true
			c.Full = true
			c.Dirs = nil
			sawDot = true
		case p == ".git" || strings.HasPrefix(p, ".git/"):
			c.Git = true
			sawGit = true
		default:
			c.Files = true
			if !c.Full {
				if c.Dirs == nil && len(evs) > 1 {
					c.Dirs = make([]string, 0, min(len(evs), MaxDirs))
				}
				idx.addDir(&c, p)
			}
		}
	}
	// mygo HintsOnly 在同一批里同时看到 "." 和 ".git" 时会合并成只报 "."：
	// 整批扫完后最多核对一次轻量 gitStamp，既区分"根下普通文件"与"同时动了 .git"，又避免每条事件重复 Lstat。
	if bc.gitDir != "" {
		if sawGit {
			bc.stampPrev = bc.appendStamp(bc.stampPrev[:0])
		} else if sawDot && !c.Git {
			bc.stampCur = bc.appendStamp(bc.stampCur[:0])
			if !bytes.Equal(bc.stampCur, bc.stampPrev) {
				bc.stampPrev, bc.stampCur = bc.stampCur, bc.stampPrev
				c.Git = true
			}
		}
	} else if bc.dotGit != "" {
		if sawGit {
			bc.hadGit = pathExists(bc.dotGit)
		} else if sawDot && !c.Git {
			if hasGit := pathExists(bc.dotGit); hasGit != bc.hadGit {
				bc.hadGit = hasGit
				c.Git = true
			}
		}
	}
	return c
}

// Start 开始监听仓库 root。变化合并之后在监听的 goroutine 上调 onChange（调用方自己回主线程）；
// 监听停了（目录没了、系统出错）在监听的 goroutine 上调一次 onStop，之后不再调 onChange。
// Close 停掉的不调 onStop。
func Start(root string, onChange func(Change), onStop func(error)) (*Watcher, error) {
	gitDir, commonDir, err := git.GitDirs(root)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &Watcher{root: root, ctx: ctx, cancel: cancel, events: make(chan Change, 16), onStop: onStop}
	w.loadIgnored()

	// 工作区；.git 是 root 下的目录时 HEAD、index、refs 也在这个监听里
	inRoot := func(dir string) bool { return within(root, dir) }
	gitHere := inRoot(gitDir)
	fws := []*mygo.FileWatcher{}
	start := func(dir string, ignore func(string, bool) bool, bc batchClassifier) error {
		fw, err := mygo.WatchFiles(ctx, dir, mygo.FileWatchOptions{Recursive: true, HintsOnly: true, Ignore: ignore})
		if err != nil {
			return err
		}
		fws = append(fws, fw)
		w.wg.Add(1)
		go w.read(fw, bc)
		return nil
	}
	var rootBC batchClassifier
	if gitHere {
		rootBC = newGitRootClassifier(gitDir)
	}
	err = start(root, func(p string, _ bool) bool { return w.ignoreWork(p, gitHere) }, rootBC)
	// git 目录不在 root 下（链接的工作树、子模块）：若公共目录本身就覆盖了 gitDir（如 .git 覆盖了 worktrees/<名>）
	// 且 ignoreGitDir 不会过滤它，则只开一个公共目录监听即可，不必重复盯 gitDir。
	gitBC := batchClassifier{gitOnly: true}
	commonHere := inRoot(commonDir)
	commonCoversGit := false
	if !gitHere && !commonHere {
		if rel, ok := relWithin(commonDir, gitDir); ok && (rel == "." || !ignoreGitDir(rel, true)) {
			commonCoversGit = true
		}
	}
	if err == nil && !gitHere && !commonCoversGit {
		err = start(gitDir, ignoreGitDir, gitBC)
	}
	if err == nil && !commonHere && (commonCoversGit || !within(gitDir, commonDir)) {
		err = start(commonDir, ignoreGitDir, gitBC)
	}
	if err != nil {
		cancel()
		for _, fw := range fws {
			fw.Close()
		}
		w.wg.Wait()
		return nil, err
	}
	w.wg.Add(1)
	go w.merge(onChange)
	return w, nil
}

// StartPlain 和 Start 一样，但 root 是个不在 Git 仓库里的普通文件夹：整个目录都看，除了 node_modules 和
// 点开头的目录；没有 .gitignore 可读。根下新出现的 .git（git init 了）也报，调用方据此把它当成仓库重读。
func StartPlain(root string, onChange func(Change), onStop func(error)) (*Watcher, error) {
	return startSingle(root, true, onChange, onStop, func(_ *Watcher, p string, isDir bool) bool {
		return ignorePlain(p, isDir)
	})
}

// StartTree 只看仓库 root 的工作区（被 git 忽略的目录、node_modules 照样不看），不看它的 git 目录，一个 FSEvents 流：
// Git 栏"工作树"块展开时给链接的工作树用——它的 HEAD、index 在主仓库的 .git/worktrees/<名字> 下，
// refs 在主仓库的 .git 里，主仓库自己的监听已经在看。
func StartTree(root string, onChange func(Change), onStop func(error)) (*Watcher, error) {
	return startSingle(root, false, onChange, onStop, func(w *Watcher, p string, _ bool) bool {
		return p == ".git" || strings.HasPrefix(p, ".git/") || w.ignoreWork(p, false) // 主工作树的 .git 是目录，也不看
	})
}

// startSingle 起只开单个工作区流的监听（StartPlain 与 StartTree 共用）。
func startSingle(root string, plain bool, onChange func(Change), onStop func(error), ignore func(*Watcher, string, bool) bool) (*Watcher, error) {
	ctx, cancel := context.WithCancel(context.Background())
	w := &Watcher{root: root, ctx: ctx, cancel: cancel, events: make(chan Change, 16), onStop: onStop, plain: plain}
	if plain {
		w.ignored.Store(&map[string]bool{})
	} else {
		w.loadIgnored()
	}
	fw, err := mygo.WatchFiles(ctx, root, mygo.FileWatchOptions{
		Recursive: true,
		HintsOnly: true,
		Ignore:    func(p string, isDir bool) bool { return ignore(w, p, isDir) },
	})
	if err != nil {
		cancel()
		return nil, err
	}
	bc := newDotGitClassifier(root)
	w.wg.Add(2)
	go w.read(fw, bc)
	go w.merge(onChange)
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

// read 把一个 FileWatcher 的提示归类后交给 merge。
func (w *Watcher) read(fw *mygo.FileWatcher, bc batchClassifier) {
	defer w.wg.Done()
	defer fw.Close()
	var idx dirIndex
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
		c := bc.classify(evs, &idx)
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
	defer w.wg.Done()
	var pending Change
	var idx dirIndex
	var first time.Time
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	drainLimit := max(cap(w.events), 16)
	for {
		select {
		case <-w.ctx.Done():
			return
		case c, ok := <-w.events:
			if !ok {
				return
			}
			if !pending.any() {
				first = time.Now()
			}
			idx.addChange(&pending, c)
			timer.Reset(max(min(Debounce, MaxDelay-time.Since(first)), 0))
		case <-timer.C:
			if w.ctx.Err() != nil {
				return
			}
			// 到期时顺手把通道里已排队的批次并进来，避免风暴刚结束又立刻触发第二次刷新。
			if w.drainEvents(&pending, &idx, drainLimit) {
				return
			}
			c := pending
			pending = Change{}
			idx.reset()
			if c.any() {
				onChange(c)
			}
			w.maybeReloadIgnored()
		}
	}
}

// drainEvents 非阻塞排空 w.events 里最多 limit 条已排队的变化并进 pending；若 w.ctx 已取消返回 true。
func (w *Watcher) drainEvents(pending *Change, idx *dirIndex, limit int) bool {
	for range limit {
		select {
		case <-w.ctx.Done():
			return true
		case next, ok := <-w.events:
			if !ok {
				return w.ctx.Err() != nil
			}
			idx.addChange(pending, next)
		default:
			return w.ctx.Err() != nil
		}
	}
	return w.ctx.Err() != nil
}

// loadIgnored 重读被 git 忽略的目录；读不出来就沿用上一次的。传入 w.ctx，Close 时立刻取消。
func (w *Watcher) loadIgnored() {
	w.loadedAt.Store(time.Now().UnixNano())
	dirs, err := git.IgnoredCtx(w.ctx, w.root)
	if err != nil {
		if w.ignored.Load() == nil {
			w.ignored.Store(&map[string]bool{})
		}
		return
	}
	w.ignored.Store(&dirs)
}

// maybeReloadIgnored 在超过 ignoredTTL 后异步重读忽略目录，不阻塞 merge 循环；
// 同一时间最多跑一个后台重读，并登记进 w.wg 以便 Close 干净等待退出。
func (w *Watcher) maybeReloadIgnored() {
	if w.plain || w.ctx.Err() != nil {
		return
	}
	if time.Since(time.Unix(0, w.loadedAt.Load())) <= ignoredTTL {
		return
	}
	if !w.loadingIgnored.CompareAndSwap(false, true) {
		return
	}
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		defer w.loadingIgnored.Store(false)
		w.loadIgnored()
	}()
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

// ignoreGitDir 是 git 目录里不看的子目录（p 相对 git 目录）：只看 refs/，和 worktrees/ 下一层
// （链接的工作树各自的 HEAD、index：新建 / 移除工作树、在工作树里切分支，主仓库的工作树列表要跟着变）。
func ignoreGitDir(p string, _ bool) bool {
	if p == "refs" || strings.HasPrefix(p, "refs/") || p == "worktrees" {
		return false
	}
	if rest, ok := strings.CutPrefix(p, "worktrees/"); ok {
		return strings.Contains(rest, "/")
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

func pathExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// gitStampNames 是 gitStamp 核对的关键元数据相对路径（固定只读）。
var gitStampNames = [...]string{
	"HEAD", "index", "packed-refs",
	"refs", "refs/heads", "refs/tags", "refs/remotes", "worktrees",
	"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply",
}

// gitStamp 是 gitDir 里关键元数据的轻量指纹（HEAD 内容及其指向的引用、index、packed-refs、主要状态标记与目录的 mtime/大小）。
// 仅在 mygo 将 "." 与 ".git" 合并成单个 "." 提示时核对，避免改根下普通文件误触发 Git 元数据全量重读。
func gitStamp(gitDir string) string {
	var buf [512]byte
	return string(appendGitStamp(buf[:0], gitDir))
}

// appendGitStamp 把 gitDir 的关键元数据指纹追加进 dst，使用 strconv.AppendInt 避免 fmt.Fprintf 开销。
func appendGitStamp(dst []byte, gitDir string) []byte {
	var headBuf [256]byte
	head := readHead256Path(filepath.Join(gitDir, "HEAD"), &headBuf)
	dst = append(dst, head...)
	dst = append(dst, '\n')
	for _, n := range gitStampNames {
		dst = appendStatPath(dst, n, filepath.Join(gitDir, filepath.FromSlash(n)))
	}
	if ref, ok := bytes.CutPrefix(head, []byte("ref: ")); ok && len(ref) > 0 && !bytes.Contains(ref, []byte("..")) {
		rel := string(ref)
		dst = appendStatPath(dst, rel, filepath.Join(gitDir, filepath.FromSlash(rel)))
	}
	return dst
}

// readHead256Path 读取 HEAD 文件的前 256 字节并去掉首尾空白，避免 os.ReadFile 的堆分配。
func readHead256Path(headPath string, buf *[256]byte) []byte {
	f, err := os.Open(headPath)
	if err != nil {
		return nil
	}
	n, _ := io.ReadFull(f, buf[:])
	_ = f.Close()
	return bytes.TrimSpace(buf[:n])
}

func appendStatPath(dst []byte, rel, fullPath string) []byte {
	fi, err := os.Lstat(fullPath)
	if err != nil {
		return dst
	}
	dst = append(dst, rel...)
	dst = append(dst, ':')
	dst = strconv.AppendInt(dst, fi.Size(), 10)
	dst = append(dst, ':')
	dst = strconv.AppendInt(dst, fi.ModTime().UnixNano(), 10)
	dst = append(dst, '\n')
	return dst
}

// within 是 dir 在 root 下（或就是 root），符号链接解开了比（临时目录 /var → /private/var）。
func within(root, dir string) bool {
	_, ok := relWithin(root, dir)
	return ok
}

// relWithin 在 dir 位于 root 下（或等于 root）时返回相对路径（斜杠分隔）与 true，符号链接解开了比（子路径尚不存在时也解开上级）。
func relWithin(root, dir string) (string, bool) {
	root, dir = git.RealPath(root), git.RealPath(dir)
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}
