package git

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是状态以外 Git 栏和历史要的几样，都是只读的：进行到一半的合并 / 变基、HEAD、还没推送的提交、
// 上一次提交的信息（amend 时填进提交框）、贮藏列表、远程仓库的网页。

// Ongoing 是仓库里进行到一半、停下来等用户的操作（看 git 目录里的记号文件）。
type Ongoing int

const (
	NoOp Ongoing = iota
	Merging
	Rebasing
	CherryPicking
	Reverting
)

var (
	ongoingNames   = [...]string{"", "合并", "变基", "拣选", "还原"}
	badgeLabels    = [...]string{"", "合并中", "变基中", "拣选中", "还原中"}
	abortLabels    = [...]string{"", "中止合并", "中止变基", "中止拣选", "中止还原"}
	continueLabels = [...]string{"", "继续合并", "继续变基", "继续拣选", "继续还原"}
)

// String 是操作的名字（"合并"）；没有为空。
func (o Ongoing) String() string { return i18n.T(ongoingNames[o]) }

// Badge 是仓库标题上的短标签（"合并中"）：英文是一个词（"merging"），比"merge in progress"省地方，仓库名不被挤成省略号。
func (o Ongoing) Badge() string { return i18n.T(badgeLabels[o]) }

// AbortLabel 是中止它的按钮名（"中止合并"）。
func (o Ongoing) AbortLabel() string { return i18n.T(abortLabels[o]) }

// AbortArgs 是中止它的 git 参数。
func (o Ongoing) AbortArgs() []string {
	return [...][]string{nil, {"merge", "--abort"}, {"rebase", "--abort"}, {"cherry-pick", "--abort"}, {"revert", "--abort"}}[o]
}

// ContinueLabel 是接着做下去的按钮名（"继续变基"）。
func (o Ongoing) ContinueLabel() string { return i18n.T(continueLabels[o]) }

// ContinueArgs 是接着做下去的 git 参数（冲突都标成已解决之后）。
func (o Ongoing) ContinueArgs() []string {
	return [...][]string{nil, {"merge", "--continue"}, {"rebase", "--continue"}, {"cherry-pick", "--continue"}, {"revert", "--continue"}}[o]
}

// SkipLabel 是跳过停在的这个提交的按钮名；合并没有这一说，为空。
func (o Ongoing) SkipLabel() string {
	if o.SkipArgs() == nil {
		return ""
	}
	return i18n.T("跳过这个提交")
}

// SkipArgs 是跳过停在的这个提交的 git 参数；合并没有（nil）。
func (o Ongoing) SkipArgs() []string {
	return [...][]string{nil, nil, {"rebase", "--skip"}, {"cherry-pick", "--skip"}, {"revert", "--skip"}}[o]
}

// Progress 是进行到一半的操作停在哪（Git 栏的横幅上写的）。读不到的项是零值。
type Progress struct {
	Step, Total int    // 变基：停在第几个、一共几个提交；合并、拣选 / 还原为 0
	Left        int    // 拣选 / 还原好几个提交时，停的这个后面还排着几个（sequencer/todo）
	Subject     string // 停在的那个提交的标题；合并是 MERGE_MSG 的第一行（"Merge branch 'feature'"）
	Head        string // 停在的那个提交（完整哈希）；合并是 MERGE_HEAD 的第一个
	Onto        string // 变基：变到哪（分支名，解不出是短哈希）
	Branch      string // 变基：正在变基的分支（head-name 去掉 refs/heads/）
}

