package git

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lemoeade/grove/internal/shellrun"
)

// 这个文件维护按 gitDir 复用的常驻 `git cat-file --batch` 进程池，用于加速 diff 两侧和编辑器基准 blob 的读取：
//   - 子进程工作目录固定为 os.TempDir()，避免占住仓库工作目录导致临时目录或工作树无法删除（Windows 尤为关键）；
//   - 每个 gitDir 最多保活 maxIdlePerRepo 个空闲进程，全局最多缓存 maxPooledRepos 个仓库（LRU 淘汰），空闲超时自动回收；
//   - 查索引条目（`:path` / `:stage:path`）前核对 `<gitDir>/index` 的存在性、mtime、大小及 2 秒 racy-git 窗口，
//     防止常驻进程内存缓存旧索引；写操作与关闭仓库时也会主动失效或关闭进程池；
//   - 写命令跑着的时候（BeginBlobWrite 到它返回的 end）同一个公共目录下（主仓库和它链接的工作树）不留空闲进程：常驻进程开着包文件，
//     Windows 上 gc / repack（含 fetch、pull 之后的 auto gc）就删不掉旧包。

const (
	maxIdlePerRepo  = 2
	maxPooledRepos  = 32
	catfileMaxDrain = 4 << 20
)

// 可调时间参数，便于测试缩短等待窗口。
var (
	catfileIdleTTL    = 20 * time.Second
	catfileRacyWindow = 2 * time.Second
)

type catfilePool struct {
	mu           sync.Mutex
	repos        map[string]*catfileBucket // key: 规范化后的 gitDir
	rootToGitDir map[string]string         // key: RealPath(root) -> 规范化后的 gitDir
	writing      map[string]int            // key: 公共目录（commondir）-> 正在跑的写命令数（>0 时用完的 worker 不留）
	clock        uint64
	nextEpoch    uint64
}

type catfileBucket struct {
	gitDir    string
	commonDir string // 对象库所在的公共目录：链接的工作树和主仓库共用包文件，写命令按它算
	idle      []*catfileWorker
	active    int
	epoch     uint64
	lastUse   uint64
}

type catfileWorker struct {
	gitDir         string
	commonDir      string // 同 catfileBucket.commonDir（写命令跑着时 release 不把它留下）
	epoch          uint64
	cmd            *exec.Cmd
	procCancel     context.CancelFunc
	stdin          io.WriteCloser
	br             *bufio.Reader
	indexExists    bool
	indexMtimeNano int64
	indexSize      int64
	spawnNano      int64
	uses           int
	timer          *time.Timer
	closeOnce      sync.Once
}

var defaultCatfilePool = &catfilePool{
	repos:        make(map[string]*catfileBucket),
	rootToGitDir: make(map[string]string),
	writing:      make(map[string]int),
}

// ClosePool 关闭仓库 root 对应的所有常驻 cat-file 进程并移除其池条目（移除仓库、切换工作区、关闭窗口时调）。
func ClosePool(root string) {
	defaultCatfilePool.invalidate(root, true)
}

// InvalidateBlobPool 使仓库 root 对应的常驻 cat-file 进程失效（防止读到旧索引或对象）。
func InvalidateBlobPool(root string) {
	defaultCatfilePool.invalidate(root, false)
}

// BeginBlobWrite 在仓库 root 跑写命令之前调：关掉空闲的 cat-file 进程，并且在返回的 end 被调之前，
// 这个仓库读完 blob 的进程不再留着（读照常能读，只是用完就关）。end 再失效一次：写命令可能改了索引或对象库。
func BeginBlobWrite(root string) (end func()) {
	return defaultCatfilePool.beginWrite(root)
}

