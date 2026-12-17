package git

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lemoeade/grove/internal/shellrun"
)

// 这个文件读 blob（diff 的两边、编辑器的基准版本）。起一个 git 要二十毫秒上下，问一个开着的 git cat-file --batch 不到一毫秒，
// 所以读完的进程留一会儿给下一次用。留着它要当心四件事：
//   - 它把索引读进了内存：索引变了就换一个（见 stale）；
//   - 它开着包文件，Windows 上 gc / repack（fetch、pull 之后也会自己跑）就删不掉旧包：有写命令在跑时一个都不留（BeginBlobWrite）；
//   - 它的工作目录固定在系统临时目录，不占着仓库的目录，不然工作树删不掉；
//   - 它带着 --git-dir，git 不核对仓库的所有者：不是自己的仓库不起（见 ownGitDirs）。

const (
	blobIdlePerRepo = 2                // 一个仓库最多留几个空闲的：diff 两边一起读
	blobIdleMax     = 64               // 一共最多留几个
	blobIdleTTL     = 20 * time.Second // 空闲多久就关掉
	blobRacyWindow  = 2 * time.Second  // 索引的修改时间离进程启动这么近时，同一刻里可能又写过一次，看不出来
	blobMaxDrain    = 4 << 20          // 不要的对象读完扔掉的上限，再大就连进程一起不要了
)

// errReaderGone 是常驻进程起不来、断了或者答得不对：改用单次的 git cat-file 再问一遍，git 不肯读的原因在它的 stderr 里。
var errReaderGone = errors.New("cat-file --batch: gone")

// indexSpec 是暂存区里 path 那份的 spec。写 ":path" 的话，名字像 "1:1 纪要.md" 的会当成冲突的第 1 份。
func indexSpec(path string) string { return ":0:" + path }

// readBlob 读 spec（"rev:path"、":0:path"、":2:path"）这个 blob，最多 limit 字节（<= 0 不限）；更大就返回 errTooLarge，
// 不先把几百 MB 的 blob 整个读进内存再嫌它大。
func readBlob(ctx context.Context, root, spec string, limit int) ([]byte, error) {
	if spec == "" || HasDashPrefix(spec) {
		return nil, fmt.Errorf("cat-file: invalid spec %q", spec)
	}
	if !strings.ContainsAny(spec, "\x00\r\n") { // --batch 一行问一个，有换行的文件名问不了
		if b, err := blobs.read(ctx, root, spec, limit); !errors.Is(err, errReaderGone) {
			return b, err
		}
	}
	return readBlobOnce(ctx, root, spec, limit)
}

// readBlobOnce 起一个 git cat-file 读 spec。
func readBlobOnce(ctx context.Context, root, spec string, limit int) ([]byte, error) {
	args := []string{"cat-file", "--end-of-options", "blob", spec}
	if limit <= 0 {
		return RunCtx(ctx, root, args...)
	}
	out, over, err := runCapped(ctx, root, limit, args...)
	if over {
		return nil, errTooLarge
	}
	return out, err
}

// blobPool 是开着的 cat-file --batch 进程。
type blobPool struct {
	mu      sync.Mutex
	readers []*blobReader  // 在用的和空闲的，最近用完的在最后
	writing map[string]int // 公共目录 → 有几条写命令在跑
}

var blobs = blobPool{writing: map[string]int{}}

// blobReader 是仓库 root 的一个 cat-file --batch 进程。busy 时只有借走它的那个 read 碰它的管道。
type blobReader struct {
	root, gitDir, commonDir string
	busy                    bool        // 借出去了；和 outdated、idle 一样由 blobPool.mu 保护
	outdated                bool        // 借出去时仓库写过了（或关掉了），还回来也不留
	idle                    *time.Timer // 空闲到时间就关

	cmd     *exec.Cmd
	kill    context.CancelFunc
	in      io.WriteCloser
	out     *bufio.Reader
	started time.Time
	index   os.FileInfo // 启动时的索引，没有为 nil
}

// ClosePool 关掉仓库 root 的常驻进程（移除仓库、切换工作区、关闭窗口时调）。
func ClosePool(root string) {
	blobs.drop(func(r *blobReader) bool { return r.root == root })
}