// ReadProgress 读 op 停在哪：只读 git 目录里的文件，Subject 读不到时再跑一条 git log，变基时一条 name-rev。
// 读不了的都是零值，不报错。
func ReadProgress(ctx context.Context, root, gitDir string, op Ongoing) Progress {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(gitDir, filepath.FromSlash(name)))
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(b))
	}
	first := func(s string) string { line, _, _ := strings.Cut(s, "\n"); return strings.TrimSpace(line) }
	num := func(name string) int { n, _ := strconv.Atoi(read(name)); return n }
	var p Progress
	switch op {
	case Rebasing:
		// rebase-merge 是现在默认的；rebase-apply 是 git rebase --apply / 老 git 的
		dir, step, total, stopped, msg := "rebase-merge/", "msgnum", "end", "stopped-sha", "message"
		if _, err := os.Stat(filepath.Join(gitDir, "rebase-merge")); err != nil {
			dir, step, total, stopped, msg = "rebase-apply/", "next", "last", "original-commit", "msg-clean"
		}
		p.Step, p.Total = num(dir+step), num(dir+total)
		p.Branch = strings.TrimPrefix(read(dir+"head-name"), "refs/heads/")
		if p.Head = first(read(dir + stopped)); p.Head == "" {
			p.Head = first(read("REBASE_HEAD"))
		}
		p.Subject = first(read(dir + msg))
		if onto := read(dir + "onto"); onto != "" {
			p.Onto = refName(ctx, root, onto)
		}
	case Merging:
		p.Head, p.Subject = first(read("MERGE_HEAD")), first(read("MERGE_MSG"))
	case CherryPicking, Reverting:
		head := "CHERRY_PICK_HEAD"
		if op == Reverting {
			head = "REVERT_HEAD"
		}
		p.Head, p.Subject = first(read(head)), first(read("MERGE_MSG"))
		p.Left = seqLeft(read("sequencer/todo"), p.Head)
	}
	if p.Subject == "" && p.Head != "" {
		if out, err := RunCtx(ctx, root, "log", "-1", "--format=%s", "--end-of-options", p.Head, "--"); err == nil {
			p.Subject = strings.TrimSpace(string(out))
		}
	}
	return p
}

// refName 是提交 hash 的本地分支名（git name-rev，可能带 ~n），解不出就短哈希。
func refName(ctx context.Context, root, hash string) string {
	out, err := RunCtx(ctx, root, "name-rev", "--name-only", "--no-undefined", "--refs=refs/heads/*", "--end-of-options", hash)
	if name := strings.TrimSpace(string(out)); err == nil && name != "" {
		return name
	}
	return Short(hash)
}

// seqLeft 是拣选 / 还原好几个提交时停的这个后面还排着几个：git 2.54 的 sequencer/todo 里第一行就是停在的这个
// （没有 done），只数 pick / revert 行。
func seqLeft(todo, head string) int {
	left, firstLine := 0, true
	for _, line := range strings.Split(todo, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != "pick" && f[0] != "revert" {
			continue
		}
		if firstLine && head != "" && strings.HasPrefix(head, f[1]) {
			firstLine = false
			continue
		}
		firstLine = false
		left++
	}
	return left
}

// MaxUnpushed 是最多列出多少个没推送的提交（历史里打标记、判断 HEAD 推没推过用，够了）。
const MaxUnpushed = 200

// MaxStashes 是 Git 栏里最多列出多少条贮藏。
const MaxStashes = 50

// Stash 是一条贮藏。
type Stash struct {
	Ref     string // stash@{0}：应用 / 弹出 / 丢弃时用
	Hash    string // 贮藏的提交：丢弃前核对 Ref 还指着它
	Message string // "WIP on main: 1a2b3c4 上一次的提交" / "On main: 贮藏时写的说明"
	Date    time.Time
}

// Extra 是一个仓库状态以外的几样。
type Extra struct {
	Ongoing   Ongoing
	Progress  Progress        // Ongoing 停在哪；没有进行中的为零值
	Head      string          // HEAD 的哈希；还没有提交时为空
	HeadRoot  bool            // HEAD 没有父提交（仓库的第一个提交）：撤销上次提交灰着
	HasRemote bool            // 有至少一个远程分支（没有时不标"未推送"：哪个提交都没推送过，标了全是）
	Unpushed  map[string]bool // HEAD 上还没在任何远程分支里的提交（按 --date-order 最新的 MaxUnpushed 个）
	// UnpushedCut 是没推送的不止 MaxUnpushed 个，Unpushed 只列了最新的那些：不在里面的不一定推送过。
	// 当前分支的历史读得比它多时，历史模块按读到的条数另列一份（UnpushedN），见 HistMod.Unpushed。
	UnpushedCut bool
	Stashes     []Stash     // 贮藏，最新的在前（最多 MaxStashes 条）
	Remotes     []Remote    // 远程，按名字排（git remote -v）
	Web         Web         // origin（没有就第一个远程）在 GitHub / GitLab 上的网页；不认识的主机为零值
	GitDir      string      // 这个工作树的 git 目录（绝对路径）
	CommonDir   string      // 公共 git 目录：普通仓库和 GitDir 一样，链接的工作树是主仓库的 .git
	Linked      bool        // 这个仓库是 git worktree add 出来的链接工作树（GitDir 在主仓库的 .git/worktrees 下）
	Subs        []Submodule // 子模块（.gitmodules 里登记的，最多 MaxSubmodules 个）；没有为 nil
}

