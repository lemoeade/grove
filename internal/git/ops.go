package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/shellrun"
)

// 这个文件是会改仓库的 git 操作和历史 / 分支的读取。
// 写操作只在用户明确点了按钮或菜单后才跑（RunOp），读操作走 Run / RunCtx。

// opTimeout 是一条会改仓库的命令最多跑多久（fetch / push 走网络）；有 Keep 时是多久没有进展（见 Keep）。测试里改短。
var opTimeout = 2 * time.Minute

// killAfter 是取消后等 git 自己收尾（SIGTERM）的时间，过了就连它的子进程（ssh、远程助手）一起 SIGKILL。
const killAfter = 3 * time.Second

// ErrCanceled 是命令被取消了（用户点了取消、切工作区、退出）。
var ErrCanceled = errors.New("已取消")

// RunRW 跑一条可能改仓库的 git 命令（不能取消，测试和一次性的小命令用），见 RunOp。
func RunRW(root string, args ...string) (string, error) { return RunRWInput(root, "", args...) }

// RunRWInput 同 RunRW，input 不空时从标准输入喂给命令（git apply 的补丁）。
func RunRWInput(root, input string, args ...string) (string, error) {
	return RunOp(context.Background(), root, input, args...)
}

// RunOp 跑一条可能改仓库的 git 命令，stdout 和 stderr 合在一起返回；input 不空时从标准输入喂给它。
// 不交互：不会弹凭据提示、不会开编辑器（没给 -m 的 commit 会因为空信息而失败）。
// git 在自己的进程组里跑：ctx 取消时整组先收到 SIGTERM，killAfter 后还没退的整组 SIGKILL，
// 返回 ErrCanceled；超过 opTimeout 同样结束，返回超时的错误。
func RunOp(ctx context.Context, root, input string, args ...string) (string, error) {
	return RunOpEnv(ctx, root, input, nil, args...)
}

// RunOpEnv 同 RunOp，env 接在默认的环境变量后面（同一个键后面的赢）：交互式变基用它把
// GIT_SEQUENCE_EDITOR 换成复制写好的 todo，每条写命令都用它带上凭据提示（GIT_ASKPASS 等，见 internal/askpass）。
func RunOpEnv(ctx context.Context, root, input string, env []string, args ...string) (string, error) {
	return RunOpKeep(ctx, root, input, env, nil, args...)
}

// RunOpKeep 同 RunOpEnv，keep 是这条命令的超时钟（nil 就是固定的 opTimeout）：凭据框开着时 Hold 住，答完 Release。
func RunOpKeep(ctx context.Context, root, input string, env []string, keep *Keep, args ...string) (string, error) {
	// 写命令跑着时不留常驻 cat-file 进程（它们开着包文件，Windows 上 gc 删不掉旧包）；
	// 结束后再失效一次：写命令可能改写了索引或对象库。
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
	case ctx.Err() != nil:
		return text, ErrCanceled
	case timedOut.Load():
		return text, fmt.Errorf(i18n.T("超过 %s 没结束，已终止"), opTimeout)
	case err != nil:
		if text == "" {
			text = err.Error()
		}
		return text, errors.New(text)
	}
	return text, nil
}