// BeginBlobWrite 在仓库 root 跑写命令之前调：关掉空闲的进程，到返回的 end 被调之前用完的也不留（读照常能读）。
// 同一个公共目录的工作树（主仓库和它链接的）共用包文件，一起算。
func BeginBlobWrite(root string) (end func()) {
	_, common, err := GitDirs(root)
	if err != nil { // 不是仓库：克隆时的父目录
		return func() {}
	}
	count := func(n int) {
		blobs.mu.Lock()
		blobs.writing[common] += n
		if blobs.writing[common] == 0 {
			delete(blobs.writing, common)
		}
		blobs.mu.Unlock()
		blobs.drop(func(r *blobReader) bool { return r.commonDir == common })
	}
	count(1)
	return func() { count(-1) } // 写完再关一次：写的时候借出去的，读到的可能是旧的
}

func (p *blobPool) read(ctx context.Context, root, spec string, limit int) ([]byte, error) {
	r := p.take(root)
	if r != nil && r.stale(spec) {
		p.put(r, false)
		r = nil
	}
	if r == nil {
		var err error
		if r, err = p.start(ctx, root); err != nil {
			return nil, err
		}
	}
	stop := context.AfterFunc(ctx, r.kill)
	b, clean, err := r.read(spec, limit)
	if !stop() { // 取消了，进程已经杀掉
		clean, b, err = false, nil, ErrCanceled
	}
	p.put(r, clean)
	return b, err
}

// take 借一个 root 的空闲进程，没有为 nil。
func (p *blobPool) take(root string) *blobReader {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, r := range slices.Backward(p.readers) {
		if r.root == root && !r.busy {
			r.busy = true
			r.idle.Stop()
			return r
		}
	}
	return nil
}

// start 给 root 起一个新的，借给调用方。
func (p *blobPool) start(ctx context.Context, root string) (*blobReader, error) {
	if ctx.Err() != nil {
		return nil, ErrCanceled
	}
	r := &blobReader{root: root, busy: true}
	var ok bool
	if r.gitDir, r.commonDir, ok = ownGitDirs(ctx, root); !ok {
		return nil, errReaderGone
	}
	p.mu.Lock()
	p.readers = append(p.readers, r) // 先登记再起：起的时候来了写命令也标得到它
	p.mu.Unlock()
	if err := r.start(); err != nil {
		p.mu.Lock()
		p.remove(r)
		p.mu.Unlock()
		return nil, errReaderGone
	}
	return r, nil
}

// ownGitDirs 同 GitDirsCtx，只认当前用户自己的仓库：带着 --git-dir 起的 git 不核对仓库是谁的（safe.directory），
// 会照着别人仓库里的配置做事（比如取缺的对象时跑里面写的命令）。比的和 git 一样：根目录、.git、git 目录的所有者。
// 比不过的由单次的 git cat-file 在仓库里答，准不准读 git 自己定。
func ownGitDirs(ctx context.Context, root string) (gitDir, commonDir string, ok bool) {
	if !ownedByUser(RealPath(root)) || !ownedByUser(filepath.Join(root, ".git")) {
		return "", "", false
	}
	gitDir, commonDir, err := GitDirsCtx(ctx, root)
	return gitDir, commonDir, err == nil && ownedByUser(gitDir)
}

// put 还回来：clean 为真（答完了、没有剩下没读的）而且用不着扔时留着，不然关掉。
func (p *blobPool) put(r *blobReader, clean bool) {
	p.mu.Lock()
	p.remove(r)
	same, idle := 0, 0
	var oldest *blobReader
	for _, o := range p.readers {
		if o.busy {
			continue
		}
		if oldest == nil {
			oldest = o
		}
		idle++
		if o.root == r.root {
			same++
		}
	}
	drop := r
	if clean && !r.outdated && p.writing[r.commonDir] == 0 && same < blobIdlePerRepo {
		drop = nil
		if idle >= blobIdleMax {
			drop = oldest
			p.remove(oldest)
		}
		r.busy = false
		r.idle = time.AfterFunc(blobIdleTTL, func() { p.drop(func(o *blobReader) bool { return o == r && !o.busy }) })
		p.readers = append(p.readers, r)
	}
	p.mu.Unlock()
	if drop != nil {
		drop.close()
	}
}

