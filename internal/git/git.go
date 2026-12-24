// Package git 包一层 git 命令行：只读的 status / diff / log / branches / blob（Run），
// 和会改仓库的写操作（RunOp：非交互、有超时、能取消）。写操作只在临时仓库上测。
package git

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/safefile"
	"github.com/lemoeade/grove/internal/shellrun"
	"github.com/lemoeade/grove/internal/textenc"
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
	Sub            string // 子模块：git status 里那三位（C 检出的提交变了、M 里面有改动、U 有未跟踪的，没有的是 .；提交里的总是 ...）；不是子模块为空
	Commit, Parent string // InCommit：哪次提交、和哪个父提交比（根提交为空）
	// Add / Del 是加了、删了几行（diff-tree --numstat，只有 InCommit 有）；Binary 是二进制，没有行数。
	Add, Del int
	Code     byte // M A D R C T U ?（冲突的都是 U）
	Dir      bool // 整个未跟踪的目录：git status 不带 -uall 时折叠成一项（Path 带尾斜杠，如 "harness/"），里面的文件见 Status.DirFiles
	Range    bool // InCommit：Parent 不是 Commit 的父提交，是"比较两个提交"的起点（DiffFiles）
	Binary   bool
	// 冲突（git status 的 u 记录）：Sides 是 git 写的两个字母，前一个是 HEAD 那边、后一个是合进来的那边：UU、AA 是两边都有，
	// 别的见 NoHead、NoIn；Gone 是工作区里没有这个文件。
	Sides string
	Gone  bool
	// Work 不空时（InCommit、Range）新的一边不是 Commit 里的那份，是这个工作树目录里磁盘上的文件：
	// 审查工作树时有没提交改动的文件（ReadWorktreeFiles）。
	Work string
}

// NoHead、NoIn 是冲突的文件 HEAD 那边、合进来的那边没有（删了，或者改了名）。缺一边的冲突没有标记。
func (c Change) NoHead() bool { return c.Sides == "DU" || c.Sides == "UA" || c.Sides == "DD" }
func (c Change) NoIn() bool   { return c.Sides == "UD" || c.Sides == "AU" || c.Sides == "DD" }

// OneSide 是冲突的文件只有一边有。
func (c Change) OneSide() bool { return c.NoHead() != c.NoIn() }

// IntentToAdd 报告 c 是不是 git add -N 加进来的新文件（status.renames=copies 时可能认成复制）：暂存区里只记了名字，内容是空的，
// git restore 会把它清空。这样加进来的整个仓库不算：它同子模块，git rm 不认。
func (c Change) IntentToAdd() bool {
	return c.Kind == Unstaged && (c.Code == 'A' || c.Code == 'C') && c.Sub == ""
}

// Run 在仓库里跑一条只读的 git 命令。
func Run(root string, args ...string) ([]byte, error) {
	return RunCtx(context.Background(), root, args...)
}

// RunCtx 同 Run，ctx 取消时杀掉 git（切工作区、关窗口时没读完的状态、diff、历史）。
func RunCtx(ctx context.Context, root string, args ...string) ([]byte, error) {
	var out bytes.Buffer
	err := runTo(ctx, root, &out, args...)
	return out.Bytes(), err
}

// readConfig 盖掉用户配置里会改变输出的几样：路径加引号转义；git log 在哈希前面多印验签结果、换成别的编码输出、
// 引用写全名（refs/heads/main）、--follow 时不列根提交、没叫它跟重命名也跟。
var readConfig = func() []string {
	var args []string
	for _, kv := range []string{
		"core.quotePath=false", "log.showSignature=false", "i18n.logOutputEncoding=UTF-8",
		"log.decorate=auto", "log.showRoot=true", "log.follow=false",
	} {
		args = append(args, "-c", kv)
	}
	return args
}()

// runTo 跑 git，标准输出写进 w；出错时错误是 git 的 stderr（ctx 取消时是 ErrCanceled）。
func runTo(ctx context.Context, root string, w output, args ...string) error {
	return runPipe(ctx, root, nil, w, args...)
}

// output 收一条只读命令的标准输出；Reset 清掉收到的，重跑前用。
type output interface {
	io.Writer
	Reset()
}

// errCut 是 git 成功退出了，标准输出却没读到头：别的进程还占着管道（它起的，或者同时在起、还没换成自己程序的），等了一会儿不等了。
var errCut = errors.New("git: output cut short")

// runPipe 同 runTo，标准输入是 in（nil 是没有）。输出没读到头时换一条管道重跑一遍：读到的多半是全的，可是说不准，
// 不能拿半截当全的用（暂存、保存都从读到的内容算）。
func runPipe(ctx context.Context, root string, in []byte, w output, args ...string) error {
	err := runOnce(ctx, root, in, w, args)
	if errors.Is(err, errCut) {
		w.Reset()
		err = runOnce(ctx, root, in, w, args)
	}
	if errors.Is(err, errCut) {
		return errors.New(i18n.T("git 退出了，但它起的程序还占着它的输出，没法确定读全了"))
	}
	return err
}

