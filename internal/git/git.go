// Package git 包一层 git 命令行：只读的 status / diff / log / branches / blob（Run），
// 和会改仓库的写操作（RunOp：非交互、有超时、能取消）。写操作只在临时仓库上测。
package git

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/shellrun"
)

// 超过这个大小的文件不加载 diff，避免原型里一次性读入大文件。
const MaxDiffBytes = 2 << 20

// Kind 是变更列表的分组。
type Kind int

const (
	Staged    Kind = iota // 索引相对 HEAD 的改动
	Unstaged              // 工作区相对索引的改动
	Untracked             // 未跟踪
	InCommit              // 历史里某次提交改的文件
	Conflict              // 合并 / 变基 / 拣选冲突、还没解决的文件
)

func (k Kind) String() string {
	switch k {
	case Staged:
		return i18n.T("已暂存")
	case Unstaged:
		return i18n.T("未暂存")
	case InCommit:
		return i18n.T("提交")
	case Conflict:
		return i18n.T("冲突")
	default:
		return i18n.T("未跟踪")
	}
}

// Change 是变更列表里的一项。同一个文件既有暂存又有未暂存改动时出现两次。
type Change struct {
	Kind           Kind
	Path           string // 相对仓库根；重命名时是新路径
	Orig           string // 重命名/复制时的原路径
	Sub            string // 子模块：git status 里那三位（C 检出的提交变了、M 里面有改动、U 有未跟踪的，没有的是 .）；不是子模块为空
	Commit, Parent string // InCommit：哪次提交、和哪个父提交比（根提交为空）
	// Add / Del 是加了、删了几行（diff-tree --numstat，只有 InCommit 有）；Binary 是二进制，没有行数。
	Add, Del int
	Code     byte // M A D R C T U ?（冲突的都是 U）
	Dir      bool // 整个未跟踪的目录：git status 不带 -uall 时折叠成一项（Path 带尾斜杠，如 "harness/"），里面的文件见 Status.DirFiles
	Range    bool // InCommit：Parent 不是 Commit 的父提交，是"比较两个提交"的起点（DiffFiles）
	Binary   bool
	// Work 不空时（InCommit、Range）新的一边不是 Commit 里的那份，是这个工作树目录里磁盘上的文件：
	// 审查工作树时有没提交改动的文件（ReadWorktreeFiles）。
	Work string
}

// Run 在仓库里跑一条只读的 git 命令。
// GIT_OPTIONAL_LOCKS=0 让 git status 不去刷新磁盘上的索引（不写 index.lock）。
func Run(root string, args ...string) ([]byte, error) {
	return RunCtx(context.Background(), root, args...)
}

// RunCtx 同 Run，ctx 取消时杀掉 git（切工作区、关窗口时没读完的状态、diff、历史）。
func RunCtx(ctx context.Context, root string, args ...string) ([]byte, error) {
	var out bytes.Buffer
	err := runTo(ctx, root, &out, args...)
	return out.Bytes(), err
}