// beginWrite 按 root 的公共目录记一条在跑的写命令：主仓库的 gc / repack 也会删链接的工作树的进程开着的包文件，
// 所以同一个公共目录下所有工作树的空闲进程一起关、一起不留。root 不是仓库（克隆进来的父目录）时只按 root 失效。
func (p *catfilePool) beginWrite(root string) func() {
	if root == "" {
		return func() {}
	}
	p.mu.Lock()
	gitDir := p.rootToGitDir[RealPath(root)]
	p.mu.Unlock()
	if gitDir == "" {
		gitDir = gitDirNoExec(root)
	}
	if gitDir == "" {
		p.invalidate(root, false)
		return func() { p.invalidate(root, false) }
	}
	common := commonDirOf(gitDir)
	p.mu.Lock()
	p.writing[common]++
	p.mu.Unlock()
	p.invalidateCommon(common)
	return func() {
		p.mu.Lock()
		if p.writing[common]--; p.writing[common] <= 0 {
			delete(p.writing, common)
		}
		p.mu.Unlock()
		p.invalidateCommon(common)
	}
}

// invalidateCommon 让公共目录是 common 的所有桶失效：关掉空闲进程，在用的用完不再留。
func (p *catfilePool) invalidateCommon(common string) {
	var toClose []*catfileWorker
	p.mu.Lock()
	for _, b := range p.repos {
		if b.commonDir != common {
			continue
		}
		p.nextEpoch++
		b.epoch = p.nextEpoch
		for _, w := range b.idle {
			if w.timer != nil {
				w.timer.Stop()
				w.timer = nil
			}
		}
		toClose = append(toClose, b.idle...)
		b.idle = nil
	}
	p.mu.Unlock()
	for _, w := range toClose {
		w.close()
	}
}

// gitDirNoExec 不起子进程找 root 的 git 目录：.git 是目录（普通仓库）或 "gitdir: …" 文件（链接的工作树、子模块）；
// 都不是为 ""。
func gitDirNoExec(root string) string {
	if d, ok := fastGitDirs(root); ok {
		return d
	}
	data, err := os.ReadFile(filepath.Join(root, ".git"))
	if err != nil {
		return ""
	}
	d, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
	if !ok {
		return ""
	}
	if d = strings.TrimSpace(d); !filepath.IsAbs(d) {
		d = filepath.Join(root, d)
	}
	return RealPath(d)
}

// commonDirOf 是 git 目录 gitDir 的公共目录（链接的工作树在 <gitDir>/commondir 里写着，普通仓库就是它自己）。
func commonDirOf(gitDir string) string {
	data, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return gitDir
	}
	d := strings.TrimSpace(string(data))
	if d == "" {
		return gitDir
	}
	if !filepath.IsAbs(d) {
		d = filepath.Join(gitDir, d)
	}
	return RealPath(d)
}

func (p *catfilePool) invalidate(root string, remove bool) {
	if root == "" {
		return
	}
	canonRoot := RealPath(root)
	var toClose []*catfileWorker

	p.mu.Lock()
	gitDir := p.rootToGitDir[canonRoot]
	if gitDir == "" {
		if d, ok := fastGitDirs(root); ok {
			gitDir = d
		}
	}
	if gitDir != "" {
		if b := p.repos[gitDir]; b != nil {
			p.nextEpoch++
			b.epoch = p.nextEpoch
			toClose = b.idle
			b.idle = nil
			for _, w := range toClose {
				if w.timer != nil {
					w.timer.Stop()
					w.timer = nil
				}
			}
			if remove {
				delete(p.repos, gitDir)
			}
		}
		if remove {
			for k, v := range p.rootToGitDir {
				if v == gitDir {
					delete(p.rootToGitDir, k)
				}
			}
		}
	}
	if remove {
		delete(p.rootToGitDir, canonRoot)
	}
	p.mu.Unlock()

	for _, w := range toClose {
		w.close()
	}
}

func (p *catfilePool) resolveGitDir(ctx context.Context, root string) (gitDir, canonRoot string, err error) {
	canonRoot = RealPath(root)
	if d, ok := fastGitDirs(root); ok {
		return d, canonRoot, nil
	}
	p.mu.Lock()
	cached := p.rootToGitDir[canonRoot]
	p.mu.Unlock()
	if cached != "" {
		if fi, statErr := os.Stat(cached); statErr == nil && fi.IsDir() {
			return cached, canonRoot, nil
		}
	}
	gd, _, err := GitDirsCtx(ctx, root)
	if err != nil {
		return "", canonRoot, err
	}
	return RealPath(gd), canonRoot, nil
}

