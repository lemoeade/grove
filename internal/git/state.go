package git

import (
	"cmp"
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
	Step, Total int    // 变基：停在第几个、一共几个提交（todo 里的 exec 行不算）；合并、拣选 / 还原为 0
	Stop        string // 变基：不是因为冲突停下的，停在 todo 的哪种行上（"edit"、"break"，没成功的 "exec"）；别的为空
	Left        int    // 拣选 / 还原好几个提交时，停的这个后面还排着几个（sequencer/todo）
	Subject     string // 停在的那个提交的标题；合并是 MERGE_MSG 的第一行（"Merge branch 'feature'"）
	Head        string // 停在的那个提交（完整哈希）；合并是 MERGE_HEAD 的第一个
	Onto        string // 变基：变到哪（本地分支名、远程的 origin/main，都不是就短哈希）；在自己的历史上改（rebase -i HEAD~4）时为空
	Branch      string // 变基：正在变基的分支（head-name 去掉 refs/heads/）
	From        string // 合并：合进来的是哪（分支、标签的名字，MERGE_MSG 上写的，拉取的是 origin/main；认不出是短哈希）
}

// ReadProgress 读 op 停在哪：读 git 目录里的文件，Subject 读不到时再跑一条 git log，变基、拉取停下的合并再跑一两条命令认分支名。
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
		if dir == "rebase-merge/" {
			var last string
			if at, n, cmd := todoProgress(read(dir+"done"), read(dir+"git-rebase-todo")); n > 0 {
				p.Step, p.Total, last = at, n, cmd
			}
			// edit 那个提交自己有冲突时没有 amend 这个文件：那是冲突，不是停下来改
			if _, err := os.Stat(filepath.Join(gitDir, "rebase-merge", "amend")); last == "exec" || last == "break" || last == "edit" && err == nil {
				p.Stop = last
			}
		}
		p.Branch = strings.TrimPrefix(read(dir+"head-name"), "refs/heads/")
		if p.Head = first(read(dir + stopped)); p.Head == "" {
			p.Head = first(read("REBASE_HEAD"))
		}
		p.Subject = first(read(dir + msg))
		if onto := read(dir + "onto"); onto != "" && !contains(ctx, root, read(dir+"orig-head"), onto) {
			p.Onto = refName(ctx, root, onto)
		}
	case Merging:
		p.Head, p.Subject = first(read("MERGE_HEAD")), first(read("MERGE_MSG"))
		p.From = mergedName(p.Subject, p.Head)
		if strings.Contains(p.Subject, "' of ") { // 拉取的写的是远程仓库的地址："Merge branch 'main' of github.com:me/app"
			for _, at := range remotesAt(ctx, root, p.Head) {
				if strings.HasSuffix(at, "/"+p.From) {
					p.From = at
					break
				}
			}
		}
	case CherryPicking, Reverting:
		head := "CHERRY_PICK_HEAD"
		if op == Reverting {
			head = "REVERT_HEAD"
		}
		p.Head, p.Subject = first(read(head)), first(read("MERGE_MSG"))
		p.Left = seqLeft(read("sequencer/todo"), p.Head)
	}
	if p.Subject == "" && p.Head != "" {
		p.Subject = Subject(ctx, root, p.Head)
	}
	return p
}

// todoCmds 是 todo 里命令的一个字母的写法（git 两种都认）。
var todoCmds = map[string]string{"p": "pick", "r": "reword", "e": "edit", "s": "squash", "f": "fixup", "d": "drop", "x": "exec", "b": "break", "m": "merge"}