// HeadPushed 是 HEAD 已经在某个远程分支里了（这时 amend 会改掉别人可能已经拿到的提交）。
func (x Extra) HeadPushed() bool { return x.Head != "" && x.Pushed(x.Head) }

// Pushed 是这个提交在某个远程分支里（网页上看得到）。只核对 HEAD 往前的那些，别的分支上的当推送过。
// UnpushedCut 时比 Unpushed 列的更老的那些也当推送过：要准的话用 HistMod.Pushed（当前分支读到的历史都核对过）。
// HEAD 总是准的：rev-list 第一个列的就是它。
func (x Extra) Pushed(hash string) bool { return x.HasRemote && !x.Unpushed[hash] }

// ReadHead 读 HEAD 的完整哈希和它是否为根提交（没有父提交）；空仓库返回 ("", false)。
func ReadHead(ctx context.Context, root string) (head string, rootCommit bool) {
	out, err := RunCtx(ctx, root, "rev-list", "-n", "1", "--parents", "HEAD", "--")
	if err != nil {
		return "", false
	}
	b := bytes.TrimSpace(out)
	if len(b) == 0 {
		return "", false
	}
	h, rest, hasSpace := cutByte(b, ' ')
	return string(h), !hasSpace || len(bytes.TrimSpace(rest)) == 0
}

// ReadExtra 读仓库的 Extra（for-each-ref、rev-list、stash list、remote -v、submodule status，都只读）。
// 普通仓库通过 fastGitDirs 零子进程拿到 git 目录；需要 rev-parse 回退（如链接工作树）时与其余只读查询并发执行。
func ReadExtra(ctx context.Context, root string) (Extra, error) {
	var (
		x           Extra
		wg          sync.WaitGroup
		gitDir      string
		commonDir   string
		dirsErr     error
		ongoing     Ongoing
		progress    Progress
		head        string
		headRoot    bool
		hasRemote   bool
		stashes     []Stash
		remotes     []Remote
		subs        []Submodule
		unpushed    map[string]bool
		unpushedCut bool
		unpushedErr error
	)
	if d, ok := fastGitDirs(root); ok {
		gitDir, commonDir = d, d
		ongoing = ReadOngoing(gitDir)
		if ongoing != NoOp {
			wg.Add(1)
			go func() {
				defer wg.Done()
				progress = ReadProgress(ctx, root, gitDir, ongoing)
			}()
		}
	} else {
		wg.Add(1)
		go func() {
			defer wg.Done()
			gitDir, commonDir, dirsErr = GitDirsCtx(ctx, root)
			if dirsErr == nil {
				ongoing = ReadOngoing(gitDir)
				if ongoing != NoOp {
					progress = ReadProgress(ctx, root, gitDir, ongoing)
				}
			}
		}()
	}
	wg.Add(5)
	go func() {
		defer wg.Done()
		head, headRoot = ReadHead(ctx, root)
	}()
	go func() {
		defer wg.Done()
		if out, err := RunCtx(ctx, root, "for-each-ref", "--count=1", "--format=%(refname)", "refs/remotes"); err == nil {
			hasRemote = len(bytes.TrimSpace(out)) > 0
		}
	}()
	go func() {
		defer wg.Done()
		stashes = readStashes(ctx, root)
	}()
	go func() {
		defer wg.Done()
		remotes = ReadRemotes(ctx, root)
	}()
	go func() {
		defer wg.Done()
		unpushed, unpushedCut, unpushedErr = UnpushedN(ctx, root, MaxUnpushed)
	}()
	if _, err := os.Stat(filepath.Join(root, ".gitmodules")); err == nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			subs, _ = ReadSubmodules(ctx, root)
		}()
	}
	wg.Wait()
	if dirsErr != nil {
		return x, dirsErr
	}

	x.GitDir, x.CommonDir = gitDir, commonDir
	x.Linked = !SamePath(gitDir, commonDir)
	x.Ongoing, x.Progress = ongoing, progress
	x.Head, x.HeadRoot = head, headRoot
	x.HasRemote = hasRemote
	x.Stashes = stashes
	x.Remotes = remotes
	x.Web = WebFromRemotes(remotes)
	x.Subs = subs
	if x.Head == "" || !x.HasRemote {
		return x, nil
	}
	x.Unpushed, x.UnpushedCut = unpushed, unpushedCut
	return x, unpushedErr
}