func (p *catfilePool) acquire(gitDir, canonRoot string, fresh bool) (*catfileWorker, error) {
	var (
		w       *catfileWorker
		evicted []*catfileWorker
		epoch   uint64
		common  string
	)

	p.mu.Lock()
	p.rootToGitDir[canonRoot] = gitDir
	b := p.repos[gitDir]
	if b == nil {
		if len(p.repos) >= maxPooledRepos {
			evicted = p.evictOneLocked()
		}
		p.nextEpoch++
		b = &catfileBucket{
			gitDir:    gitDir,
			commonDir: commonDirOf(gitDir),
			epoch:     p.nextEpoch,
		}
		p.repos[gitDir] = b
	}
	p.clock++
	b.lastUse = p.clock
	b.active++
	epoch, common = b.epoch, b.commonDir
	if !fresh && len(b.idle) > 0 {
		last := len(b.idle) - 1
		w = b.idle[last]
		b.idle[last] = nil
		b.idle = b.idle[:last]
		if w.timer != nil {
			w.timer.Stop()
			w.timer = nil
		}
	}
	p.mu.Unlock()

	for _, ew := range evicted {
		ew.close()
	}

	if w != nil {
		return w, nil
	}
	w, err := spawnCatfileWorker(gitDir, epoch)
	if err == nil {
		w.commonDir = common
	}
	if err != nil {
		p.mu.Lock()
		if cur := p.repos[gitDir]; cur != nil && cur.active > 0 {
			cur.active--
		}
		p.mu.Unlock()
		return nil, err
	}
	return w, nil
}

// evictOneLocked 淘汰最久未使用的仓库桶（优先无活跃请求的桶），返回需要锁外关闭的空闲进程。
func (p *catfilePool) evictOneLocked() []*catfileWorker {
	var victim *catfileBucket
	for _, b := range p.repos {
		if victim == nil {
			victim = b
			continue
		}
		vIdle := victim.active == 0
		bIdle := b.active == 0
		if bIdle && !vIdle {
			victim = b
		} else if bIdle == vIdle && b.lastUse < victim.lastUse {
			victim = b
		}
	}
	if victim == nil {
		return nil
	}
	delete(p.repos, victim.gitDir)
	for k, v := range p.rootToGitDir {
		if v == victim.gitDir {
			delete(p.rootToGitDir, k)
		}
	}
	evicted := victim.idle
	victim.idle = nil
	for _, w := range evicted {
		if w.timer != nil {
			w.timer.Stop()
			w.timer = nil
		}
	}
	return evicted
}

func (p *catfilePool) release(w *catfileWorker, reusable bool) {
	if w == nil {
		return
	}
	keep := false
	p.mu.Lock()
	b := p.repos[w.gitDir]
	if b != nil {
		if b.active > 0 {
			b.active--
		}
		if reusable && b.epoch == w.epoch && len(b.idle) < maxIdlePerRepo && p.writing[w.commonDir] == 0 {
			p.clock++
			b.lastUse = p.clock
			w.timer = time.AfterFunc(catfileIdleTTL, func() {
				p.reap(w.gitDir, w)
			})
			b.idle = append(b.idle, w)
			keep = true
		}
	}
	p.mu.Unlock()

	if !keep {
		w.close()
	}
}

func (p *catfilePool) reap(gitDir string, target *catfileWorker) {
	var found bool
	p.mu.Lock()
	if b := p.repos[gitDir]; b != nil {
		for i, w := range b.idle {
			if w == target {
				b.idle = append(b.idle[:i], b.idle[i+1:]...)
				target.timer = nil
				found = true
				break
			}
		}
		if len(b.idle) == 0 && b.active == 0 {
			delete(p.repos, gitDir)
			for k, v := range p.rootToGitDir {
				if v == gitDir {
					delete(p.rootToGitDir, k)
				}
			}
		}
	}
	p.mu.Unlock()

	if found {
		target.close()
	}
}

func statIndex(gitDir string) (exists bool, mtimeNano, size int64) {
	fi, err := os.Stat(filepath.Join(gitDir, "index"))
	if err != nil {
		return false, 0, 0
	}
	return true, fi.ModTime().UnixNano(), fi.Size()
}