// todoProgress 从 rebase-merge 的 done（做过的，最后一行是停在的那行）和 git-rebase-todo（还没做的）数出停在第几个、一共几个提交，
// last 是停在的那行的命令。git 自己的 msgnum / end 把 exec 行也数进去，向导给改提交信息加的 exec 会让"第 2 / 4 步"变成"第 3 / 6 步"。
func todoProgress(done, todo string) (at, total int, last string) {
	type list struct {
		commits     int    // 几行是提交
		first, last string // 头一行、最后一行
		cmd         string // 最后一行的命令
		commit      bool   // 最后一行是提交
	}
	read := func(s string) (l list) {
		for line := range strings.Lines(s) {
			f := strings.Fields(line)
			if len(f) == 0 || strings.HasPrefix(f[0], "#") {
				continue
			}
			l.cmd, l.last = cmp.Or(todoCmds[f[0]], f[0]), strings.TrimSpace(line)
			l.first = cmp.Or(l.first, l.last)
			switch l.cmd {
			case "pick", "reword", "edit", "squash", "fixup", "drop", "merge":
				l.commits, l.commit = l.commits+1, true
			default:
				l.commit = false
			}
		}
		return l
	}
	was, left := read(done), read(todo)
	total = was.commits + left.commits
	if was.commit && was.last == left.first { // git 没做成、又排回去的那一行两边都有
		total--
	}
	return was.commits, total, was.cmd
}