// remove 把 r 从名单里拿掉；调用时拿着锁。
func (p *blobPool) remove(r *blobReader) {
	p.readers = slices.DeleteFunc(p.readers, func(o *blobReader) bool { return o == r })
}

// drop 关掉 match 的空闲进程；在用的标上，还回来时关。
func (p *blobPool) drop(match func(*blobReader) bool) {
	var idle []*blobReader
	p.mu.Lock()
	p.readers = slices.DeleteFunc(p.readers, func(r *blobReader) bool {
		if !match(r) {
			return false
		}
		if r.busy {
			r.outdated = true
			return false
		}
		idle = append(idle, r)
		return true
	})
	p.mu.Unlock()
	for _, r := range idle {
		r.close()
	}
}

func (r *blobReader) start() error {
	r.index, _ = os.Stat(filepath.Join(r.gitDir, "index"))
	r.started = time.Now()
	ctx, cancel := context.WithCancel(context.Background())
	r.kill = cancel
	r.cmd = exec.CommandContext(ctx, "git", "--git-dir="+r.gitDir, "cat-file", "--batch")
	r.cmd.Dir = os.TempDir()
	r.cmd.Env = append(environ(), "LC_ALL=C", "GIT_OPTIONAL_LOCKS=0")
	shellrun.SetProcGroup(r.cmd, 0)
	in, err := r.cmd.StdinPipe()
	if err != nil {
		cancel()
		return err
	}
	out, err := r.cmd.StdoutPipe()
	if err == nil {
		err = r.cmd.Start()
	}
	if err != nil {
		in.Close()
		cancel()
		return err
	}
	r.in, r.out = in, bufio.NewReaderSize(out, 32<<10)
	return nil
}

func (r *blobReader) close() {
	if r.idle != nil {
		r.idle.Stop()
	}
	r.in.Close()
	r.kill()
	_ = r.cmd.Wait()
}

// stale 是这个进程不能拿来读 spec 了：仓库的 git 目录没了，或者要读索引，而它内存里的那份可能旧了。
func (r *blobReader) stale(spec string) bool {
	if !strings.HasPrefix(spec, ":") {
		_, err := os.Stat(r.gitDir)
		return err != nil
	}
	now, _ := os.Stat(filepath.Join(r.gitDir, "index"))
	if now == nil || r.index == nil {
		return now != nil || r.index != nil
	}
	return !now.ModTime().Equal(r.index.ModTime()) || now.Size() != r.index.Size() || r.started.Sub(r.index.ModTime()) < blobRacyWindow
}

// read 问一个对象。clean 为真是答完了、下一个可以接着问。
func (r *blobReader) read(spec string, limit int) (b []byte, clean bool, err error) {
	if _, err := io.WriteString(r.in, spec+"\n"); err != nil {
		return nil, false, errReaderGone
	}
	head, err := r.out.ReadString('\n')
	if err != nil {
		return nil, false, errReaderGone
	}
	switch head = strings.TrimRight(head, "\r\n"); head {
	case spec + " missing":
		return nil, true, fmt.Errorf("fatal: Not a valid object name %s", spec)
	case spec + " ambiguous":
		return nil, true, fmt.Errorf("fatal: ambiguous object name %s", spec)
	}
	f := strings.Split(head, " ") // "<对象名> <类型> <大小>"，后面是内容和一个换行
	if len(f) != 3 {
		return nil, false, errReaderGone
	}
	size, err := strconv.ParseInt(f[2], 10, 64)
	if err != nil || size < 0 {
		return nil, false, errReaderGone
	}
	var refuse error
	if f[1] != "blob" {
		refuse = fmt.Errorf("cat-file: %s is a %s, not a blob", spec, f[1])
	} else if limit > 0 && size > int64(limit) {
		refuse = errTooLarge
	}
	if refuse != nil {
		if size > blobMaxDrain {
			return nil, false, refuse
		}
		if _, err := io.CopyN(io.Discard, r.out, size+1); err != nil {
			return nil, false, errReaderGone
		}
		return nil, true, refuse
	}
	b = make([]byte, size+1)
	if _, err := io.ReadFull(r.out, b); err != nil || b[size] != '\n' {
		return nil, false, errReaderGone
	}
	return b[:size], true, nil
}