// newOp 是写命令共用的 git 进程：默认的环境（不交互、英文、不开编辑器和分页）接上 env，自己一个进程组，
// ctx 取消时整组先 SIGTERM、killAfter 后还没退的整组 SIGKILL（在 shellrun.SetProcGroup 的 Cancel 里完成，Wait 回收后不再按 PID 发信号）。
func newOp(ctx context.Context, dir string, env, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotePath=false", "-c", "color.ui=never"}, args...)...)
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

// SplitArgs 把用户敲的一行命令拆成参数，支持单双引号和反斜杠；开头的 git 去掉。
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

// Branch 是一个本地或远程分支。
type Branch struct {
	Name     string // 本地名，或 origin/x
	Remote   bool
	Current  bool
	Upstream string
	Hash     string
	Date     time.Time
	Worktree string // 检出在哪个工作树（绝对路径）；没在任何地方检出为空，在 root 自己这里检出就是 root 的路径
}

// CheckedOutElsewhere 是这个本地分支检出在 root 以外的工作树里（git switch 过去会被拒绝）。
func (b Branch) CheckedOutElsewhere(root string) bool {
	return !b.Remote && b.Worktree != "" && !SamePath(b.Worktree, root)
}

// RefsResult 是 ReadRefs 一次 for-each-ref 读出的分支列表与头部/远程/贮藏摘要。
type RefsResult struct {
	Branches       []Branch
	Head           string // 当前分支（%(HEAD) == "*"）的完整提交哈希；分离 HEAD 或空仓库为空
	HeadRoot       bool   // 当前分支指向根提交（无父提交）
	HasRemote      bool   // 存在任意 refs/remotes/* 引用（含 origin/HEAD 这类符号引用）
	HasStash       bool   // 存在 refs/stash（兼容松散引用、packed-refs 与 reftable）
	UpstreamRemote bool   // 当前分支的原始 %(upstream) 以 "refs/remotes/" 开头
	CurrentBranch  string // 当前分支短名（%(HEAD) == "*"）；分离 HEAD 为空
}

const refsFormat = "--format=%(refname)%00%(objectname:short)%00%(upstream)%00%(committerdate:unix)%00%(HEAD)%00%(symref)%00%(worktreepath)%00%(objectname)%00%(parent)%00"

var (
	refsRecSep        = []byte{0, '\n'}
	refStash          = []byte("refs/stash")
	prefixRefsHeads   = []byte("refs/heads/")
	prefixRefsRemotes = []byte("refs/remotes/")
)

// ReadRefs 一次 for-each-ref 列出本地和远程分支（最近提交在前），并顺带提取当前分支的 HEAD 哈希/是否根提交、
// 是否存在远程引用与贮藏、以及当前分支上游是否为远程跟踪分支。
// 用完整的 %(refname) 剥前缀（避免与同名标签冲突时 %(refname:short) 变成 "heads/…"），用 %00 分隔（防 worktreepath 含换行）。
func ReadRefs(ctx context.Context, root string) (RefsResult, error) {
	out, err := RunCtx(ctx, root, "for-each-ref", "--sort=-committerdate", refsFormat, "refs/heads", "refs/remotes", "refs/stash")
	if err != nil {
		return RefsResult{}, err
	}
	return parseRefs(out), nil
}

// parseRefs 解析 ReadRefs 的原始输出（零 bytes.Split / strings.Split）。
func parseRefs(out []byte) RefsResult {
	var res RefsResult
	if len(out) == 0 {
		return res
	}
	res.Branches = make([]Branch, 0, bytes.Count(out, refsRecSep))
	rem := out
	for len(rem) > 0 {
		var rec []byte
		if i := bytes.Index(rem, refsRecSep); i >= 0 {
			rec, rem = rem[:i], rem[i+2:]
		} else {
			rec, rem = bytes.TrimSuffix(rem, []byte{0}), nil
		}
		if len(rec) == 0 {
			continue
		}
		f0, r, ok0 := cutByte(rec, 0) // %(refname)
		f1, r, ok1 := cutByte(r, 0)   // %(objectname:short)
		f2, r, ok2 := cutByte(r, 0)   // %(upstream)
		f3, r, ok3 := cutByte(r, 0)   // %(committerdate:unix)
		f4, r, ok4 := cutByte(r, 0)   // %(HEAD)
		f5, r, ok5 := cutByte(r, 0)   // %(symref)
		f6, r, ok6 := cutByte(r, 0)   // %(worktreepath)
		f7, f8, ok7 := cutByte(r, 0)  // %(objectname), %(parent)
		if !(ok0 && ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7) {
			continue
		}
		if bytes.Equal(f0, refStash) {
			res.HasStash = true
			continue
		}
		isRemote := bytes.HasPrefix(f0, prefixRefsRemotes)
		if isRemote {
			// 在跳过 origin/HEAD 符号引用之前先记 HasRemote，与 `for-each-ref --count=1 refs/remotes` 语义一致
			res.HasRemote = true
		}
		if len(f5) != 0 { // 跳过 origin/HEAD 这种符号引用
			continue
		}
		var name string
		switch {
		case bytes.HasPrefix(f0, prefixRefsHeads):
			name = string(f0[len(prefixRefsHeads):])
		case isRemote:
			name = string(f0[len(prefixRefsRemotes):])
		default:
			continue
		}
		cur := len(f4) == 1 && f4[0] == '*'
		var hash string
		if cur {
			res.CurrentBranch = name
			res.Head = string(f7)
			res.HeadRoot = len(f8) == 0
			res.UpstreamRemote = bytes.HasPrefix(f2, prefixRefsRemotes)
			if bytes.HasPrefix(f7, f1) {
				hash = res.Head[:len(f1)]
			} else {
				hash = string(f1)
			}
		} else {
			hash = string(f1)
		}
		upB := bytes.TrimPrefix(bytes.TrimPrefix(f2, prefixRefsRemotes), prefixRefsHeads)
		b := Branch{Name: name, Hash: hash, Upstream: string(upB), Current: cur, Remote: isRemote}
		if len(f6) > 0 {
			b.Worktree = filepath.Clean(string(f6))
		}
		unix, _ := parseInt64Bytes(f3)
		b.Date = time.Unix(unix, 0)
		res.Branches = append(res.Branches, b)
	}
	return res
}

// Branches 列出本地和远程分支，最近提交的在前。
func Branches(ctx context.Context, root string) ([]Branch, error) {
	res, err := ReadRefs(ctx, root)
	if err != nil {
		return nil, err
	}
	return res.Branches, nil
}

// Commit 是历史里的一次提交。
type Commit struct {
	Hash, Short string
	Parents     []string
	Author      string
	Email       string
	Date        time.Time
	Refs        []string // 指向它的分支 / 标签，HEAD -> 的那个在最前
	Subject     string
	Body        string
	Agent       string // 正文的 Co-Authored-By: trailer 认出的编码 agent（AgentOf），不是为空
}

const LogPage = 200

// LogQuery 是读历史时的筛选。零值是 HEAD 往前的全部。
type LogQuery struct {
	All    bool   // 所有分支：本地、远程分支和标签（不含贮藏），否则只 HEAD
	Rev    string // 从这个提交往前读（工作树的 HEAD），代替 HEAD 和 All
	Search string // 提交信息或作者里有它（不分大小写、不当正则），或是某个提交哈希的开头
	Path   string // 只看动过这个文件或目录的提交（仓库内路径）
	Follow bool   // Path 是文件：跟着重命名往前找（git log --follow）

	// 历史搜索框的查询语法拆出来的别的条件，和 Search 是"且"
	Regex   bool      // Search 是正则（git log -E）：信息或作者里匹配，不再认哈希开头
	Authors []string  // 作者名或邮箱里有其中一个（不分大小写、不当正则）；有它时 Search 不再按作者找
	After   time.Time // 提交时间在这之后（含），零值不限
	Before  time.Time // 提交时间在这之前，零值不限
	Paths   []string  // 动过其中任一个文件或目录（仓库内路径）；有 Path（文件历史）时不算
}

// Narrowed 是这次读只要一部分提交（有搜索词或别的条件），提交图没意义；Path（文件历史）另算。
func (q LogQuery) Narrowed() bool {
	return q.Search != "" || len(q.Authors) > 0 || !q.After.IsZero() || !q.Before.IsZero() || q.Path == "" && len(q.Paths) > 0
}

// filterArgs 是 Search 以外的条件给 git log 的参数：作者（-i，Regex 时 -E 也管它，就先转义）、时间。
// 路径在 logRun 里接在 -- 后面。
func (q LogQuery) filterArgs() []string {
	var args []string
	for _, a := range q.Authors {
		if q.Regex && q.Search != "" {
			a = regexp.QuoteMeta(a)
		}
		args = append(args, "--author="+a)
	}
	if len(q.Authors) > 0 && (q.Search == "" || !q.Regex) {
		args = append(args, "-F")
	}
	if len(q.Authors) > 0 {
		args = append(args, "-i")
	}
	if !q.After.IsZero() {
		args = append(args, "--since=@"+strconv.FormatInt(q.After.Unix(), 10))
	}
	if !q.Before.IsZero() {
		// --until 是"不晚于"，before 要的是"早于"
		args = append(args, "--until=@"+strconv.FormatInt(q.Before.Unix()-1, 10))
	}
	return args
}

// localMatcher 预先将查询词小写化并算好哈希前缀标记，避免 --follow 本地筛选时对每条提交重复分配。
type localMatcher struct {
	q         LogQuery
	re        *regexp.Regexp
	authors   []string
	search    string
	hashPref  bool
	committed map[string]time.Time // 哈希 → 提交者时间（有时间条件时才读）
}

func newLocalMatcher(q LogQuery, re *regexp.Regexp) localMatcher {
	m := localMatcher{q: q, re: re}
	if len(q.Authors) > 0 {
		m.authors = make([]string, len(q.Authors))
		for i, a := range q.Authors {
			m.authors[i] = strings.ToLower(a)
		}
	}
	if q.Search != "" && re == nil {
		m.search = strings.ToLower(q.Search)
		m.hashPref = isHashPrefix(m.search)
	}
	return m
}

// match 是这个提交满足 q 的条件（文件历史跟着重命名时在这边筛）：时间同 git 的 --since / --until 按提交者时间比
// （committed 里没有的退回作者时间），正则按 Go 的语法。
func (m *localMatcher) match(c Commit) bool {
	if len(m.authors) > 0 {
		authorLow := strings.ToLower(c.Author)
		emailLow := strings.ToLower(c.Email)
		matched := false
		for _, a := range m.authors {
			if strings.Contains(authorLow, a) || strings.Contains(emailLow, a) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	date := c.Date
	if t, ok := m.committed[c.Hash]; ok {
		date = t
	}
	if !m.q.After.IsZero() && date.Before(m.q.After) || !m.q.Before.IsZero() && !date.Before(m.q.Before) {
		return false
	}
	switch {
	case m.q.Search == "":
		return true
	case m.re != nil:
		return m.re.MatchString(c.Subject) || m.re.MatchString(c.Body) || len(m.authors) == 0 && (m.re.MatchString(c.Author) || m.re.MatchString(c.Email))
	case len(m.authors) > 0:
		return strings.Contains(strings.ToLower(c.Subject), m.search) || strings.Contains(strings.ToLower(c.Body), m.search) ||
			m.hashPref && strings.HasPrefix(c.Hash, m.search)
	}
	return strings.Contains(strings.ToLower(c.Subject), m.search) || strings.Contains(strings.ToLower(c.Body), m.search) ||
		strings.Contains(strings.ToLower(c.Author), m.search) || strings.Contains(strings.ToLower(c.Email), m.search) ||
		m.hashPref && strings.HasPrefix(c.Hash, m.search)
}

// BadDate 是 ResolveDate 认不出的日期。
var BadDate = errors.New("bad date")

// ResolveDate 把历史搜索里写的日期换成时间：yyyy-mm-dd hh:mm:ss（本地时间）自己认，别的（2 weeks ago、yesterday）
// 交给 git（rev-parse --since，只读，要在仓库里跑）。git 认不出的一律当"现在"，所以得到"现在"又不是 now / today 时算认不出。
func ResolveDate(ctx context.Context, root, s string) (time.Time, error) {
	if t, err := time.ParseInLocation(time.DateTime, s, time.Local); err == nil {
		return t, nil
	}
	before := time.Now().Unix()
	out, err := RunCtx(ctx, root, "rev-parse", "--since="+s)
	if err != nil {
		return time.Time{}, err
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(string(out)), "--max-age="), 10, 64)
	if err != nil {
		return time.Time{}, BadDate
	}
	if l := strings.ToLower(strings.TrimSpace(s)); n >= before && l != "now" && l != "today" {
		return time.Time{}, BadDate
	}
	return time.Unix(n, 0), nil
}

// logFormat 是 Log 读的字段，用 \x1f 隔开、每条以 NUL 结尾（-z）；时间用 %at（Unix 秒）避免每条 time.Parse。
const logFormat = "--format=%H%x1f%h%x1f%P%x1f%an%x1f%ae%x1f%at%x1f%D%x1f%s%x1f%b"

// MaxFollowSearch 是文件历史（跟着重命名）里搜索时最多读的提交数。
const MaxFollowSearch = 5000

// RevHash 是 rev 指的提交的完整哈希（只读的 rev-parse），没有（还没有提交、分支没了）是空的。
func RevHash(ctx context.Context, root, rev string) string {
	out, err := RunCtx(ctx, root, "rev-parse", "-q", "--verify", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Log 读历史，从第 skip 条起最多 n 条；仓库还没有提交时返回空。有 Search 时是按信息找、按作者找
// 和哈希对得上的那个合在一起，按时间排（各取前 skip+n 条再合，分页照样对）；别的条件（作者、时间、路径）每一趟都带上。
// 没有 Search 时按 --date-order：父提交一定排在它所有的子提交后面（提交图要），别的照样按提交时间。
func Log(ctx context.Context, root string, skip, n int, q LogQuery) ([]Commit, error) {
	filter := q.filterArgs()
	if q.Follow && q.Path != "" && q.Narrowed() {
		// --follow 和 --grep / --author 一起用时，git 先按信息筛掉了改名的那个提交，就跟不到改名前：
		// 读这个文件的整段历史（最多 MaxFollowSearch 条）在这边筛
		var re *regexp.Regexp
		if q.Regex && q.Search != "" {
			var err error
			if re, err = regexp.Compile("(?i)" + q.Search); err != nil {
				return nil, err
			}
		}
		whole := LogQuery{Rev: q.Rev, All: q.All, Path: q.Path, Follow: true}
		cs, err := logRun(ctx, root, whole, "", "-n", strconv.Itoa(MaxFollowSearch))
		if err != nil {
			return nil, err
		}
		m := newLocalMatcher(q, re)
		if !q.After.IsZero() || !q.Before.IsZero() {
			// 时间同别的历史（git 的 --since / --until）按提交者时间筛；Commit.Date 是作者时间，另读一遍 %ct
			if m.committed, err = commitTimes(ctx, root, whole, MaxFollowSearch); err != nil {
				return nil, err
			}
		}
		cs = slices.DeleteFunc(cs, func(c Commit) bool { return !m.match(c) })
		if skip >= len(cs) {
			return nil, nil
		}
		return cs[skip:min(len(cs), skip+n)], nil
	}
	if q.Search == "" {
		return logRun(ctx, root, q, "", append(filter, "--date-order", "--skip="+strconv.Itoa(skip), "-n", strconv.Itoa(n))...)
	}
	limit := []string{"-n", strconv.Itoa(skip + n)}
	mode := "-F"
	if q.Regex {
		mode = "-E"
	}
	// 按信息、按作者和哈希前缀三条只读查询并发执行，结果仍按固定顺序合并以保稳定排序。
	var (
		wg        sync.WaitGroup
		byMsg     []Commit
		errMsg    error
		byAuthor  []Commit
		errAuthor error
		byHash    []Commit
	)
	if len(q.Authors) == 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			byAuthor, errAuthor = logRun(ctx, root, q, "", slices.Concat(limit, filter, []string{"-i", mode, "--author=" + q.Search})...)
		}()
	}
	if !q.Regex && isHashPrefix(q.Search) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if out, err := RunCtx(ctx, root, "rev-parse", "-q", "--verify", "--end-of-options", q.Search+"^{commit}"); err == nil {
				h := strings.TrimSpace(string(out))
				// --no-walk：只看这一个提交，别的条件照样筛它（slices.Concat 防并发改写 filter 底层数组）
				if one, err := logRun(ctx, root, LogQuery{Path: q.Path, Paths: q.Paths}, h, slices.Concat(filter, []string{"--no-walk"})...); err == nil && len(one) == 1 {
					byHash = one
				}
			}
		}()
	}
	byMsg, errMsg = logRun(ctx, root, q, "", slices.Concat(limit, filter, []string{"-i", mode, "--grep=" + q.Search})...)
	wg.Wait()
	if errMsg != nil {
		return nil, errMsg
	}
	if errAuthor != nil {
		return nil, errAuthor
	}
	all := byMsg
	if len(byAuthor) > 0 {
		all = append(all, byAuthor...)
	}
	if len(byHash) > 0 {
		all = append(all, byHash...)
	}
	slices.SortStableFunc(all, func(a, b Commit) int { return b.Date.Compare(a.Date) })
	seen := make(map[string]bool, len(all))
	all = slices.DeleteFunc(all, func(c Commit) bool {
		dup := seen[c.Hash]
		seen[c.Hash] = true
		return dup
	})
	if skip >= len(all) {
		return nil, nil
	}
	return all[skip:min(len(all), skip+n)], nil
}