// toEnd 把读到的转给 w，记下读到头了没有。
type toEnd struct {
	w   io.Writer
	end bool
}

func (o *toEnd) Write(p []byte) (int, error) { return o.w.Write(p) }

// ReadFrom 是 exec.Cmd 从管道往这里拷的时候走的。
func (o *toEnd) ReadFrom(r io.Reader) (int64, error) {
	n, err := io.Copy(o.w, r)
	o.end = err == nil
	return n, err
}

func runOnce(ctx context.Context, root string, in []byte, w io.Writer, args []string) error {
	cmd := exec.CommandContext(ctx, "git", slices.Concat(readConfig, args)...)
	cmd.Dir = root
	cmd.Env = readEnv()
	var stderr bytes.Buffer
	out := &toEnd{w: w}
	cmd.Stdout, cmd.Stderr = out, &stderr
	if in != nil {
		cmd.Stdin = bytes.NewReader(in)
	}
	// 杀掉之后最多再等 WaitDelay 收尾：git 起的子进程（hook、fsmonitor、ssh）还拿着输出管道时不陪它一直等
	shellrun.SetProcGroup(cmd, 0)
	switch err := cmd.Run(); {
	case shellrun.Succeeded(err) && out.end: // 只有 stderr 还被占着的也是
		return nil
	case ctx.Err() != nil:
		return ErrCanceled
	case shellrun.Succeeded(err):
		return errCut
	default:
		msg := strings.TrimSpace(stderr.String())
		if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
			return readError{msg, exit}
		}
		return errors.New(cmp.Or(msg, err.Error()))
	}
}

// readError 是只读的 git 命令失败了：说的话和退出码（1 常常不是出错，是"没有"，见 answeredNo）。
type readError struct {
	msg  string
	exit *exec.ExitError
}

func (e readError) Error() string {
	if e.msg == "" {
		return i18n.Tf("git 没说原因就失败了（%v）", e.exit)
	}
	return e.msg
}