func spawnCatfileWorker(gitDir string, epoch uint64) (*catfileWorker, error) {
	idxExists, idxMtime, idxSize := statIndex(gitDir)
	spawnNano := time.Now().UnixNano()

	procCtx, procCancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(procCtx, "git", "-c", "core.quotePath=false", "--git-dir="+gitDir, "cat-file", "--batch")
	// 固定工作目录到系统临时目录，确保常驻进程不占住仓库目录
	cmd.Dir = os.TempDir()
	cmd.Env = append(environ(), "LC_ALL=C", "GIT_OPTIONAL_LOCKS=0")
	cmd.Stderr = io.Discard
	shellrun.SetProcGroup(cmd, 0)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		procCancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		procCancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		stdin.Close()
		procCancel()
		return nil, err
	}
	return &catfileWorker{
		gitDir:         gitDir,
		epoch:          epoch,
		cmd:            cmd,
		procCancel:     procCancel,
		stdin:          stdin,
		br:             bufio.NewReaderSize(stdout, 32<<10),
		indexExists:    idxExists,
		indexMtimeNano: idxMtime,
		indexSize:      idxSize,
		spawnNano:      spawnNano,
	}, nil
}

// kill 仅触发 procCancel 立即终止子进程组（供 context.AfterFunc 并发调用，不碰 stdin/Wait，无数据竞争）。
func (w *catfileWorker) kill() {
	w.procCancel()
}

// close 终止并回收子进程，仅由当前独占该 worker 的调用方执行一次。
func (w *catfileWorker) close() {
	w.closeOnce.Do(func() {
		_ = w.stdin.Close()
		w.procCancel()
		_ = w.cmd.Wait()
	})
}

// indexStale 判断已复用 worker 内存里缓存的 .git/index 是否可能已过期（含 2 秒 racy-git 窗口）。
func (w *catfileWorker) indexStale() bool {
	curExists, curMtime, curSize := statIndex(w.gitDir)
	if curExists != w.indexExists {
		return true
	}
	if curExists && (curMtime != w.indexMtimeNano || curSize != w.indexSize) {
		return true
	}
	if w.indexExists && w.spawnNano-w.indexMtimeNano < int64(catfileRacyWindow) {
		return true
	}
	return false
}

// readBlobBatch 经由常驻 cat-file --batch 进程池读取 blob；非法或含控制符的 spec 单独处理或回退单次命令。
func readBlobBatch(ctx context.Context, root, spec string, limit int) ([]byte, error) {
	if spec == "" || strings.HasPrefix(spec, "-") {
		return nil, fmt.Errorf("cat-file: invalid spec %q", spec)
	}
	if strings.ContainsAny(spec, "\x00\r\n") {
		return readBlobOneShot(ctx, root, spec, limit)
	}
	if ctx.Err() != nil {
		return nil, ErrCanceled
	}
	gitDir, canonRoot, err := defaultCatfilePool.resolveGitDir(ctx, root)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ErrCanceled
		}
		return readBlobOneShot(ctx, root, spec, limit)
	}

	// 常驻进程起不来或中途断了（管道错、协议对不上）时退回单次 cat-file：git 拒绝服务的原因（对象库坏了、
	// dubious ownership……）在它的 stderr 里，常驻进程的 stderr 丢了，只剩一个 EOF。
	oneShot := func() ([]byte, error) {
		if ctx.Err() != nil {
			return nil, ErrCanceled
		}
		return readBlobOneShot(ctx, root, spec, limit)
	}
	isIndexSpec := strings.HasPrefix(spec, ":")
	for attempt := range 2 {
		fresh := attempt > 0
		w, err := defaultCatfilePool.acquire(gitDir, canonRoot, fresh)
		if err != nil {
			return oneShot()
		}
		if isIndexSpec && w.uses > 0 && w.indexStale() {
			defaultCatfilePool.release(w, false)
			w, err = defaultCatfilePool.acquire(gitDir, canonRoot, true)
			if err != nil {
				return oneShot()
			}
		}

		reused := w.uses > 0
		data, reusable, retryable, qerr := w.query(ctx, spec, limit)
		defaultCatfilePool.release(w, reusable)
		if qerr == nil {
			return data, nil
		}
		if retryable && reused && ctx.Err() == nil && attempt == 0 {
			continue
		}
		if retryable {
			return oneShot()
		}
		return nil, qerr
	}
	return oneShot()
}