// Matches 是提交信息、作者名或邮箱里有 s（不分大小写），或哈希以 s 开头：和 Log 的 Search 一样。
func (c Commit) Matches(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(strings.ToLower(c.Subject), s) || strings.Contains(strings.ToLower(c.Body), s) ||
		strings.Contains(strings.ToLower(c.Author), s) || strings.Contains(strings.ToLower(c.Email), s) ||
		isHashPrefix(s) && strings.HasPrefix(c.Hash, s)
}

// isHashPrefix 是 s 看着像提交哈希的开头（4 到 40 位十六进制）。
func isHashPrefix(s string) bool {
	return len(s) >= 4 && len(s) <= 40 && !strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F')
	})
}

// LogStream 流式读首页历史：在单条 `git log -z` 场景下，读到第 firstBatch 条提交时先经 onFirst 交出首批副本，
// 再继续读完并返回完整切片；分页、搜索或本地筛选场景直接委托给 Log。
func LogStream(ctx context.Context, root string, skip, count int, q LogQuery, firstBatch int, onFirst func([]Commit)) ([]Commit, error) {
	if firstBatch <= 0 || onFirst == nil || count <= firstBatch || skip > 0 ||
		q.Search != "" || (q.Follow && q.Path != "" && q.Narrowed()) {
		return Log(ctx, root, skip, count, q)
	}
	filter := q.filterArgs()
	extra := append(filter, "--date-order", "--skip="+strconv.Itoa(skip), "-n", strconv.Itoa(count))
	args := logArgs(q, "", logFormat, extra...)
	sw := &logStreamWriter{
		parser:     newLogParser(count),
		firstBatch: firstBatch,
		onFirst:    onFirst,
	}
	if err := runTo(ctx, root, sw, args...); err != nil {
		if isEmptyLogErr(err) {
			return nil, nil
		}
		return nil, err
	}
	sw.flush()
	if len(sw.parser.cs) == 0 {
		return nil, nil
	}
	return sw.parser.cs, nil
}