// Subject 是提交 hash 的标题（只读），读不到是空的。
func Subject(ctx context.Context, root, hash string) string {
	out, err := RunCtx(ctx, root, "log", "-1", "--format=%s", "--end-of-options", hash, "--")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// mergedName 是合并合进来的是哪：git 写的那句 msg（"Merge branch 'feature' into main"、"Merge remote-tracking branch
// 'origin/main'"、"Merge tag 'v1'"）里引号中间的名字；用 -m 写了别的说明、合的是一个提交时是 head 的短哈希。
func mergedName(msg, head string) string {
	for _, kind := range []string{"branch", "remote-tracking branch", "tag"} {
		if rest, ok := strings.CutPrefix(msg, "Merge "+kind+" '"); ok {
			if name, _, ok := strings.Cut(rest, "'"); ok && name != "" {
				return name
			}
		}
	}
	return Short(head)
}

// contains 是提交 of 的历史里有没有 hash（也算它自己）；读不了算没有。
func contains(ctx context.Context, root, of, hash string) bool {
	if of == "" {
		return false
	}
	_, err := RunCtx(ctx, root, "merge-base", "--is-ancestor", hash, of)
	return err == nil
}

// remotesAt 是正指着提交 hash 的远程分支（"origin/main"），读不了是空的。
func remotesAt(ctx context.Context, root, hash string) []string {
	out, err := RunCtx(ctx, root, "for-each-ref", "--points-at="+hash, "--format=%(refname:lstrip=2)", "refs/remotes")
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(strings.Fields(string(out)), func(s string) bool { return strings.HasSuffix(s, "/HEAD") })
}

// refName 是提交 hash 的分支名：正指着它的本地分支、远程分支（拉取时的 origin/main），再是 git name-rev 从本地分支数过去的
// （main~2），都没有就短哈希。
func refName(ctx context.Context, root, hash string) string {
	if out, err := RunCtx(ctx, root, "for-each-ref", "--points-at="+hash, "--count=1", "--format=%(refname:lstrip=2)", "refs/heads"); err == nil {
		if name := strings.TrimSpace(string(out)); name != "" {
			return name
		}
	}
	if at := remotesAt(ctx, root, hash); len(at) > 0 {
		return at[0]
	}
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
	New     string // 存着未跟踪文件的那个提交（第三个父提交，stash -u），没有为空
}

// Note 是贮藏时写的说明，没写为空："On main: " 后面的那段；git 自己起的（"WIP on main: 1a2b3c4 标题"）不算。
func (s Stash) Note() string {
	if rest, ok := strings.CutPrefix(s.Message, "On "); ok {
		if _, note, ok := strings.Cut(rest, ": "); ok {
			return note
		}
	}
	if strings.HasPrefix(s.Message, "WIP on ") {
		return ""
	}
	return s.Message // git stash store -m 存的、自动贮藏的（"autostash"）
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
	// Rewrote 是当前分支改写过推送了的提交（变基、修改上次提交、重置）：和上游各有新的，可上游的最后一个提交这个分支自己待过，
	// 落后的那几个就是改写之前的，拉下来只会又合回去，要的是强制推送。别人推了新的（这里从没有过）时为假。
	Rewrote   bool
	Stashes   []Stash     // 贮藏，最新的在前（最多 MaxStashes 条）
	StashMore int         // 贮藏不止 MaxStashes 条时，还有几条更早的没列
	StashErr  error       // 读 Stashes 失败时的错误
	Remotes   []Remote    // 远程，按名字排（git remote -v）
	Web       Web         // origin（没有就第一个远程）在 GitHub / GitLab 上的网页；不认识的主机为零值
	GitDir    string      // 这个工作树的 git 目录（绝对路径）
	CommonDir string      // 公共 git 目录：普通仓库和 GitDir 一样，链接的工作树是主仓库的 .git
	Linked    bool        // 这个仓库是 git worktree add 出来的链接工作树（GitDir 在主仓库的 .git/worktrees 下）
	Subs      []Submodule // 子模块（.gitmodules 里登记的，最多 MaxSubmodules 个）；没有为 nil
	SubsErr   error       // 读 Subs 失败时的错误（Subs 里可能还有读到的）
}

// StashCount 是一共有几条贮藏，含没列出来的。
func (x Extra) StashCount() int { return len(x.Stashes) + x.StashMore }

// HeadPushed 是 HEAD 已经在某个远程分支里了（这时 amend 会改掉别人可能已经拿到的提交）。
func (x Extra) HeadPushed() bool { return x.Head != "" && x.Pushed(x.Head) }

// Pushed 是这个提交在某个远程分支里（网页上看得到）。只核对 HEAD 往前的那些，别的分支上的当推送过。
// UnpushedCut 时比 Unpushed 列的更老的那些也当推送过：要准的话用 HistMod.Pushed（当前分支读到的历史都核对过）。
// HEAD 总是准的：rev-list 第一个列的就是它。
func (x Extra) Pushed(hash string) bool { return x.HasRemote && !x.Unpushed[hash] }

// ReadHead 读 HEAD 的完整哈希和它是否为根提交（没有父提交）；空仓库返回 ("", false)。
func ReadHead(ctx context.Context, root string) (head string, rootCommit bool) {
	out, err := RunCtx(ctx, root, "rev-list", "-n", "1", "--parents", "HEAD", "--")
	f := strings.Fields(string(out))
	if err != nil || len(f) == 0 {
		return "", false
	}
	return f[0], len(f) == 1
}

// RefreshResult 是 ReadRefresh 读回来的全部仓库状态。
type RefreshResult struct {
	Status      Status
	Branches    []Branch
	Tags        []Tag
	Extra       Extra
	Worktrees   []Worktree           // 没有链接的工作树时为空
	CommitTimes map[string]time.Time // Worktrees 里各 HEAD 的提交时间
	WorktreeErr error                // 读 Worktrees 失败时的错误
}

// refresh 是一次 ReadRefresh：几条只读命令一起跑，各写 res 里自己的那几项，wg 等它们全完。
type refresh struct {
	ctx     context.Context
	root    string
	wg      sync.WaitGroup
	res     RefreshResult
	refs    RefsResult
	tags    []Tag // 全部的，res.Tags 只留最新的
	dirsErr error
}

// ReadRefresh 读仓库的状态；wantExtra 为真时连分支、标签、贮藏、工作树这些（Extra）一起读，为假时只读状态（工作区的文件变了）。
// 状态一读到就先交给 onStatus（可以为空）。状态读不了时别的也不要了，返回它的错误。
func ReadRefresh(ctx context.Context, root string, wantExtra bool, onStatus func(Status)) (RefreshResult, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r := &refresh{ctx: ctx, root: root}
	readStatus := func() (err error) {
		if r.res.Status, err = ReadStatus(ctx, root); err != nil {
			cancel()
		} else if onStatus != nil {
			onStatus(r.res.Status)
		}
		return err
	}
	if !wantExtra {
		err := readStatus()
		return r.res, err
	}

	var first sync.WaitGroup // 状态和引用：第二批跑哪几条要看它们
	var statusErr error
	first.Go(func() { statusErr = readStatus() })
	if _, err := os.Lstat(filepath.Join(root, ".git")); err != nil {
		// 多半是普通目录：先看状态读不读得出来，不为它多起进程
		if first.Wait(); statusErr != nil {
			return r.res, statusErr
		}
	}
	first.Go(func() { r.refs, _ = ReadRefs(ctx, root) })
	x := &r.res.Extra
	r.wg.Go(func() { r.tags, _ = ReadTags(ctx, root) })
	r.wg.Go(func() { x.Remotes = ReadRemotes(ctx, root) })
	r.wg.Go(func() { x.Subs, x.SubsErr = ReadSubmodules(ctx, root) })
	r.wg.Go(r.readDirs)
	first.Wait()
	if statusErr == nil {
		r.readRest()
	}
	r.wg.Wait()
	if statusErr != nil {
		return RefreshResult{Status: r.res.Status}, statusErr
	}
	r.res.Branches = r.refs.Branches
	markTagged(r.res.Branches, r.tags)
	r.res.Tags = slices.Clone(r.tags[:min(len(r.tags), MaxTags)])
	if r.dirsErr != nil {
		return RefreshResult{Status: r.res.Status, Branches: r.res.Branches, Tags: r.res.Tags}, nil
	}
	x.Web = WebFromRemotes(x.Remotes)
	return r.res, nil
}

// readDirs 找 git 目录，再读里面记着的：进行到一半的操作停在哪、有哪些工作树。
func (r *refresh) readDirs() {
	x := &r.res.Extra
	if x.GitDir, x.CommonDir, r.dirsErr = GitDirsCtx(r.ctx, r.root); r.dirsErr != nil {
		return
	}
	x.Linked = !SamePath(x.GitDir, x.CommonDir)
	if x.Ongoing = ReadOngoing(x.GitDir); x.Ongoing != NoOp {
		r.wg.Go(func() { x.Progress = ReadProgress(r.ctx, r.root, x.GitDir, x.Ongoing) })
	}
	if _, err := os.Stat(filepath.Join(x.CommonDir, "worktrees")); err == nil {
		r.wg.Go(r.readWorktrees)
	}
}

func (r *refresh) readWorktrees() {
	wts, err := Worktrees(r.ctx, r.root)
	if err != nil {
		r.res.WorktreeErr = err
		return
	}
	var heads []string
	for _, w := range wts {
		heads = append(heads, w.Head)
	}
	r.res.Worktrees, r.res.CommitTimes = wts, CommitTimes(r.ctx, r.root, heads)
}

// readRest 起第二批：状态和引用里已经有的、看得出没有的不跑（HEAD 在哪、有没有贮藏、是不是全推送了）。
func (r *refresh) readRest() {
	x, st, refs := &r.res.Extra, r.res.Status, r.refs
	x.HasRemote = refs.HasRemote
	hasHead := refs.Head != ""
	if hasHead {
		x.Head, x.HeadRoot = refs.Head, refs.HeadRoot
	} else if st.HeadOID != "" && st.HeadOID != "(initial)" { // 分离 HEAD：哪个分支都不是当前的
		hasHead = true
		r.wg.Go(func() { x.Head, x.HeadRoot = ReadHead(r.ctx, r.root) })
	}
	if refs.HasStash {
		r.wg.Go(func() { x.Stashes, x.StashMore, x.StashErr = readStashes(r.ctx, r.root) })
	}
	// 上游是远程分支、又不领先它：没有没推送的。两条命令读到的得是同一个 HEAD
	synced := refs.UpstreamRemote && st.HasAB && st.Ahead == 0 && st.Branch == refs.CurrentBranch && st.HeadOID == refs.Head
	if hasHead && refs.HasRemote && !synced {
		r.wg.Go(func() { x.Unpushed, x.UnpushedCut, _ = UnpushedN(r.ctx, r.root, MaxUnpushed) })
	}
	if st.HasAB && st.Ahead > 0 && st.Behind > 0 && st.Branch == refs.CurrentBranch && st.HeadOID == refs.Head {
		r.wg.Go(func() { x.Rewrote = refs.rewrote(r.ctx, r.root) })
	}
}

// Rewrote 同 Extra.Rewrote，现读一遍：一条命令刚跑完、状态还没重读时用。
func Rewrote(ctx context.Context, root string) bool {
	refs, err := ReadRefs(ctx, root)
	if err != nil || !refs.rewrote(ctx, root) {
		return false
	}
	ahead, behind, err := AheadBehind(ctx, root, "@{upstream}", "HEAD")
	return err == nil && ahead > 0 && behind > 0
}

// rewrote 是当前分支往上游推，而上游的最后一个提交是这个分支自己待过的（在它的 reflog 里）。只对和上游各有新提交的有意义。
func (refs RefsResult) rewrote(ctx context.Context, root string) bool {
	i := slices.IndexFunc(refs.Branches, func(b Branch) bool { return b.Current })
	if i < 0 || !refs.UpstreamRemote || refs.Branches[i].Push != refs.Branches[i].Upstream {
		return false
	}
	cur := refs.Branches[i]
	j := slices.IndexFunc(refs.Branches, func(b Branch) bool { return b.Remote && b.Name == cur.Upstream })
	if j < 0 {
		return false
	}
	out, err := RunCtx(ctx, root, "rev-list", "-g", "-n", strconv.Itoa(maxTips), "refs/heads/"+cur.Name, "--")
	return err == nil && slices.ContainsFunc(strings.Fields(string(out)), func(h string) bool { return strings.HasPrefix(h, refs.Branches[j].Hash) })
}

// maxTips 是 rewrote 在 reflog 里往回看几步。
const maxTips = 1000

// UnpushedN 列 HEAD 上还没在任何远程分支里的提交，按 --date-order 最新的 n 个；cut 是不止 n 个。
// 和历史（git log --date-order HEAD）同一个次序：推送过的提交的祖先都推送过，没推送的提交的子提交也都没推送，
// 所以历史前 k 条里没推送的，正好是这里的前几个（不超过 k 个）。历史读了 k 条，列 k 个就全核对到了。
func UnpushedN(ctx context.Context, root string, n int) (set map[string]bool, cut bool, err error) {
	out, err := RunCtx(ctx, root, "rev-list", "--date-order", "-n", strconv.Itoa(n+1), "HEAD", "--not", "--remotes", "--")
	if err != nil {
		return nil, false, err
	}
	hashes := strings.Fields(string(out))
	set = map[string]bool{}
	for _, h := range hashes[:min(n, len(hashes))] {
		set[h] = true
	}
	return set, len(hashes) > n, nil
}

// readStashes 读贮藏列表（git stash list），more 是超出 MaxStashes、没列的还有几条。
func readStashes(ctx context.Context, root string) (ss []Stash, more int, err error) {
	out, err := RunCtx(ctx, root, "stash", "list", "-z", "-n", strconv.Itoa(MaxStashes), "--format=%gd%x1f%H%x1f%P%x1f%ct%x1f%gs")
	if err != nil {
		return nil, 0, err
	}
	for _, rec := range splitZ(out) {
		if f := strings.SplitN(rec, "\x1f", 5); len(f) == 5 {
			st := Stash{Ref: f[0], Hash: f[1], Date: unixTime(f[3]), Message: f[4]}
			if ps := strings.Fields(f[2]); len(ps) > 2 {
				st.New = ps[2]
			}
			ss = append(ss, st)
		}
	}
	if len(ss) == MaxStashes { // 可能不止这些
		out, err := RunCtx(ctx, root, "rev-list", "-g", "--count", "refs/stash", "--")
		if n, bad := strconv.Atoi(strings.TrimSpace(string(out))); err == nil && bad == nil {
			more = max(n-len(ss), 0)
		}
	}
	return ss, more, nil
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

// LastMessage 是 HEAD 那次提交的哈希和完整信息（amend 时填进提交框）；还没有提交时为空。
func LastMessage(root string) (head, msg string) {
	out, err := Run(root, "log", "-1", "--format=%H%n%B", "HEAD", "--")
	if err != nil {
		return "", ""
	}
	head, msg, _ = strings.Cut(string(out), "\n")
	return head, strings.TrimSpace(msg)
}