func (w *catfileWorker) query(ctx context.Context, spec string, limit int) (data []byte, reusable, retryable bool, err error) {
	if ctx.Err() != nil {
		return nil, true, false, ErrCanceled
	}
	stop := context.AfterFunc(ctx, w.kill)
	finish := func(d []byte, okReuse, okRetry bool, e error) ([]byte, bool, bool, error) {
		if !stop() || ctx.Err() != nil {
			okReuse = false
		}
		if ctx.Err() != nil {
			return nil, false, false, ErrCanceled
		}
		return d, okReuse, okRetry, e
	}

	if _, err := io.WriteString(w.stdin, spec+"\n"); err != nil {
		return finish(nil, false, true, err)
	}
	header, err := w.br.ReadString('\n')
	if err != nil {
		return finish(nil, false, true, err)
	}
	header = strings.TrimSuffix(header, "\n")
	header = strings.TrimSuffix(header, "\r")

	if header == spec+" missing" {
		w.uses++
		return finish(nil, true, false, fmt.Errorf("fatal: Not a valid object name %s", spec))
	}
	if header == spec+" ambiguous" {
		w.uses++
		return finish(nil, true, false, fmt.Errorf("fatal: ambiguous object name %s", spec))
	}

	oid, typ, size, ok := parseBatchHeader(header)
	if !ok || oid == "" {
		return finish(nil, false, true, fmt.Errorf("cat-file --batch: unexpected header %q", header))
	}

	if typ != "blob" {
		if size >= 0 && size <= catfileMaxDrain {
			if _, derr := io.CopyN(io.Discard, w.br, size+1); derr != nil {
				return finish(nil, false, true, derr) // 进程中途没了：不是"不是 blob"
			}
			w.uses++
			return finish(nil, true, false, fmt.Errorf("cat-file: %s is a %s, not a blob", spec, typ))
		}
		return finish(nil, false, false, fmt.Errorf("cat-file: %s is a %s, not a blob", spec, typ))
	}

	if limit > 0 && size > int64(limit) {
		if size <= catfileMaxDrain {
			if _, derr := io.CopyN(io.Discard, w.br, size+1); derr != nil {
				return finish(nil, false, true, derr) // 进程中途没了：不是"太大"
			}
			w.uses++
			return finish(nil, true, false, errTooLarge)
		}
		return finish(nil, false, false, errTooLarge)
	}

	if size == 0 {
		var nl [1]byte
		if _, err := io.ReadFull(w.br, nl[:]); err != nil {
			return finish(nil, false, true, err)
		}
		if nl[0] != '\n' {
			return finish(nil, false, true, fmt.Errorf("cat-file --batch: missing trailing newline"))
		}
		w.uses++
		return finish(nil, true, false, nil)
	}

	buf := make([]byte, size+1)
	if _, err := io.ReadFull(w.br, buf); err != nil {
		return finish(nil, false, true, err)
	}
	if buf[size] != '\n' {
		return finish(nil, false, true, fmt.Errorf("cat-file --batch: missing trailing newline"))
	}
	w.uses++
	return finish(buf[:size], true, false, nil)
}

// parseBatchHeader 解析 `<oid> <type> <size>` 响应头。
func parseBatchHeader(header string) (oid, typ string, size int64, ok bool) {
	oid, rest, ok1 := strings.Cut(header, " ")
	if !ok1 || !isHexOID(oid) {
		return "", "", 0, false
	}
	typ, sizeStr, ok2 := strings.Cut(rest, " ")
	if !ok2 || typ == "" || sizeStr == "" {
		return "", "", 0, false
	}
	n, err := strconv.ParseInt(sizeStr, 10, 64)
	if err != nil || n < 0 {
		return "", "", 0, false
	}
	return oid, typ, n, true
}

func isHexOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