type logStreamWriter struct {
	parser     logParser
	cur        []byte
	firstBatch int
	sentFirst  bool
	onFirst    func([]Commit)
}

func (w *logStreamWriter) push(rec []byte) {
	if len(rec) == 0 {
		return
	}
	w.parser.parseRecord(rec)
	if !w.sentFirst && len(w.parser.cs) == w.firstBatch {
		w.sentFirst = true
		w.onFirst(slices.Clone(w.parser.cs))
	}
}

func (w *logStreamWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, 0)
		if i < 0 {
			w.cur = append(w.cur, p...)
			return n, nil
		}
		if len(w.cur) > 0 {
			w.cur = append(w.cur, p[:i]...)
			w.push(w.cur)
			w.cur = w.cur[:0]
		} else {
			w.push(p[:i])
		}
		p = p[i+1:]
	}
	return n, nil
}

func (w *logStreamWriter) flush() {
	if len(w.cur) > 0 {
		w.push(w.cur)
		w.cur = w.cur[:0]
	}
}

// logRun 跑一次 git log 并解析：从 rev 往前读，rev 空时按 q 从 HEAD 或所有分支读；extra 是别的参数。
func logRun(ctx context.Context, root string, q LogQuery, rev string, extra ...string) ([]Commit, error) {
	out, err := logOut(ctx, root, q, rev, logFormat, extra...)
	if err != nil || out == nil {
		return nil, err
	}
	return parseLog(out), nil
}

func logArgs(q LogQuery, rev, format string, extra ...string) []string {
	args := append([]string{"log", "-z", format}, extra...)
	if q.Follow && q.Path != "" {
		args = append(args, "--follow")
	}
	switch {
	case rev != "":
		args = append(args, "--end-of-options", rev)
	case q.Rev != "":
		args = append(args, "--end-of-options", q.Rev)
	case q.All:
		args = append(args, "--branches", "--remotes", "--tags", "HEAD")
	default:
		args = append(args, "HEAD")
	}
	args = append(args, "--")
	if q.Path != "" {
		args = append(args, q.Path)
	} else {
		args = append(args, q.Paths...)
	}
	return args
}

func isEmptyLogErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "does not have any commits") ||
		strings.Contains(msg, "bad revision 'HEAD'") ||
		strings.Contains(msg, "unknown revision")
}

// logOut 是 logRun 跑的那条 git log 的输出（字段按 format）；仓库还没有提交时是 nil。
func logOut(ctx context.Context, root string, q LogQuery, rev, format string, extra ...string) ([]byte, error) {
	out, err := RunCtx(ctx, root, logArgs(q, rev, format, extra...)...)
	if err != nil {
		if isEmptyLogErr(err) {
			return nil, nil
		}
		return nil, err
	}
	return out, nil
}

// commitTimes 是 q 那段历史（同 logRun 读的，最多 n 条）里每个提交的提交者时间（%ct），按哈希查。
func commitTimes(ctx context.Context, root string, q LogQuery, n int) (map[string]time.Time, error) {
	out, err := logOut(ctx, root, q, "", "--format=%H %ct", "-n", strconv.Itoa(n))
	if err != nil {
		return nil, err
	}
	ts := map[string]time.Time{}
	for rec := range bytes.SplitSeq(out, []byte{0}) {
		h, sec, ok := bytes.Cut(bytes.TrimSpace(rec), []byte{' '})
		if !ok {
			continue
		}
		if v, err := strconv.ParseInt(string(sec), 10, 64); err == nil {
			ts[string(h)] = time.Unix(v, 0)
		}
	}
	return ts, nil
}