// answeredNo 是 err 不是出错，是 git 用退出码 1 说"没有"：没有共同祖先的 merge-base、一个都没被忽略的 check-ignore。
// 不看它说了什么：配置里有读不了的文件时，它照样会先说一句警告。
func answeredNo(err error) bool {
	var e readError
	return errors.As(err, &e) && e.exit.ExitCode() == 1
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

func (b *capBuffer) Reset() {
	b.buf.Reset()
	b.over = false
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

// DiffContent 是一项变更的两侧内容。
type DiffContent struct {
	Old, New         []byte
	OldName, NewName string
	Binary, TooLarge bool
	Note             string // 不能显示 diff 时的说明
	Submodule        bool   // 这一项是子模块（Note 写着两个提交）
	OldMode, NewMode string // 两边的权限（644、755）；只有内容一样时才读，别的为空
}

var errTooLarge = errors.New("too large")

// errNotRegular：工作区里这一项不是普通文件也不是符号链接（FIFO、设备、目录），不读（读 FIFO 会一直卡着）。
var errNotRegular = errors.New("not a regular file")

// LoadDiffContent 读取变更的两侧：
// 已暂存比较 HEAD 与索引，未暂存比较索引与工作区，未跟踪整个文件算新增，
// 冲突比较 HEAD 与工作区（索引里有多个版本；Code 'S' 比较两边：:2 HEAD 那边与 :3 合进来的），历史里的文件比较父提交与该提交。
// 每边最多 limit 字节（一般是 MaxDiffBytes，图片放宽到 8 MB）。
func LoadDiffContent(ctx context.Context, root string, ch Change, limit int) (DiffContent, error) {
	d := DiffContent{OldName: ch.Path, NewName: ch.Path}
	if ch.Orig != "" {
		d.OldName = ch.Orig
	}
	var err error
	if ch.Sub != "" && ch.Kind != InCommit { // 提交里的走下面的 sub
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
			d.New, err = readBlob(ctx, root, indexSpec(ch.Path), limit)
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
		if d.Old, err = readBlob(ctx, root, indexSpec(d.OldName), limit); err != nil {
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
	d.Binary = textenc.IsBinary(d.Old) || textenc.IsBinary(d.New)
	if bytes.Equal(d.Old, d.New) {
		d.OldMode, d.NewMode = fileModes(ctx, root, ch)
	}
	return d, nil
}

// fileModes 是一项变更两边的权限（只读）：内容一样时，变的多半是它。不是普通文件（符号链接）、只有一边、读不到都是空的。
func fileModes(ctx context.Context, root string, ch Change) (old, nw string) {
	if ch.Code == 'A' || ch.Code == 'D' {
		return "", ""
	}
	var args []string
	switch {
	case ch.Kind == Unstaged && ch.Orig == "":
		args = []string{"diff-files", "--raw", "-z", "--"}
	case ch.Kind == Staged:
		args = []string{"diff-index", "--cached", "-M", "--raw", "-z", "HEAD", "--"}
	case ch.Kind == InCommit && ch.Parent != "" && ch.Work == "":
		args = []string{"diff-tree", "-r", "-M", "--raw", "-z", "--no-commit-id", "--end-of-options", ch.Parent, ch.Commit, "--"}
	default:
		return "", ""
	}
	if args = append([]string{"--literal-pathspecs"}, args...); ch.Orig != "" {
		args = append(args, ch.Orig)
	}
	out, err := RunCtx(ctx, root, append(args, ch.Path)...)
	if err != nil {
		return "", ""
	}
	const regular = ":100"                         // ":100644 100755 …"
	head, _, _ := strings.Cut(string(out), "\x00") // 给的路径只有这一项变更
	if len(head) < 15 || !strings.HasPrefix(head, regular) || head[8:11] != regular[1:] {
		return "", ""
	}
	return head[4:7], head[11:14]
}

// Unmerged 是索引里还没合并的（冲突的）文件，和各自有哪几份：[1] 共同的祖先、[2] 我们的、[3] 他们的。
// 给了 rels（按字面）只看它们和它们里面的。
func Unmerged(ctx context.Context, root string, rels ...string) (map[string][4]bool, error) {
	out, err := RunCtx(ctx, root, append([]string{"--literal-pathspecs", "ls-files", "-z", "-u", "--"}, rels...)...)
	if err != nil {
		return nil, err
	}
	un := map[string][4]bool{}
	for _, rec := range splitZ(out) {
		meta, p, _ := strings.Cut(rec, "\t") // <mode> <hash> <stage>\t<path>
		if n := len(meta) - 1; n >= 0 && meta[n] >= '1' && meta[n] <= '3' {
			has := un[p]
			has[meta[n]-'0'] = true
			un[p] = has
		}
	}
	return un, nil
}

// ConflictCopies 是一个冲突文件的几份，都是 blob 的哈希，没有的为空。
type ConflictCopies struct {
	Base, Head, In string // 索引里的：共同的祖先、HEAD 那边、合进来的那边
	Left           string // git 停下来时写在工作区里的（AUTO_MERGE）；说不清为空
	Work           string // 工作区里现在的，照存进 git 的样子算
}

// Touched 是工作区里现在的这份不是 git 放的：有人手工改过。换成一边的会盖掉它。
func (c ConflictCopies) Touched() bool {
	return c.Work != "" && c.Work != c.Head && c.Work != c.In && c.Work != c.Left && c.Work != c.Base
}

// ReadConflict 读冲突文件 rel 的几份；已经不是冲突了的 ok 为 false。
func ReadConflict(ctx context.Context, root, rel string) (c ConflictCopies, ok bool, err error) {
	out, err := RunCtx(ctx, root, "--literal-pathspecs", "ls-files", "-z", "-u", "--", rel)
	if err != nil {
		return c, false, err
	}
	for _, rec := range splitZ(out) {
		meta, p, _ := strings.Cut(rec, "\t")
		if f := strings.Fields(meta); p == rel && len(f) == 3 { // <mode> <hash> <stage>
			ok = true
			switch f[2] {
			case "1":
				c.Base = f[1]
			case "2":
				c.Head = f[1]
			case "3":
				c.In = f[1]
			}
		}
	}
	if !ok {
		return c, false, nil
	}
	if out, err := RunCtx(ctx, root, "rev-parse", "-q", "--verify", "AUTO_MERGE:"+rel); err == nil { // 老的 git、不是 ort 合的没有它
		c.Left = strings.TrimSpace(string(out))
	}
	if fi, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel))); err == nil && fi.Mode().IsRegular() {
		if out, err := RunCtx(ctx, root, "hash-object", "--", rel); err != nil {
			return c, true, err
		} else {
			c.Work = strings.TrimSpace(string(out))
		}
	}
	return c, true, nil
}

// loadStages 读冲突文件索引里的两边：:2 是 HEAD 那边，:3 是合进来的。不叫我们的、他们的：变基时是反的。一边没有（那边删了、或只有一边加了）
// 就留空，Note 说明——界面显示这句话，不显示一边空的 diff。
func loadStages(ctx context.Context, root, rel string, limit int, d *DiffContent) error {
	un, err := Unmerged(ctx, root, rel)
	if err != nil {
		return err
	}
	has := un[rel]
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
		d.Note = i18n.T("合进来的那边删了这个文件")
	case !has[2] && has[3]:
		d.Note = i18n.T("HEAD 那边没有这个文件")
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
	f, err := safefile.OpenNoFollow(p)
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