// RefreshResult 是 ReadRefresh 一次并发只读刷新拿回的全部仓库状态。
type RefreshResult struct {
	Status      Status
	Branches    []Branch
	Tags        []Tag
	Extra       Extra
	Worktrees   []Worktree           // 仅在 wantExtra 且有工作树时填充
	CommitTimes map[string]time.Time // Worktrees 里各 HEAD 的提交时间
	WorktreeErr error                // 读 Worktrees 失败时的错误
}

// ReadRefresh 并发执行仓库刷新所需的只读 git 命令，减少子进程数和串行等待：
//   - wantExtra 为假时只跑 ReadStatus（工作区文件变化路径）；
//   - wantExtra 为真且根目录存在 .git 时，第一波并发跑 ReadStatus、ReadRefs、ReadTags、ReadRemotes、
//     GitDirs/ReadOngoing/ReadProgress、ReadSubmodules（若有 .gitmodules）和 Worktrees（若有工作树）；
//   - 根目录不存在 .git（普通目录或仓库子目录）时先跑 ReadStatus，避免对普通文件夹多起子进程；
//   - 从 ReadRefs 直接提取当前分支 HEAD / HeadRoot / HasRemote / HasStash，第二波仅在需要时才起
//     ReadHead（分离 HEAD）、readStashes（存在 refs/stash）、UnpushedN（有远程且未与远程上游同步）。
//
// onStatus 若非空，在 ReadStatus 成功返回后立即回调（先于 ReadRefresh 返回）。
func ReadRefresh(ctx context.Context, root string, wantExtra bool, onStatus func(Status)) (RefreshResult, error) {
	if !wantExtra {
		st, err := ReadStatus(ctx, root)
		if err == nil && onStatus != nil {
			onStatus(st)
		}
		return RefreshResult{Status: st}, err
	}

	_, dotGitErr := os.Lstat(filepath.Join(root, ".git"))
	overlap := dotGitErr == nil

	var (
		st        Status
		statusErr error
	)
	if !overlap {
		st, statusErr = ReadStatus(ctx, root)
		if statusErr != nil {
			return RefreshResult{Status: st}, statusErr
		}
		if onStatus != nil {
			onStatus(st)
		}
	}

	metaCtx, metaCancel := context.WithCancel(ctx)
	defer metaCancel()

	var (
		wgCore      sync.WaitGroup // ReadStatus（overlap 时）+ ReadRefs
		wgRest      sync.WaitGroup // 其余元数据命令
		refs        RefsResult
		tags        []Tag
		remotes     []Remote
		subs        []Submodule
		gitDir      string
		commonDir   string
		dirsErr     error
		ongoing     Ongoing
		progress    Progress
		wts         []Worktree
		wtTimes     map[string]time.Time
		wtErr       error
		head        string
		headRoot    bool
		stashes     []Stash
		unpushed    map[string]bool
		unpushedCut bool
	)

	readWts := func() {
		all, err := Worktrees(metaCtx, root)
		if err != nil {
			wtErr = err
			return
		}
		wts = all
		heads := make([]string, 0, len(all))
		for _, w := range all {
			if w.Head != "" && w.Head != ZeroHash && !slices.Contains(heads, w.Head) {
				heads = append(heads, w.Head)
			}
		}
		if len(heads) > 0 {
			wtTimes = CommitTimes(metaCtx, root, heads)
		}
	}

	if overlap {
		wgCore.Add(1)
		go func() {
			defer wgCore.Done()
			st, statusErr = ReadStatus(ctx, root)
			if statusErr != nil {
				metaCancel()
				return
			}
			if onStatus != nil {
				onStatus(st)
			}
		}()
	}

	wgCore.Add(1)
	go func() {
		defer wgCore.Done()
		refs, _ = ReadRefs(metaCtx, root)
	}()

	wgRest.Add(2)
	go func() {
		defer wgRest.Done()
		tags, _ = ReadTags(metaCtx, root)
	}()
	go func() {
		defer wgRest.Done()
		remotes = ReadRemotes(metaCtx, root)
	}()

	if _, err := os.Stat(filepath.Join(root, ".gitmodules")); err == nil {
		wgRest.Add(1)
		go func() {
			defer wgRest.Done()
			subs, _ = ReadSubmodules(metaCtx, root)
		}()
	}

	if d, ok := fastGitDirs(root); ok {
		gitDir, commonDir = d, d
		ongoing = ReadOngoing(gitDir)
		if ongoing != NoOp {
			wgRest.Add(1)
			go func() {
				defer wgRest.Done()
				progress = ReadProgress(metaCtx, root, gitDir, ongoing)
			}()
		}
		if _, err := os.Stat(filepath.Join(commonDir, "worktrees")); err == nil {
			wgRest.Add(1)
			go func() {
				defer wgRest.Done()
				readWts()
			}()
		}
	} else {
		wgRest.Add(1)
		go func() {
			defer wgRest.Done()
			gitDir, commonDir, dirsErr = GitDirsCtx(metaCtx, root)
			if dirsErr != nil {
				return
			}
			ongoing = ReadOngoing(gitDir)
			linked := !SamePath(gitDir, commonDir)
			needWts := linked
			if !needWts {
				_, err := os.Stat(filepath.Join(commonDir, "worktrees"))
				needWts = err == nil
			}
			if ongoing != NoOp && needWts {
				var subWg sync.WaitGroup
				subWg.Add(1)
				go func() {
					defer subWg.Done()
					progress = ReadProgress(metaCtx, root, gitDir, ongoing)
				}()
				readWts()
				subWg.Wait()
			} else {
				if ongoing != NoOp {
					progress = ReadProgress(metaCtx, root, gitDir, ongoing)
				}
				if needWts {
					readWts()
				}
			}
		}()
	}

	wgCore.Wait()
	if statusErr != nil {
		metaCancel()
		wgRest.Wait()
		return RefreshResult{Status: st}, statusErr
	}

	// 第二波：依赖 ReadStatus + ReadRefs 的按需查询
	if refs.Head != "" {
		head, headRoot = refs.Head, refs.HeadRoot
	} else if st.HeadOID != "" && st.HeadOID != "(initial)" {
		wgRest.Add(1)
		go func() {
			defer wgRest.Done()
			head, headRoot = ReadHead(metaCtx, root)
		}()
	}

	if refs.HasStash {
		wgRest.Add(1)
		go func() {
			defer wgRest.Done()
			stashes = readStashes(metaCtx, root)
		}()
	}

	hasHead := refs.Head != "" || (st.HeadOID != "" && st.HeadOID != "(initial)")
	syncedRemote := refs.UpstreamRemote && st.HasAB && st.Ahead == 0 &&
		refs.CurrentBranch != "" && st.Branch == refs.CurrentBranch && refs.Head == st.HeadOID
	if refs.HasRemote && hasHead && !syncedRemote {
		wgRest.Add(1)
		go func() {
			defer wgRest.Done()
			unpushed, unpushedCut, _ = UnpushedN(metaCtx, root, MaxUnpushed)
		}()
	}

	wgRest.Wait()

	res := RefreshResult{
		Status:   st,
		Branches: refs.Branches,
		Tags:     tags,
	}
	if dirsErr == nil {
		var x Extra
		x.GitDir, x.CommonDir = gitDir, commonDir
		x.Linked = !SamePath(gitDir, commonDir)
		x.Ongoing, x.Progress = ongoing, progress
		x.Head, x.HeadRoot = head, headRoot
		x.HasRemote = refs.HasRemote
		x.Stashes = stashes
		x.Remotes = remotes
		x.Web = WebFromRemotes(remotes)
		x.Subs = subs
		if x.Head != "" && x.HasRemote {
			x.Unpushed, x.UnpushedCut = unpushed, unpushedCut
		}
		res.Extra = x
		res.Worktrees, res.CommitTimes, res.WorktreeErr = wts, wtTimes, wtErr
	}
	return res, nil
}