var (
	suffixSlashHEAD = []byte("/HEAD")
	prefixHEADArrow = []byte("HEAD -> ")
	bytesHEAD       = []byte("HEAD")
	sepCommaSpace   = []byte(", ")
)

// logParser 保存单次 git log -z 解析过程的缓冲与字符串驻留表，供 parseLog 与 LogStream 共用。
type logParser struct {
	cs        []Commit
	parentBuf []string
	authors   map[string]string
	emails    map[string]string
	strs      strArena
}

func newLogParser(capHint int) logParser {
	return logParser{
		cs:        make([]Commit, 0, capHint),
		parentBuf: make([]string, 0, capHint+capHint/4),
		authors:   make(map[string]string, 16),
		emails:    make(map[string]string, 16),
	}
}

func (p *logParser) parseRecord(rec []byte) {
	if len(rec) == 0 {
		return
	}
	f0, r, ok0 := cutByte(rec, 0x1f) // %H
	f1, r, ok1 := cutByte(r, 0x1f)   // %h
	f2, r, ok2 := cutByte(r, 0x1f)   // %P
	f3, r, ok3 := cutByte(r, 0x1f)   // %an
	f4, r, ok4 := cutByte(r, 0x1f)   // %ae
	f5, r, ok5 := cutByte(r, 0x1f)   // %at
	f6, r, ok6 := cutByte(r, 0x1f)   // %D
	f7, f8, ok7 := cutByte(r, 0x1f)  // %s, %b（保留正文中自带的 \x1f）
	if !(ok0 && ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7) || len(f0) == 0 {
		return
	}
	// git log 按子在前、父在后输出：85%+ 的提交哈希就是前一条或前两条提交的父哈希，直接复用免分配
	hash := ""
	for back := 1; back <= 2 && back <= len(p.cs) && hash == ""; back++ {
		for _, par := range p.cs[len(p.cs)-back].Parents {
			if string(f0) == par {
				hash = par
				break
			}
		}
	}
	if hash == "" {
		hash = p.strs.copy(f0)
	}
	var short string
	if bytes.HasPrefix(f0, f1) {
		short = hash[:len(f1)]
	} else {
		short = p.strs.copy(f1)
	}
	var body string
	if bb := bytes.TrimSpace(f8); len(bb) > 0 {
		body = p.strs.copy(bb)
	}
	c := Commit{
		Hash:    hash,
		Short:   short,
		Author:  p.strs.intern(p.authors, f3),
		Email:   p.strs.intern(p.emails, f4),
		Date:    parseUnixOrRFC3339(f5),
		Subject: p.strs.copy(f7),
		Body:    body,
	}
	if body != "" {
		c.Agent = AgentOf(body)
	}
	if len(f2) > 0 {
		p.parentBuf, c.Parents = appendParentsBytes(&p.strs, p.parentBuf, f2)
	}
	if len(f6) > 0 {
		c.Refs = parseRefsField(&p.strs, f6)
	}
	p.cs = append(p.cs, c)
}

// parseLog 在 []byte 上流式解析 git log -z 的输出：预分配切片、批量分配父切片、复用相邻提交哈希、驻留作者/邮箱、跳过空 Refs。
func parseLog(out []byte) []Commit {
	if len(out) == 0 {
		return nil
	}
	n := bytes.Count(out, []byte{0})
	if n == 0 {
		n = 1
	}
	p := newLogParser(n)
	rem := out
	for len(rem) > 0 {
		var rec []byte
		rec, rem, _ = nextNul(rem)
		p.parseRecord(rec)
	}
	return p.cs
}

// appendParentsBytes 把 %P 里的空格分隔父哈希追加到共用缓冲 buf，返回带容量封顶的切片，消除每条提交单独分配 []string。
func appendParentsBytes(strs *strArena, buf []string, b []byte) ([]string, []string) {
	start := len(buf)
	if bytes.IndexByte(b, ' ') < 0 {
		buf = append(buf, strs.copy(b))
		end := len(buf)
		return buf, buf[start:end:end]
	}
	for len(b) > 0 {
		p, rest, ok := cutByte(b, ' ')
		if len(p) > 0 {
			buf = append(buf, strs.copy(p))
		}
		if !ok {
			break
		}
		b = rest
	}
	end := len(buf)
	if end == start {
		return buf, nil
	}
	return buf, buf[start:end:end]
}

// parseRefsField 解析 %D 里的 ", " 分隔引用，过滤 origin/HEAD 与裸 HEAD，把 HEAD -> x 放到最前。
func parseRefsField(strs *strArena, b []byte) []string {
	var refs []string
	for len(b) > 0 {
		var ref []byte
		if i := bytes.Index(b, sepCommaSpace); i >= 0 {
			ref, b = b[:i], b[i+2:]
		} else {
			ref, b = b, nil
		}
		ref = bytes.TrimSpace(ref)
		if len(ref) == 0 || bytes.HasSuffix(ref, suffixSlashHEAD) || bytes.Equal(ref, bytesHEAD) {
			continue
		}
		if bytes.HasPrefix(ref, prefixHEADArrow) {
			name := strs.copy(ref[len(prefixHEADArrow):])
			if len(refs) == 0 {
				refs = append(refs, name)
			} else {
				refs = append(refs, "")
				copy(refs[1:], refs)
				refs[0] = name
			}
			continue
		}
		refs = append(refs, strs.copy(ref))
	}
	return refs
}

// CommitFiles 列出一次提交改了哪些文件（合并提交按第一个父提交比）。
func CommitFiles(ctx context.Context, root string, c Commit) ([]Change, error) {
	parent := ""
	if len(c.Parents) > 0 {
		parent = c.Parents[0]
	}
	return diffTreeFiles(ctx, root, parent, c.Hash)
}

// DiffFiles 列出提交 from → to 改了哪些文件（只读），给"比较两个提交"用：Commit 是 to、Parent 是 from，Range 为真。
func DiffFiles(ctx context.Context, root, from, to string) ([]Change, error) {
	fs, err := diffTreeFiles(ctx, root, from, to)
	for i := range fs {
		fs[i].Range = true
	}
	return fs, err
}