// runTo 跑 git，标准输出写进 w；出错时错误是 git 的 stderr（ctx 取消时是 ErrCanceled）。
func runTo(ctx context.Context, root string, w io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotePath=false"}, args...)...)
	cmd.Dir = root
	cmd.Env = append(environ(), "LC_ALL=C", "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = w
	// 杀掉之后最多再等 WaitDelay 收尾：git 起的子进程（hook、fsmonitor、ssh）还拿着输出管道时不陪它一直等
	shellrun.SetProcGroup(cmd, 0)
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ErrCanceled
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

// maxLsBytes 是 ls-files、blame 这些命令的输出最多收多少字节，防极端大仓库撑爆内存。
const maxLsBytes = 32 << 20

// capBuffer 收 git 的输出，超过 max 字节就不再收：Write 报错，cancel 让 git 马上停。
// buf 不嵌入：嵌入的 bytes.Buffer 带 ReadFrom，io.Copy 会绕过这里的 Write。
type capBuffer struct {
	buf    bytes.Buffer
	max    int
	over   bool
	cancel context.CancelFunc
}

func (b *capBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.max {
		b.over = true
		b.cancel()
		return 0, errTooLarge
	}
	return b.buf.Write(p)
}

// runCapped 同 RunCtx，输出最多收 limit 字节：超了就停掉 git，over 为真，out 是收到的前一截，不算出错。
func runCapped(ctx context.Context, root string, limit int, args ...string) (out []byte, over bool, err error) {
	sub, cancel := context.WithCancel(ctx)
	defer cancel()
	b := &capBuffer{max: limit, cancel: cancel}
	err = runTo(sub, root, b, args...)
	switch {
	case ctx.Err() != nil:
		return nil, false, ErrCanceled
	case b.over:
		return b.buf.Bytes(), true, nil
	case err != nil:
		return nil, false, err
	}
	return b.buf.Bytes(), false, nil
}

// listZ 跑一条带 -z 的列表命令，返回一条条记录。输出超过 maxLsBytes 时 over 为真，只有前面完整的那些。
func listZ(ctx context.Context, root string, args ...string) (recs []string, over bool, err error) {
	out, over, err := runCapped(ctx, root, maxLsBytes, args...)
	if over {
		out = out[:bytes.LastIndexByte(out, 0)+1]
	}
	return splitZ(out), over, err
}

// splitZ 拆开 -z 的输出，空的不要。每条单独拷一份：留下几条的不会拖着整个输出。
func splitZ(out []byte) []string {
	var recs []string
	for rec := range bytes.SplitSeq(out, []byte{0}) {
		if len(rec) > 0 {
			recs = append(recs, string(rec))
		}
	}
	return recs
}

// readBlob 读 spec（"rev:path"、":path"、":2:path"）这个 blob，最多 limit 字节；更大就停下返回 errTooLarge，
// 不先把几百 MB 的 blob 整个读进内存再嫌它大。默认走常驻 cat-file --batch 进程池。
func readBlob(ctx context.Context, root, spec string, limit int) ([]byte, error) {
	return readBlobBatch(ctx, root, spec, limit)
}

// readBlobOneShot 用单次 `git cat-file blob` 读 spec（用于含控制字符或回退路径）。
func readBlobOneShot(ctx context.Context, root, spec string, limit int) ([]byte, error) {
	if limit <= 0 {
		out, err := RunCtx(ctx, root, "cat-file", "--end-of-options", "blob", spec)
		if err != nil {
			return nil, err
		}
		return out, nil
	}
	subctx, cancel := context.WithCancel(ctx)
	defer cancel()
	b := &capBuffer{max: limit, cancel: cancel}
	err := runTo(subctx, root, b, "cat-file", "--end-of-options", "blob", spec)
	if ctx.Err() != nil {
		return nil, ErrCanceled
	}
	if b.over {
		return nil, errTooLarge
	}
	if err != nil {
		return nil, err
	}
	return b.buf.Bytes(), nil
}

// DiffContent 是一项变更的两侧内容。
type DiffContent struct {
	Old, New         []byte
	OldName, NewName string
	Binary, TooLarge bool
	Note             string // 不能显示 diff 时的说明
	Submodule        bool   // 这一项是子模块（Note 写着两个提交）
}

var errTooLarge = errors.New("too large")

// errNotRegular：工作区里这一项不是普通文件也不是符号链接（FIFO、设备、目录），不读（读 FIFO 会一直卡着）。
var errNotRegular = errors.New("not a regular file")

// LoadDiffContent 读取变更的两侧：
// 已暂存比较 HEAD 与索引，未暂存比较索引与工作区，未跟踪整个文件算新增，
// 冲突比较 HEAD 与工作区（索引里有多个版本；Code 'S' 比较两边：:2 我们的与 :3 他们的），历史里的文件比较父提交与该提交。
func LoadDiffContent(ctx context.Context, root string, ch Change) (DiffContent, error) {
	return LoadDiffContentMax(ctx, root, ch, MaxDiffBytes)
}

// LoadDiffContentMax 和 LoadDiffContent 一样，但每边最多 limit 字节（图片 diff 放宽到 8 MB）。
func LoadDiffContentMax(ctx context.Context, root string, ch Change, limit int) (DiffContent, error) {
	d := DiffContent{OldName: ch.Path, NewName: ch.Path}
	if ch.Orig != "" {
		d.OldName = ch.Orig
	}
	var err error
	if ch.Sub != "" {
		d.Note, d.Submodule = subDiffNote(ctx, root, ch)
		return d, nil
	}
	sub := func(err error) (DiffContent, error) { // 提交里的子模块：记的提交不在这个仓库里，cat-file 读不了
		if errors.Is(err, errTooLarge) {
			d.TooLarge = true
			return d, nil
		}
		if note, ok := subDiffNote(ctx, root, ch); ok {
			return DiffContent{OldName: d.OldName, NewName: d.NewName, Note: note, Submodule: true}, nil
		}
		return d, err
	}
	switch ch.Kind {
	case InCommit:
		if ch.Code != 'A' && ch.Parent != "" {
			if d.Old, err = readBlob(ctx, root, ch.Parent+":"+d.OldName, limit); err != nil {
				return sub(err)
			}
		}
		if ch.Work != "" {
			d.New, err = readWorkFile(ch.Work, ch.Path, limit)
			switch {
			case errors.Is(err, os.ErrNotExist): // 列出来之后又删了（或者本来就是删掉的）
				err = nil
			case errors.Is(err, errNotRegular):
				if note, ok := subDiffNote(ctx, root, ch); ok {
					d.Note, d.Submodule = note, true
					return d, nil
				}
			}
			break
		}
		if ch.Code != 'D' {
			if d.New, err = readBlob(ctx, root, ch.Commit+":"+ch.Path, limit); err != nil {
				return sub(err)
			}
		}
	case Untracked:
		d.New, err = readWorkFile(root, ch.Path, limit)
	case Staged:
		if ch.Code != 'A' {
			if d.Old, err = readBlob(ctx, root, "HEAD:"+d.OldName, limit); err != nil {
				break
			}
		}
		if ch.Code != 'D' {
			d.New, err = readBlob(ctx, root, ":"+ch.Path, limit)
		}
	case Conflict:
		if ch.Code == 'S' {
			err = loadStages(ctx, root, ch.Path, limit, &d)
			break
		}
		if d.Old, err = readBlob(ctx, root, "HEAD:"+ch.Path, limit); errors.Is(err, errTooLarge) {
			break
		}
		// HEAD 读不到（两边都新加的文件 HEAD 里没有）就当空的
		d.New, err = readWorkFile(root, ch.Path, limit)
		if errors.Is(err, os.ErrNotExist) { // 一边删了、一边改了，用户选了删
			err = nil
		}
	case Unstaged:
		// 没暂存的改名（git mv 之后 add -N 新名字）：暂存区里旧内容记在旧路径上，新路径那项是 add -N 的空占位
		if d.Old, err = readBlob(ctx, root, ":"+d.OldName, limit); err != nil {
			break
		}
		if ch.Code != 'D' {
			d.New, err = readWorkFile(root, ch.Path, limit)
		}
	}
	switch {
	case errors.Is(err, errTooLarge):
		d.TooLarge = true
		return d, nil
	case errors.Is(err, errNotRegular):
		if fi, statErr := os.Lstat(filepath.Join(root, ch.Path)); statErr == nil && fi.IsDir() {
			d.Note = i18n.T("这是一个未跟踪目录，git status 把它折叠成一项（展开需要 -uall）")
		} else {
			d.Note = i18n.T("工作区里这一项不是普通文件（FIFO、设备之类），不读它的内容")
		}
		return d, nil
	case err != nil:
		return d, err
	}
	if len(d.Old) > limit || len(d.New) > limit {
		d.TooLarge = true
		return d, nil
	}
	d.Binary = IsBinary(d.Old) || IsBinary(d.New)
	return d, nil
}

// loadStages 读冲突文件索引里的两边：:2 是我们的（HEAD 那边），:3 是他们的。一边没有（那边删了、或只有一边加了）
// 就留空，Note 说明——界面显示这句话，不显示一边空的 diff。
func loadStages(ctx context.Context, root, rel string, limit int, d *DiffContent) error {
	out, err := RunCtx(ctx, root, "ls-files", "-z", "-u", "--", rel)
	if err != nil {
		return err
	}
	var has [4]bool
	for _, rec := range strings.Split(string(out), "\x00") {
		// <mode> <hash> <stage>\t<path>
		if meta, _, ok := strings.Cut(rec, "\t"); ok {
			if f := strings.Fields(meta); len(f) == 3 && len(f[2]) == 1 && f[2][0] >= '1' && f[2][0] <= '3' {
				has[f[2][0]-'0'] = true
			}
		}
	}
	if has[2] {
		if d.Old, err = readBlob(ctx, root, ":2:"+rel, limit); err != nil {
			return err
		}
	}
	if has[3] {
		if d.New, err = readBlob(ctx, root, ":3:"+rel, limit); err != nil {
			return err
		}
	}
	switch {
	case has[2] && !has[3]:
		d.Note = i18n.T("他们那边删了这个文件")
	case !has[2] && has[3]:
		d.Note = i18n.T("我们这边没有这个文件")
	case !has[2] && !has[3]:
		d.Note = i18n.T("索引里已经没有这个文件的冲突了")
	}
	return nil
}

func readWorkFile(root, rel string, limit int) ([]byte, error) {
	p := filepath.Join(root, rel)
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	switch {
	case fi.Mode()&os.ModeSymlink != 0:
		// git 记的是链接本身（120000）：内容是它指向哪里，不是指向的那个文件
		t, err := os.Readlink(p)
		return []byte(t), err
	case !fi.Mode().IsRegular():
		return nil, errNotRegular
	case fi.Size() > int64(limit):
		return nil, errTooLarge
	}
	// 看过是普通文件，打开前也可能被换成 FIFO / 链接：不跟链接、不阻塞地开，开了再看一次；读也最多读 limit+1
	f, err := openNoFollow(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, errNotRegular
	}
	b, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err == nil && len(b) > limit {
		return nil, errTooLarge
	}
	return b, err
}

func IsBinary(b []byte) bool {
	if len(b) > 8000 {
		b = b[:8000]
	}
	return bytes.IndexByte(b, 0) >= 0
}