// UnpushedN 列 HEAD 上还没在任何远程分支里的提交，按 --date-order 最新的 n 个；cut 是不止 n 个。
// 和历史（git log --date-order HEAD）同一个次序：推送过的提交的祖先都推送过，没推送的提交的子提交也都没推送，
// 所以历史前 k 条里没推送的，正好是这里的前几个（不超过 k 个）。历史读了 k 条，列 k 个就全核对到了。
func UnpushedN(ctx context.Context, root string, n int) (set map[string]bool, cut bool, err error) {
	out, err := RunCtx(ctx, root, "rev-list", "--date-order", "-n", strconv.Itoa(n+1), "HEAD", "--not", "--remotes")
	if err != nil {
		return nil, false, err
	}
	set = make(map[string]bool, min(n, bytes.Count(out, []byte{'\n'})+1))
	rem := out
	for len(rem) > 0 {
		var line []byte
		line, rem, _ = nextLine(rem)
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if len(set) == n {
			cut = true
			break
		}
		set[string(line)] = true
	}
	return set, cut, nil
}

// ReadStashes 读贮藏列表（git stash list），读不了时为空。
func ReadStashes(root string) []Stash { return readStashes(context.Background(), root) }

// ReadStashesCtx 同 ReadStashes，但支持通过 ctx 取消。
func ReadStashesCtx(ctx context.Context, root string) []Stash { return readStashes(ctx, root) }