// StashFiles 列出一条贮藏改了哪些文件（只读）：和它的第一个父提交（贮藏时的 HEAD）比；
// 有第三个父提交（stash -u / -a 存下的未跟踪文件，是个没有父提交的提交）时，那些文件当新加的接在后面，
// Commit 是那个提交。
func StashFiles(ctx context.Context, root string, s Stash) ([]Change, error) {
	out, err := RunCtx(ctx, root, "log", "-1", "--format=%P", "--end-of-options", s.Hash, "--")
	if err != nil {
		return nil, err
	}
	ps := strings.Fields(string(out))
	if len(ps) == 0 {
		return nil, fmt.Errorf(i18n.T("%s 没有父提交"), s.Ref)
	}
	files, err := diffTreeFiles(ctx, root, ps[0], s.Hash)
	if err != nil {
		return nil, err
	}
	if len(ps) > 2 {
		untracked, err := diffTreeFiles(ctx, root, "", ps[2])
		if err != nil {
			return nil, err
		}
		files = append(files, untracked...)
	}
	return files, nil
}

// diffTreeFiles 列出 from → to 改了哪些文件（只读），from 空是和空树比（--root）；
// 一次 diff-tree -r -z -M --raw --numstat 同时拿到状态和行数，避免重命名检测 -M 跑两遍。
func diffTreeFiles(ctx context.Context, root, from, to string) ([]Change, error) {
	args := []string{"diff-tree", "-r", "-z", "-M", "--no-commit-id", "--raw", "--numstat"}
	if from == "" {
		args = append(args, "--root", "--end-of-options", to, "--")
	} else {
		args = append(args, "--end-of-options", from, to, "--")
	}
	out, err := RunCtx(ctx, root, args...)
	if err != nil {
		return nil, err
	}
	return parseDiffTree(out, from, to), nil
}

// parseDiffTree 解析 diff-tree -r -z -M --no-commit-id --raw --numstat 的原始字节输出。
func parseDiffTree(out []byte, from, to string) []Change {
	if len(out) == 0 {
		return nil
	}
	var files []Change
	if est := bytes.Count(out, []byte{0}) / 3; est > 0 {
		files = make([]Change, 0, est)
	}
	var strs strArena
	rem := out
	// --raw 段在前：每项头以 ':' 开头（":oldmode newmode oldhash newhash STATUS"），后跟路径（R/C 跟旧、新两路径）
	for len(rem) > 0 && rem[0] == ':' {
		var hdr []byte
		hdr, rem, _ = nextNul(rem)
		sp := bytes.LastIndexByte(hdr, ' ')
		if sp < 0 || sp+1 >= len(hdr) || len(rem) == 0 {
			continue
		}
		code := hdr[sp+1]
		var pathB []byte
		pathB, rem, _ = nextNul(rem)
		ch := Change{Kind: InCommit, Code: code, Path: strs.copy(pathB), Commit: to, Parent: from}
		if (code == 'R' || code == 'C') && len(rem) > 0 {
			var newPathB []byte
			newPathB, rem, _ = nextNul(rem)
			ch.Orig, ch.Path = ch.Path, strs.copy(newPathB)
		}
		files = append(files, ch)
	}
	// --numstat 段紧跟在后
	addNumstatBytes(files, rem)
	return files
}

// addNumstatBytes 流式把 diff-tree --numstat -z 的记录按路径填进 files。-z 下一条是 "加\t删\t路径\0"；
// 重命名 / 复制时路径那格是空的，后面跟 "旧\0新\0"；二进制的两个数都是 "-"。
// git 保证 --raw 与 --numstat 同顺序：用顺序游标零分配匹配，仅在乱序时按需建 map。
func addNumstatBytes(files []Change, rem []byte) {
	if len(files) == 0 || len(rem) == 0 {
		return
	}
	idx := 0
	var at map[string]int
	for len(rem) > 0 {
		var rec []byte
		rec, rem, _ = nextNul(rem)
		addB, rest, ok1 := cutByte(rec, '\t')
		if !ok1 {
			continue
		}
		delB, pathB, ok2 := cutByte(rest, '\t')
		if !ok2 {
			continue
		}
		if len(pathB) == 0 {
			if len(rem) == 0 {
				continue
			}
			_, rem, _ = nextNul(rem) // 旧路径
			if len(rem) == 0 {
				continue
			}
			pathB, rem, _ = nextNul(rem) // 新路径
		}
		j := -1
		if idx < len(files) && string(pathB) == files[idx].Path {
			j = idx
			idx++
		} else {
			if at == nil {
				at = make(map[string]int, len(files))
				for i, f := range files {
					at[f.Path] = i
				}
			}
			var ok bool
			if j, ok = at[string(pathB)]; !ok {
				continue
			}
			idx = j + 1
		}
		if len(addB) == 1 && addB[0] == '-' && len(delB) == 1 && delB[0] == '-' {
			files[j].Binary = true
			continue
		}
		files[j].Add, _ = parseIntBytes(addB)
		files[j].Del, _ = parseIntBytes(delB)
	}
}

// Ago 是中文的相对时间，如 "3 天前"。
func Ago(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return i18n.T("刚刚")
	case d < time.Hour:
		return i18n.Tn("%d 分钟前", int(d.Minutes()))
	case d < 24*time.Hour:
		return i18n.Tn("%d 小时前", int(d.Hours()))
	case d < 30*24*time.Hour:
		return i18n.Tn("%d 天前", int(d.Hours()/24))
	case d < 365*24*time.Hour:
		return i18n.Tn("%d 个月前", int(d.Hours()/24/30))
	default:
		return i18n.Tn("%d 年前", int(d.Hours()/24/365))
	}
}

// AgoAt 是具体的时间再加多久前："2026-12-07 14:03（3 小时前）"（本地时区）；零值为空。
func AgoAt(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04") + i18n.Paren(Ago(t))
}

// Short 是提交哈希的前 7 位。
func Short(hash string) string { return hash[:min(7, len(hash))] }

// Blob 是某个版本里一个文件的内容（只读）：rev 为 "HEAD"、提交哈希，或 "" 表示索引。
// 没有这个文件时为 nil，空文件为非 nil 的空切片。
func Blob(root, rev, rel string) []byte {
	out, err := readBlobBatch(context.Background(), root, rev+":"+rel, 0)
	if err != nil {
		return nil
	}
	if out == nil {
		out = []byte{}
	}
	return out
}

// LsFiles 列出已跟踪的和未被忽略的未跟踪文件（只读），去掉工作区里已经删掉的。
func LsFiles(ctx context.Context, root string) ([]string, error) {
	l, err := lsFiles(ctx, root, false)
	return l.Paths, err
}

