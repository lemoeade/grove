package git

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/shellrun"
)

// 这个文件是会改仓库的 git 操作（RunOp），只在用户明确点了按钮或菜单后才跑；还有仓库在哪、它的 git 目录在哪。

// opTimeout 是一条会改仓库的命令最多跑多久（fetch / push 走网络）；有 Keep 时是多久没有进展（见 Keep）。测试里改短。
var opTimeout = 2 * time.Minute

// killAfter 是取消后等 git 自己收尾（SIGTERM）的时间，过了就连它的子进程（ssh、远程助手）一起 SIGKILL。测试里改短。
var killAfter = 3 * time.Second

// ErrCanceled 是命令被取消了（用户点了取消、切工作区、退出）。
var ErrCanceled = errors.New("已取消")

// RunOp 跑一条可能改仓库的 git 命令，stdout 和 stderr 合在一起返回；input 不空时从标准输入喂给它。
// 不交互：不会弹凭据提示、不会开编辑器（没给 -m 的 commit 会因为空信息而失败）。
// git 在自己的进程组里跑：ctx 取消时整组先收到 SIGTERM，killAfter 后还没退的整组 SIGKILL，
// 返回 ErrCanceled；超过 opTimeout 同样结束，返回超时的错误。git 自己成功退出了就是成了（shellrun.Succeeded），
// 哪怕同时在取消、钩子（hook）留在后台的进程还占着输出。
func RunOp(ctx context.Context, root, input string, args ...string) (string, error) {
	return RunOpKeep(ctx, root, input, nil, nil, args...)
}

// RunOpKeep 同 RunOp。env 接在默认的环境变量后面（同一个键后面的赢）：交互式变基用它把
// GIT_SEQUENCE_EDITOR 换成复制写好的 todo，每条写命令都用它带上凭据提示（GIT_ASKPASS 等，见 internal/askpass）。keep 是这条命令的超时钟（nil 就是固定的 opTimeout）：凭据框开着时 Hold 住，答完 Release。
func RunOpKeep(ctx context.Context, root, input string, env []string, keep *Keep, args ...string) (string, error) {
	defer BeginBlobWrite(root)()
	tctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var timedOut atomic.Bool
	if keep == nil {
		keep = &Keep{}
	}
	keep.start(opTimeout, func() {
		timedOut.Store(true)
		cancel()
	})
	defer keep.stop()
	cmd := newOp(tctx, root, env, args)
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	text := strings.TrimRight(out.String(), "\n")
	switch {
	case shellrun.Succeeded(err):
	case ctx.Err() != nil:
		return text, ErrCanceled
	case timedOut.Load():
		return text, fmt.Errorf(i18n.T("超过 %s 没结束，已终止"), opTimeout)
	default:
		if exit := (*exec.ExitError)(nil); text == "" && errors.As(err, &exit) {
			text = i18n.Tf("git 没说原因就失败了（%v），多半是仓库里的钩子（hook）拦下的", exit)
		}
		text = cmp.Or(text, err.Error())
		return text, errors.New(text)
	}
	return text, nil
}

// maxArgBytes 是一条命令的参数里最多放多少字节的路径。系统给的是参数和环境变量一共 1 MB（macOS）、整行 32 K 个字符（Windows）。
var maxArgBytes = func() int {
	if runtime.GOOS == "windows" {
		return 24 << 10
	}
	return 512 << 10
}()

// ArgBatches 把 paths 分成几批，每批写得进一条命令的参数：一万来个文件的路径就超过系统的上限，命令起都起不来（E2BIG）。
func ArgBatches(paths []string) [][]string {
	var out [][]string
	start, size := 0, 0
	for i, p := range paths {
		n := len(p) + 9 // 结尾的 NUL 和参数表里的指针也算在 1 MB 里
		if size+n > maxArgBytes && i > start {
			out = append(out, paths[start:i:i])
			start, size = i, 0
		}
		size += n
	}
	if start < len(paths) {
		out = append(out, paths[start:])
	}
	return out
}

// newOp 是写命令共用的 git 进程：默认的环境（不交互、英文、不开编辑器和分页）接上 env，自己一个进程组，
// ctx 取消时整组先 SIGTERM、killAfter 后还没退的整组 SIGKILL（在 shellrun.SetProcGroup 的 Cancel 里完成，Wait 回收后不再按 PID 发信号）。
// 提交信息给的都是 UTF-8，照 UTF-8 记：配了 i18n.commitEncoding=GBK 的，git 会把它原样标成 GBK，哪儿看都是乱码。
func newOp(ctx context.Context, dir string, env, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotePath=false", "-c", "color.ui=never",
		"-c", "i18n.commitEncoding=UTF-8"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(environ(), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true",
		"GIT_SEQUENCE_EDITOR=true", "GIT_PAGER=cat", "PAGER=cat", "GIT_ASKPASS=true")
	cmd.Env = append(cmd.Env, env...)
	shellrun.SetProcGroup(cmd, killAfter)
	return cmd
}

// lockNames 是 git 写东西时拿的锁文件（相对 git 目录）。命令被杀掉时可能留下，之后的写命令会报
// "Unable to create '….lock': File exists"。
var lockNames = []string{"index.lock", "HEAD.lock", "config.lock", "packed-refs.lock", "shallow.lock"}

// StaleLocks 是仓库里现在在的锁文件（绝对路径，只读的 rev-parse 加 stat）。取消一条写命令之后看一眼，
// 只提醒，不删：也可能是别的程序正在用。
func StaleLocks(root string) []string {
	args := []string{"rev-parse"}
	for _, n := range lockNames {
		args = append(args, "--git-path", n)
	}
	out, err := Run(root, args...)
	if err != nil {
		return nil
	}
	var locks []string
	for _, p := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if p == "" {
			continue
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(root, p)
		}
		if _, err := os.Stat(p); err == nil {
			locks = append(locks, filepath.Clean(p))
		}
	}
	return locks
}