func readStashes(ctx context.Context, root string) []Stash {
	out, err := RunCtx(ctx, root, "stash", "list", "-n", strconv.Itoa(MaxStashes), "--format=%gd%x1f%H%x1f%ct%x1f%gs")
	if err != nil || len(out) == 0 {
		return nil
	}
	ss := make([]Stash, 0, bytes.Count(out, []byte{'\n'})+1)
	rem := out
	for len(rem) > 0 {
		var line []byte
		line, rem, _ = nextLine(rem)
		f0, r, ok0 := cutByte(line, 0x1f)
		f1, r, ok1 := cutByte(r, 0x1f)
		f2, f3, ok2 := cutByte(r, 0x1f)
		if !(ok0 && ok1 && ok2) {
			continue
		}
		ss = append(ss, Stash{
			Ref:     string(f0),
			Hash:    string(f1),
			Message: string(f3),
			Date:    parseUnixOrRFC3339(f2),
		})
	}
	return ss
}

// ReadOngoing 看 git 目录里有没有进行到一半的合并、变基、拣选、还原（链接的工作树看它自己的 git 目录）。
// git am 也会建 rebase-apply/，但里面有 applying 文件，不算变基。
func ReadOngoing(gitDir string) Ongoing {
	exists := func(name string) bool {
		_, err := os.Stat(filepath.Join(gitDir, filepath.FromSlash(name)))
		return err == nil
	}
	switch {
	case exists("rebase-merge") || (exists("rebase-apply") && !exists("rebase-apply/applying")):
		return Rebasing
	case exists("MERGE_HEAD"):
		return Merging
	case exists("CHERRY_PICK_HEAD"):
		return CherryPicking
	case exists("REVERT_HEAD"):
		return Reverting
	}
	return NoOp
}

// LastMessage 是 HEAD 那次提交的完整信息（amend 时填进提交框）；还没有提交时为空。
func LastMessage(root string) string {
	out, err := Run(root, "log", "-1", "--format=%B", "HEAD", "--")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