// Listing 是 LsFilesModes 列的：Paths 同 LsFiles；Links 是其中索引里是符号链接的（mode 120000），
// Others 是其中未跟踪的（git 不记它们是什么，要知道是不是链接得自己看磁盘）。Nested 是未跟踪的嵌套仓库
// （ls-files 把它列成 "名字/"，不往里列；不在 Paths 里，路径后面不带 /）。
type Listing struct{ Paths, Links, Others, Nested []string }

// LsFilesModes 同 LsFiles，另外分出符号链接和未跟踪的（文件树给链接画标识用）；还是一个 ls-files 进程，
// 加了 -s：跟踪的那项前面是"mode 对象 阶段\t"，未跟踪的只有路径。
func LsFilesModes(ctx context.Context, root string) (Listing, error) { return lsFiles(ctx, root, true) }

var modeSymlink = []byte("120000")

// lsFiles 用单条 `git ls-files -z --cached --others --deleted --exclude-standard -t [-s]`
// 合并原本两次串行 ls-files：'?' 是未跟踪，'R' 是工作区已删，其余标签为已跟踪。
func lsFiles(ctx context.Context, root string, modes bool) (Listing, error) {
	args := []string{"ls-files", "-z", "--cached", "--others", "--deleted", "--exclude-standard", "-t"}
	if modes {
		args = append(args, "-s")
	}
	out, err := RunCtx(ctx, root, args...)
	if err != nil {
		return Listing{}, err
	}
	est := bytes.Count(out, []byte{0})
	l := Listing{Paths: make([]string, 0, est)}
	seen := make(map[string]bool, max(est, 64))
	var gone map[string]bool
	rem := out
	for len(rem) > 0 {
		var rec []byte
		rec, rem, _ = nextNul(rem)
		if len(rec) < 3 || rec[1] != ' ' {
			continue
		}
		tag, rest := rec[0], rec[2:]
		if tag == 'R' { // 工作区已删除的已跟踪文件
			if modes {
				if _, path, ok := stageEntry(rest); ok {
					rest = path
				}
			}
			if len(rest) > 0 {
				if gone == nil {
					gone = map[string]bool{}
				}
				gone[string(rest)] = true
			}
			continue
		}
		tracked := tag != '?'
		link := false
		if tracked && modes {
			if mode, path, ok := stageEntry(rest); ok {
				link, rest = bytes.Equal(mode, modeSymlink), path
			}
		}
		if len(rest) == 0 || (gone != nil && gone[string(rest)]) || seen[string(rest)] {
			continue
		}
		s := string(rest) // 只拷路径那段：前面的标签、mode 和对象名不留在内存里
		seen[s] = true
		if !tracked && s[len(s)-1] == '/' { // 未跟踪的嵌套仓库：不是文件，打不开
			l.Nested = append(l.Nested, s[:len(s)-1])
			continue
		}
		l.Paths = append(l.Paths, s)
		switch {
		case link:
			l.Links = append(l.Links, s)
		case modes && !tracked:
			l.Others = append(l.Others, s)
		}
	}
	if len(gone) > 0 {
		l.Paths = slices.DeleteFunc(l.Paths, func(p string) bool { return gone[p] })
		l.Links = slices.DeleteFunc(l.Links, func(p string) bool { return gone[p] })
		l.Others = slices.DeleteFunc(l.Others, func(p string) bool { return gone[p] })
	}
	return l, nil
}

// stageEntry 拆开 ls-files -s 的一项"100644 对象名 0\t路径"；不是这个样子的（--others 列的未跟踪文件）ok 为假。
func stageEntry(p []byte) (mode, path []byte, ok bool) {
	tab := bytes.IndexByte(p, '\t')
	if tab < 10 || p[6] != ' ' || p[tab-2] != ' ' || p[tab-1] < '0' || p[tab-1] > '3' {
		return nil, nil, false
	}
	for _, c := range p[:6] {
		if c < '0' || c > '7' {
			return nil, nil, false
		}
	}
	return p[:6], p[tab+1:], true
}

// Listed 是 specs（仓库内的文件或目录，按字面）里 LsFiles 会列出来的文件：跟踪的、没被忽略的未跟踪的，
// 一个进程（增量刷新文件树时问新出现的文件和目录用）。未跟踪的嵌套仓库列成 "名字/"。
func Listed(ctx context.Context, root string, specs []string) ([]string, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	args := append([]string{"--literal-pathspecs", "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--"}, specs...)
	out, err := RunCtx(ctx, root, args...)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, bytes.Count(out, []byte{0}))
	rem := out
	for len(rem) > 0 {
		var p []byte
		p, rem, _ = nextNul(rem)
		if len(p) > 0 {
			paths = append(paths, string(p))
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

// CheckIgnore 是 paths（仓库内路径）里被 .gitignore 忽略的（它自己或上层目录被忽略都算；目录按磁盘上的认，
// build/ 那样的规则对得上），一个进程：git check-ignore --stdin -z --no-index（不看索引，子模块里的路径也不报错）。
// 一个都没被忽略时 git 退出码 1，不算出错。
func CheckIgnore(ctx context.Context, root string, paths []string) (map[string]bool, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	cmd := exec.CommandContext(ctx, "git", "-c", "core.quotePath=false", "check-ignore", "--stdin", "-z", "--no-index")
	cmd.Dir = root
	cmd.Env = append(environ(), "LC_ALL=C", "GIT_OPTIONAL_LOCKS=0")
	total := len(paths)
	for _, p := range paths {
		total += len(p)
	}
	var stdin bytes.Buffer
	stdin.Grow(total)
	for _, p := range paths {
		stdin.WriteString(p)
		stdin.WriteByte(0)
	}
	cmd.Stdin = &stdin
	shellrun.SetProcGroup(cmd, 0)
	out, err := cmd.Output()
	var ee *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return nil, ErrCanceled
	case errors.As(err, &ee) && ee.ExitCode() == 1:
		return nil, nil
	case err != nil:
		return nil, err
	}
	ig := make(map[string]bool, bytes.Count(out, []byte{0}))
	rem := out
	for len(rem) > 0 {
		var p []byte
		p, rem, _ = nextNul(rem)
		if len(p) > 0 {
			ig[string(p)] = true
		}
	}
	return ig, nil
}

// nulStream 按 NUL 字节流式消费 git 输出，超过 maxBytes 或 onItem 返回 false 时立刻取消子进程，避免缓冲整份大输出。
type nulStream struct {
	cur      []byte
	total    int
	maxBytes int
	over     bool
	cancel   context.CancelFunc
	onItem   func([]byte) bool
}

func (s *nulStream) Write(p []byte) (int, error) {
	if s.over {
		return 0, errTooLarge
	}
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, 0)
		if i < 0 {
			if s.total+len(p) > s.maxBytes {
				s.over = true
				s.cancel()
				return 0, errTooLarge
			}
			s.total += len(p)
			s.cur = append(s.cur, p...)
			return n, nil
		}
		if s.total+i+1 > s.maxBytes {
			s.over = true
			s.cancel()
			return 0, errTooLarge
		}
		s.total += i + 1
		var item []byte
		if len(s.cur) > 0 {
			s.cur = append(s.cur, p[:i]...)
			item = s.cur
		} else {
			item = p[:i]
		}
		if !s.onItem(item) {
			s.cur = s.cur[:0]
			s.over = true
			s.cancel()
			return 0, errTooLarge
		}
		s.cur = s.cur[:0]
		p = p[i+1:]
	}
	return n, nil
}