// SplitArgs 把用户敲的一行命令拆成参数，支持单双引号和反斜杠（同 shell）；开头的 git 去掉。
func SplitArgs(line string) []string {
	args := SplitWords(line)
	if len(args) > 0 && args[0] == "git" {
		args = args[1:]
	}
	return args
}

// SplitWords 和 SplitArgs 一样拆，开头的 git 不去掉（终端配置的参数）。
func SplitWords(line string) []string {
	var args []string
	var cur strings.Builder
	in, quote, esc := false, byte(0), false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		switch {
		case esc:
			cur.WriteByte(ch)
			esc = false
		case ch == '\\' && quote == '"' && (i+1 == len(line) || !strings.ContainsRune("$`\"\\", rune(line[i+1]))):
			cur.WriteByte(ch) // 双引号里它只转义这四个字符："a\|b" 里的是正则的，原样留着
		case ch == '\\' && quote != '\'':
			esc = true
			in = true
		case quote != 0:
			if ch == quote {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
		case ch == '"' || ch == '\'':
			quote = ch
			in = true
		case ch == ' ' || ch == '\t':
			if in {
				args = append(args, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteByte(ch)
			in = true
		}
	}
	if in {
		args = append(args, cur.String())
	}
	return args
}

// Blob 是某个版本里一个文件的内容（只读）：rev 为 "HEAD"、提交哈希，或 "" 表示索引。
// 没有这个文件时为 nil，空文件为非 nil 的空切片。
func Blob(root, rev, rel string) []byte {
	spec := rev + ":" + rel
	if rev == "" {
		spec = indexSpec(rel)
	}
	out, err := readBlob(context.Background(), root, spec, 0)
	if err != nil {
		return nil
	}
	if out == nil {
		out = []byte{}
	}
	return out
}

// Toplevel 是 dir 所在 Git 仓库的根（只读的 rev-parse），不在仓库里时报错。
func Toplevel(dir string) (string, error) {
	out, err := Run(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf(i18n.T("%s 不是 Git 仓库（%s）"), dir, err)
	}
	return filepath.Clean(strings.TrimRight(string(out), "\r\n")), nil
}

// NotRepo 是 dir 是个还在的目录、但不在任何 Git 仓库里（只读的 rev-parse）：普通文件夹。目录不在了、
// git 报别的错（权限、所有者不对……）都不算，那些照常当仓库的错显示。
func NotRepo(dir string) bool {
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return false
	}
	_, err := Run(dir, "rev-parse", "--show-toplevel")
	return err != nil && strings.Contains(err.Error(), "not a git repository")
}

// gitDirsOnDisk 看磁盘找 root 的 git 目录和公共目录，不用起进程：.git 是目录（普通仓库），或者是写着 "gitdir: …" 的文件
// （链接的工作树、子模块）。.git 是符号链接、root 是仓库里的子目录，或者看着不对时 ok 为假，得问 git。
func gitDirsOnDisk(root string) (gitDir, commonDir string, ok bool) {
	dotGit := filepath.Join(root, ".git")
	fi, err := os.Lstat(dotGit)
	switch {
	case err != nil || !filepath.IsAbs(root):
		return "", "", false
	case fi.IsDir():
		gitDir = dotGit
	case fi.Mode().IsRegular():
		gitDir, _ = readDirFile(dotGit, "gitdir: ")
	}
	if gitDir == "" {
		return "", "", false
	}
	if commonDir, ok = readDirFile(filepath.Join(gitDir, "commondir"), ""); !ok {
		commonDir = gitDir
	}
	for _, p := range []string{filepath.Join(gitDir, "HEAD"), filepath.Join(commonDir, "objects")} {
		if _, err := os.Stat(p); err != nil {
			return "", "", false
		}
	}
	return RealPath(gitDir), RealPath(commonDir), true
}

// readDirFile 读文件 name 里 prefix 后面写着的目录（相对的是相对 name 所在的目录）。
func readDirFile(name, prefix string) (dir string, ok bool) {
	b, err := os.ReadFile(name)
	if err != nil {
		return "", false
	}
	dir, ok = strings.CutPrefix(strings.TrimRight(string(b), "\r\n"), prefix)
	if !ok || dir == "" {
		return "", false
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(filepath.Dir(name), dir)
	}
	return dir, true
}

// GitDirs 是仓库的 git 目录和公共目录（绝对路径）：普通仓库看一眼磁盘就知道，别的问 git（只读的 rev-parse）。
// 普通仓库两个都是 <根>/.git；链接的工作树（git worktree）的 git 目录在主仓库的 .git/worktrees/<名字> 下，
// 公共目录是主仓库的 .git。
func GitDirs(root string) (gitDir, commonDir string, err error) {
	return GitDirsCtx(context.Background(), root)
}

// GitDirsCtx 同 GitDirs，ctx 能取消。
func GitDirsCtx(ctx context.Context, root string) (gitDir, commonDir string, err error) {
	if gitDir, commonDir, ok := gitDirsOnDisk(root); ok {
		return gitDir, commonDir, nil
	}
	out, err := RunCtx(ctx, root, "rev-parse", "--absolute-git-dir", "--git-common-dir")
	if err != nil {
		return "", "", err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 2 {
		return "", "", fmt.Errorf(i18n.T("rev-parse 的输出不对：%q"), out)
	}
	gitDir, commonDir = filepath.Clean(lines[0]), lines[1]
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(root, commonDir)
	}
	return gitDir, filepath.Clean(commonDir), nil
}