// runNulStream 流式跑一条 -z 输出的只读 git 命令，逐项交给 onItem（返回 false 时提前结束并令 capped 为真）。
func runNulStream(ctx context.Context, root string, maxBytes int, onItem func([]byte) bool, args ...string) (capped bool, err error) {
	subctx, cancel := context.WithCancel(ctx)
	defer cancel()
	st := &nulStream{maxBytes: maxBytes, cancel: cancel, onItem: onItem}
	err = runTo(subctx, root, st, args...)
	if ctx.Err() != nil {
		return false, ErrCanceled
	}
	if st.over {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if len(st.cur) > 0 && !onItem(st.cur) {
		return true, nil
	}
	return false, nil
}

// LsIgnored 是被 .gitignore 忽略的未跟踪文件（只读的 ls-files --others --ignored --exclude-standard --directory）：
// 整个被忽略的目录只列它自己，名字后面带 /（node_modules/ 不往里列）。最多 MaxIgnored 项。
func LsIgnored(ctx context.Context, root string) ([]string, error) {
	var paths []string
	_, err := runNulStream(ctx, root, maxLsBytes, func(p []byte) bool {
		if len(p) == 0 {
			return true
		}
		if len(paths) >= MaxIgnored {
			return false
		}
		paths = append(paths, string(p))
		return true
	}, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil {
		return nil, err
	}
	return paths, nil
}

// MaxIgnored 是 LsIgnored 最多列的项数（一个个列出来的被忽略文件太多时，再多的不显示）。
const MaxIgnored = 50000

// LsFilesIgnored 是被 .gitignore 忽略的未跟踪文件，一个个文件列出来（只读的 ls-files --others --ignored --exclude-standard，
// 不带 --directory：node_modules/ 也往里列；嵌套的仓库 git 只列 "名字/"，去掉）。搜索的"也搜被忽略的文件"用，
// 最多 MaxIgnoredFiles 个，truncated 为真时后面的没列。
func LsFilesIgnored(ctx context.Context, root string) (paths []string, truncated bool, err error) {
	capped, err := runNulStream(ctx, root, maxLsBytes, func(p []byte) bool {
		if len(p) == 0 || p[len(p)-1] == '/' {
			return true
		}
		if len(paths) >= MaxIgnoredFiles {
			return false
		}
		paths = append(paths, string(p))
		return true
	}, "ls-files", "-z", "--others", "--ignored", "--exclude-standard")
	if err != nil {
		return nil, false, err
	}
	return paths, capped, nil
}

// MaxIgnoredFiles 是 LsFilesIgnored 最多列的文件数（几个 node_modules 加起来能有几十万个文件）。
const MaxIgnoredFiles = 200000

// Toplevel 是 dir 所在 Git 仓库的根（只读的 rev-parse），不在仓库里时报错。
func Toplevel(dir string) (string, error) {
	out, err := Run(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf(i18n.T("%s 不是 Git 仓库（%s）"), dir, err)
	}
	return filepath.Clean(strings.TrimSpace(string(out))), nil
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

// fastGitDirs 对普通仓库（.git 是真实目录、非符号链接、含 HEAD 和 objects 目录且没有 commondir）
// 直接通过本地 stat 得到规范路径，0 子进程；链接工作树、子模块、符号链接和子目录返回 false 回退到 rev-parse。
func fastGitDirs(root string) (string, bool) {
	dotGit := filepath.Join(root, ".git")
	fi, err := os.Lstat(dotGit)
	if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return "", false
	}
	if _, err := os.Stat(filepath.Join(dotGit, "HEAD")); err != nil {
		return "", false
	}
	objFi, err := os.Stat(filepath.Join(dotGit, "objects"))
	if err != nil || !objFi.IsDir() {
		return "", false
	}
	if _, err := os.Lstat(filepath.Join(dotGit, "commondir")); !os.IsNotExist(err) {
		return "", false
	}
	if !filepath.IsAbs(dotGit) {
		abs, err := filepath.Abs(dotGit)
		if err != nil {
			return "", false
		}
		dotGit = abs
	}
	return RealPath(dotGit), true
}

// GitDirs 是仓库的 git 目录和公共目录（绝对路径，普通仓库走零子进程快路径，其余走只读 rev-parse）。
// 普通仓库两个都是 <根>/.git；链接的工作树（git worktree）的 git 目录在主仓库的 .git/worktrees/<名字> 下，
// 公共目录是主仓库的 .git。
func GitDirs(root string) (gitDir, commonDir string, err error) {
	return GitDirsCtx(context.Background(), root)
}

// GitDirsCtx 同 GitDirs，但支持通过 ctx 取消。
func GitDirsCtx(ctx context.Context, root string) (gitDir, commonDir string, err error) {
	if d, ok := fastGitDirs(root); ok {
		return d, d, nil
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

// Ignored 是 root 下被 git 忽略的目录（相对 root、斜杠分隔、不带结尾的 /），只列最上面那层（只读）。
func Ignored(root string) (map[string]bool, error) {
	return IgnoredCtx(context.Background(), root)
}

// IgnoredCtx 同 Ignored，但支持通过 ctx 取消（文件监听关闭时可立刻中止）。
func IgnoredCtx(ctx context.Context, root string) (map[string]bool, error) {
	dirs := map[string]bool{}
	_, err := runNulStream(ctx, root, maxLsBytes, func(p []byte) bool {
		// 先在 []byte 上看末尾 '/'，非目录的单个忽略文件零分配跳过
		if len(p) > 1 && p[len(p)-1] == '/' {
			if len(dirs) >= MaxIgnored {
				return false
			}
			dirs[string(p[:len(p)-1])] = true
		}
		return true
	}, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil {
		return nil, err
	}
	return dirs, nil
}
