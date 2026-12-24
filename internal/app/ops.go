package app

import (
	"context"
	"errors"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
)

// OpsMod 是 Git 操作模块：写命令队列、分支 / 标签 / 远程、冲突、Rebase、克隆、子模块、按块按行暂存。零值不能用：从 App.Ops() 拿。
type OpsMod struct{ a *App }

// Ops 是 Git 操作模块：写命令队列、分支 / 标签 / 远程、冲突、Rebase、克隆、子模块、按块按行暂存。
func (a *App) Ops() OpsMod { return OpsMod{a} }

// 这个文件是界面上的 git 操作：每一个都对应用户点的一个按钮、菜单项或快捷键。
// 会丢数据的（丢弃改动、删文件）先弹确认；失败弹窗口内的提示；成功出 toast 并重读状态。
// 每条命令和它的输出都记进底栏的"输出"。

// RunOp 在后台跑一条会改仓库的 git 命令：排进仓库的队列（queue.go），同一个仓库一条跑完再跑下一条。
func (om OpsMod) RunOp(r *Repo, label string, args ...string) {
	om.RunOpThen(r, label, nil, args...)
}

// RunOpThen 同 RunOp，成功后在主线程上再跑 then（拿到命令的输出）。
func (om OpsMod) RunOpThen(r *Repo, label string, then func(out string), args ...string) {
	om.runOp(r, label, "", "", then, args...)
}

// onPaths 是只管这几个文件的 git 参数：args -- paths，路径照原样认（--literal-pathspecs）。不然名字里有 [ ] * ? 的
// （app/[id]/page.tsx）当成通配，会连匹配上的别的文件一起暂存、丢弃、删除。
func onPaths(paths []string, args ...string) []string {
	return slices.Concat([]string{"--literal-pathspecs"}, args, []string{"--"}, paths)
}

// pathOp 是对 paths 跑 args（add、restore、reset、rm：认 --pathspec-from-file 的）的一条命令，路径同 onPaths 照原样认。
// 一条命令的参数里写不下的（上万个文件）从标准输入给，一次做完；平时写在参数里，输出栏里看得到是哪些。
func pathOp(label string, paths []string, args ...string) *Op {
	o := &Op{Label: label, Args: onPaths(paths, args...)}
	if len(git.ArgBatches(paths)) > 1 {
		o.Args = slices.Concat([]string{"--literal-pathspecs"}, args, []string{"--pathspec-from-file=-", "--pathspec-file-nul"})
		o.Input = strings.Join(paths, "\x00")
	}
	o.Cmd = opCmdLine(o.Args)
	return o
}

// Stage 暂存（git add -A -- paths），改了没保存的先存盘。Git 栏里选中的那行因此挪走时选中停在它的下一行（markGitAfter）。
func (om OpsMod) Stage(r *Repo, paths ...string) { om.stage(r, false, paths...) }

// stage 是 Stage；inDiff 是在 Diff 里做的：主区留在原来的标签上，做成了不说（unstage、discard 同）。
func (om OpsMod) stage(r *Repo, inDiff bool, paths ...string) {
	o := pathOp(i18n.T("暂存"), paths, "add", "-A")
	o.Check = noNewConflicts(r, paths...)
	om.savedFirst(r, paths, func() { om.markAndRun(r, paths, inDiff, o) })
}

// markAndRun 记下 Git 栏里选中的行接着停在哪（markGitAfter），再把 os 排进队；inDiff 见 stage。
func (om OpsMod) markAndRun(r *Repo, paths []string, inDiff bool, os ...*Op) {
	om.a.Git().markGitAfter(r, paths)
	if inDiff {
		om.a.Git().stayAfter()
	}
	for _, o := range os {
		if inDiff {
			o.End = quietDone
		}
		om.enqueue(r, o)
	}
}

// savedFirst 把 paths（未跟踪的目录带尾斜杠，连里面的）里在编辑器里改了没保存的存盘，再跑 then：按整个文件暂存、提交全部时
// git add 读的是磁盘，不先存，进去的是改之前的，解决了没保存的冲突连标记一起进去。照保存时的设置整理（WriteDoc），不等格式化。
// 磁盘上被别处改过的先问要不要覆盖；不覆盖、没存上就停下，then 不跑。磁盘上删掉了的不写回来，照删掉暂存。
func (om OpsMod) savedFirst(r *Repo, paths []string, then func()) {
	if r.Gone() {
		return
	}
	has := make(map[string]bool, len(paths))
	for _, p := range paths {
		has[p] = true
	}
	picked := func(rel string) bool {
		if has[rel] {
			return true
		}
		for dir := path.Dir(rel); dir != "."; dir = path.Dir(dir) {
			if has[dir+"/"] {
				return true
			}
		}
		return false
	}
	for _, d := range om.a.Ed().LiveDocs() {
		if !d.IsFile() || d.Root != r.Root || !picked(d.Rel) || !d.Modified() || !d.Editable() {
			continue
		}
		if _, _, err := docs.Stat(d.Abs); err != nil {
			continue
		}
		om.a.Ed().confirmWrite(d, func() {
			if om.a.Ed().WriteDoc(d, true) == nil {
				om.savedFirst(r, paths, then) // 接着存剩下的
			}
		})
		return
	}
	then()
}

// notStaged 是 r 里还没暂存的变更的路径：未暂存、未跟踪的，conflicts 时连有冲突的。
func notStaged(r *Repo, conflicts bool) []string {
	var paths []string
	for _, ch := range r.Status.Changes {
		if CanStage(ch) || conflicts && ch.Kind == git.Conflict {
			paths = append(paths, ch.Path)
		}
	}
	return paths
}

// noNewConflicts 是暂存、取消全部暂存跑之前的核对：paths（不给是全部）里有点的时候还没有的冲突就不跑。排在前面的拉取、合并
// 停在了冲突上时，git add 会把那些文件连同冲突标记标成已解决，而用户没见过它们，也没问过；git reset 会把冲突抹掉。
func noNewConflicts(r *Repo, paths ...string) func(ctx context.Context, root string) error {
	asked := r.Status
	staged := map[string]bool{}
	for _, p := range paths {
		staged[strings.TrimSuffix(p, "/")] = true
	}
	touches := func(p string) bool { // p 或它的哪层目录在 paths 里
		for ; p != "."; p = path.Dir(p) {
			if staged[p] {
				return true
			}
		}
		return len(paths) == 0
	}
	return func(ctx context.Context, root string) error {
		un, err := git.Unmerged(ctx, root) // 冲突的没几个：全列出来自己挑，不把上万个路径写在参数里
		if err != nil {
			return err
		}
		for _, p := range slices.Sorted(maps.Keys(un)) {
			if was, _ := asked.ChangeAt(p); was.Kind != git.Conflict && touches(p) {
				return humanErr(i18n.Tf("%s 又有了新的改动，这次没做；看一眼再试", p))
			}
		}
		return nil
	}
}

// Unstage 取消暂存（git restore --staged -- paths）。选中同 Stage。
// 已暂存的重命名连原路径一起：只给新路径，原路径的删除还留在暂存区里（取消了一半，误提交会记下删除）。
func (om OpsMod) Unstage(r *Repo, paths ...string) { om.unstage(r, false, paths...) }

func (om OpsMod) unstage(r *Repo, inDiff bool, paths ...string) {
	paths = slices.Clone(paths)
	have := map[string]bool{}
	for _, p := range paths {
		have[p] = true
	}
	for _, ch := range r.Status.Changes {
		if ch.Kind == git.Staged && ch.Code == 'R' && have[ch.Path] && !have[ch.Orig] {
			have[ch.Orig] = true
			paths = append(paths, ch.Orig)
		}
	}
	args := []string{"restore", "--staged"}
	if r.Extra.Head == "" { // 还没有提交：restore 要一个 HEAD 来比，会失败
		args = []string{"reset", "-q"}
	}
	om.markAndRun(r, paths, inDiff, pathOp(i18n.T("取消暂存"), paths, args...))
}

// addAll 是暂存全部的 git add：Git 栏里列着未跟踪的文件才带上它们（-A）。没列着时只暂存已跟踪的（-u）：
// 用户设了 status.showUntrackedFiles=no 的话，-A 会把没列出来的文件全带上。
func addAll(r *Repo) []string {
	if r.Status.Untracked == 0 {
		return []string{"add", "-u"}
	}
	return []string{"add", "-A"}
}

// StageAll 暂存全部，包括未跟踪的；列着的里面改了没保存的先存盘。有冲突的文件时先问：暂存会把它们（连同冲突标记）标成已解决。
func (om OpsMod) StageAll(r *Repo) {
	if om.Blocked(StageAllWhy(r)) {
		return
	}
	check := noNewConflicts(r) // 问之前记：问着的时候又多出来的冲突没说过
	do := func() { om.stageAll(r, check, nil) }
	if n := r.Status.Conflicts; n > 0 {
		om.a.Ask(om.a.inRepo(r, i18n.Tn("暂存全部，包括 %d 个有冲突的文件？", n)), i18n.T("有冲突的文件暂存后就算已解决；里面的冲突标记（<<<<<<< 等）还在的话会原样进提交。"), i18n.T("全部暂存"), do)
		return
	}
	do()
}

// stageAll 存盘、暂存全部，成功后跑 then；check 见 Op.Check。
func (om OpsMod) stageAll(r *Repo, check func(ctx context.Context, root string) error, then func(string)) {
	om.savedFirst(r, notStaged(r, true), func() { om.runChecked(r, i18n.T("暂存全部"), check, then, addAll(r)...) })
}

// UnstageAll 取消全部暂存。给 git reset 一个从仓库根算起的路径 :/，不能光写 git reset：那样会顺带结束正等着提交的
// 合并、拣选、还原（删掉 MERGE_HEAD），之后提交出来的就不是合并提交了。有冲突的文件时按路径取消：:/ 会把冲突也抹掉。
func (om OpsMod) UnstageAll(r *Repo) {
	if om.Blocked(UnstageAllWhy(r)) {
		return
	}
	if r.Status.Conflicts > 0 {
		var paths []string
		for _, ch := range r.Status.Changes {
			if ch.Kind == git.Staged {
				paths = append(paths, ch.Path)
			}
		}
		om.Unstage(r, paths...)
		om.a.Git().stayAfter()
		return
	}
	om.runChecked(r, i18n.T("取消全部暂存"), noNewConflicts(r), nil, "reset", "-q", "--", ":/")
}

// StageUnstaged 暂存"未暂存"一组：已跟踪文件的改动和未跟踪的文件（Git 栏这一组的 +）。
// 没有冲突时就是 git add -A（addAll，不用一个个给路径）；
// 有冲突时才按路径暂存，不用 git add -A / -u：那两个会把冲突的文件也暂存了（等于标成已解决）。
func (om OpsMod) StageUnstaged(r *Repo) {
	paths := notStaged(r, false)
	if len(paths) == 0 {
		return
	}
	args := addAll(r)
	o := &Op{Label: i18n.T("暂存"), Cmd: opCmdLine(args), Args: args, Check: noNewConflicts(r)}
	if r.Status.Conflicts > 0 {
		o = pathOp(i18n.T("暂存"), paths, "add", "-A")
		o.Check = noNewConflicts(r, paths...)
	}
	om.savedFirst(r, paths, func() {
		om.a.Git().markGitAfter(r, paths)
		om.a.Git().stayAfter()
		om.enqueue(r, o)
	})
}

// discardWay 是一项改动怎么丢弃。Discard（一项）、DiscardChanges（选中的）、DiscardAll（全部）都照它分。
type discardWay uint8

const (
	discardNone     discardWay = iota // 没有要丢的：已暂存的、冲突
	discardRestore                    // git restore 恢复成暂存区里的
	discardRename                     // 没暂存的改名（mv 之后 add -N 新名字，新名字在暂存区里是空的）：恢复旧名字，删掉新的
	discardCheckout                   // 子模块检出的提交变了：git submodule update 检出回记录的，里面的改动不动
	discardInner                      // 子模块只有里面的改动：这里丢不了，要到它自己的仓库里
	discardAdded                      // git add -N 加进来的新文件：没有能恢复的版本，git rm 删掉
	discardClean                      // 未跟踪的：git clean 删掉
)

func discardWayOf(ch git.Change) discardWay {
	switch {
	case ch.Kind == git.Untracked:
		return discardClean
	case ch.Kind != git.Unstaged:
		return discardNone
	case strings.Contains(ch.Sub, "C"):
		return discardCheckout
	case ch.Sub != "":
		return discardInner
	case ch.IntentToAdd():
		return discardAdded
	case ch.Code == 'R':
		return discardRename
	}
	return discardRestore
}

// Discard 丢掉一项未暂存的改动（恢复成索引里的版本）或删掉一个未跟踪的文件 / 目录；先问。git add -N 加进来的新文件
// 没有能恢复的版本，同未跟踪的，问的是删除；没暂存的改名改回去。
func (om OpsMod) Discard(r *Repo, ch git.Change) { om.discard(r, ch, false) }

func (om OpsMod) discard(r *Repo, ch git.Change, inDiff bool) {
	way := discardWayOf(ch)
	run := func(os []*Op) { om.markAndRun(r, []string{ch.Path}, inDiff, os...) }
	switch way {
	case discardCheckout, discardInner:
		om.discardSub(r, ch)
	case discardRestore, discardRename:
		om.a.AskDanger(i18n.Tf("丢弃 %s 的改动？", ch.Path), i18n.T("工作区里对它的修改会恢复成暂存区 / 上次提交的样子，不能撤销。"), i18n.T("丢弃"), func() {
			if way == discardRename {
				run(restoreOps([]string{ch.Orig}, []string{ch.Path}))
			} else {
				run(restoreOps([]string{ch.Path}, nil))
			}
		})
	case discardClean, discardAdded:
		om.a.AskDanger(i18n.Tf("删除未跟踪的 %s？", ch.Path), i18n.T("它还没进过 Git，删了就找不回来。"), i18n.T("删除"), func() {
			if way == discardAdded {
				run(restoreOps(nil, []string{ch.Path})) // git clean 不管暂存区里有名字的
			} else {
				run(cleanOps([]string{ch.Path}))
			}
		})
	}
}

// restore 把 paths 恢复成暂存区里的，再删掉 added（暂存区里只有名字的：add -N 加进来的，没暂存的改名的新名字）。
func (om OpsMod) restore(r *Repo, paths, added []string) {
	for _, o := range restoreOps(paths, added) {
		om.enqueue(r, o)
	}
}

func restoreOps(paths, added []string) (os []*Op) {
	if len(paths) > 0 {
		os = append(os, pathOp(i18n.T("丢弃改动"), paths, "restore"))
	}
	if len(added) > 0 {
		os = append(os, pathOp(i18n.T("删除"), added, "rm", "-fq"))
	}
	return os
}

// clean 删掉未跟踪的 paths（git clean）。里面有别的 Git 仓库时 git 跳过它、一声不吭地算成功：删完看一眼，还列着的说出来。
// 不用 -ff 连它一起删：里面可能有只在这里的提交。
func (om OpsMod) clean(r *Repo, paths []string) {
	for _, o := range cleanOps(paths) {
		om.enqueue(r, o)
	}
}

func cleanOps(paths []string) (os []*Op) {
	for _, ps := range git.ArgBatches(paths) { // git clean 不认 --pathspec-from-file
		args := onPaths(ps, "clean", "-fdq")
		os = append(os, &Op{Label: i18n.T("删除"), Cmd: opCmdLine(args), Args: args, Rest: func(ctx context.Context, root string) ([]string, error) {
			left, err := git.Listed(ctx, root, ps)
			if err != nil {
				return nil, err
			}
			left = slices.DeleteFunc(left, func(p string) bool { return !strings.HasSuffix(p, "/") }) // 仓库列成 "名字/"，文件是刚又写出来的
			if len(left) > 0 {
				return nil, humanErr(i18n.Tf("%s 是单独的 Git 仓库，没有删：里面可能有只在这里的提交。要删就在文件树里把它移到废纸篓。", i18n.List(left)))
			}
			return nil, nil
		}})
	}
	return os
}

// discardSub 是子模块那一项的丢弃：git restore 管不到子模块里面，换成 git submodule update，把子模块检出回
// 父仓库记录的那次提交；子模块里没提交的改动和未跟踪的文件不动（要丢它们得在子模块自己里，把它添加为仓库）。先问。
func (om OpsMod) discardSub(r *Repo, ch git.Change) {
	if _, ok := subDir(r, ch.Path); !ok {
		return
	}
	if discardWayOf(ch) == discardInner {
		om.a.SayNot(i18n.Tf("子模块 %s 检出的还是记录的提交；里面的改动要在子模块自己里丢弃（把它添加为仓库）", ch.Path))
		return
	}
	s, _ := r.Submodule(ch.Path)
	om.a.Ask(i18n.Tf("把子模块 %s 检出回记录的提交？", ch.Path),
		i18n.Tf("会在子模块里检出父仓库记录的 %s（git submodule update），子模块的 HEAD 变成分离的；里面没提交的改动和未跟踪的文件不动。", git.Short(s.Head)),
		i18n.T("检出"), func() {
			om.RunOp(r, i18n.Tf("更新子模块 %s", ch.Path), onPaths([]string{ch.Path}, "submodule", "update")...)
		})
}

// DiscardAll 丢掉所有未暂存的改动；先问，只丢问的时候列着的那些：git restore . 会连问着的时候才改的一起丢，有冲突的
// 文件时整条失败。git restore 管不到子模块（同 DiscardChanges）：检出的提交变了的检出回记录的提交；只有里面的改动的
// 不算进 N 项、单说一句（这里丢不了）；git add -N 加进来的新文件和未跟踪的一样不动，也单说一句。全是这两种时不问、只提示。
func (om OpsMod) DiscardAll(r *Repo) {
	if om.Blocked(DiscardAllWhy(r)) {
		return
	}
	var paths, renamed, moved []string
	inner, added := 0, 0
	for _, ch := range r.Status.Changes {
		switch discardWayOf(ch) {
		case discardRestore:
			paths = append(paths, ch.Path)
		case discardRename:
			paths, renamed = append(paths, ch.Orig), append(renamed, ch.Path)
		case discardCheckout:
			moved = append(moved, ch.Path)
		case discardInner:
			inner++
		case discardAdded:
			added++
		}
	}
	var left []string
	if inner > 0 {
		left = append(left, i18n.Tn("其中 %d 个子模块只有里面的改动，这里不动（到子模块自己的仓库里丢弃）", inner))
	}
	if added > 0 {
		left = append(left, i18n.Tn("其中 %d 个是 git add -N 加进来的新文件，这里不动（要删就单独丢弃）", added))
	}
	n := len(paths) + len(moved)
	if n == 0 {
		om.a.SayNot(strings.Join(left, "\n"))
		return
	}
	msg := i18n.T("已暂存和未跟踪的不动；工作区里其余修改会恢复成暂存区的样子，不能撤销。")
	if len(moved) > 0 {
		msg += "\n" + i18n.Tn("其中 %d 个是子模块：检出回父仓库记录的提交（git submodule update），子模块里没提交的改动不动。", len(moved))
	}
	if len(left) > 0 {
		msg += "\n" + strings.Join(left, "\n")
	}
	om.a.AskDanger(om.a.inRepo(r, i18n.Tn("丢弃 %d 项未暂存的改动？", n)), msg, i18n.T("丢弃"), func() {
		om.restore(r, paths, renamed)
		if len(moved) > 0 {
			om.RunOp(r, i18n.T("更新子模块"), onPaths(moved, "submodule", "update")...)
		}
	})
}

// switchArgs 是 git switch 的参数：那边有、这里忽略着的文件（.env），git 默认不说一声就盖掉磁盘上的，加上这个才停下来说是哪几个。
func switchArgs(args ...string) []string {
	return append([]string{"switch", "--no-overwrite-ignore"}, args...)
}

// SwitchBranch 切到一个本地分支，或由远程分支建一个同名的跟踪分支再切过去。
// 有未提交的改动时先问一声（git switch 会试着把改动带过去，带不过去就失败）。
func (om OpsMod) SwitchBranch(r *Repo, b git.Branch) {
	args := switchArgs("--end-of-options", b.Name)
	target := b.Name
	if b.Remote {
		_, target = splitRemote(r, b.Name)
		if target == "" {
			target = b.Name
		}
		if i := slices.IndexFunc(r.Branches, func(x git.Branch) bool { return !x.Remote && x.Name == target }); i >= 0 {
			b = r.Branches[i]
			args = switchArgs("--end-of-options", target)
		} else {
			args = switchArgs("--create="+target, "--track", "--end-of-options", b.Name)
		}
	}
	if b.CheckedOutElsewhere(r.Root) { // git 会拒绝：一个分支只能在一个工作树里检出（SwitchWhy 的第二条，这里说全一点）
		om.a.SayNot(i18n.Tf("%s 已在 %s 检出", b.Name, filepath.Base(b.Worktree)))
		return
	}
	if om.Blocked(SwitchWhy(r, b)) {
		return
	}
	label := i18n.Tf("切换到 %s", target)
	do := func() { om.RunOp(r, label, args...) }
	if n := r.Status.Conflicts + r.Status.Staged + r.Status.Unstaged; n > 0 {
		om.a.Ask(om.a.inRepo(r, label+i18n.Question()), i18n.Tn("有 %d 项未提交的改动。git switch 会试着把它们带到那个分支，带不过去时会失败并保持原样。", n), i18n.T("切换"), do)
		return
	}
	do()
}

// CreateBranch 新建分支并切过去；from 空就从当前 HEAD，否则从那个提交。
func (om OpsMod) CreateBranch(r *Repo, name, from string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	args := switchArgs("--create=" + name)
	if from != "" {
		args = append(args, "--end-of-options", from)
	}
	om.RunOp(r, i18n.Tf("新建分支 %s", name), args...)
}

// Checkout 检出一个提交（分离 HEAD）；先问。
func (om OpsMod) Checkout(r *Repo, c git.Commit) {
	om.a.Ask(om.a.inRepo(r, i18n.Tf("检出 %s？", c.Short)), i18n.T("HEAD 会离开分支（detached）。之后要回来就在分支菜单里切回去。"), i18n.T("检出"), func() {
		om.RunOp(r, i18n.Tf("检出 %s", c.Short), switchArgs("--detach", "--end-of-options", c.Hash)...)
	})
}

// InitRepo 在普通文件夹 r 里跑 git init（标题栏上"无 Git"的菜单）：跑完重读，它就成了仓库。
func (om OpsMod) InitRepo(r *Repo) { om.RunOp(r, "git init", "init") }

// Fetch 抓取（git fetch --prune）。
func (om OpsMod) Fetch(r *Repo) {
	if om.Blocked(FetchWhy(r)) {
		return
	}
	om.enqueue(r, fetchOp())
}

// fetchOp 是抓取的那条命令。
func fetchOp() *Op {
	args := []string{"fetch", "--prune"}
	return &Op{Kind: repo.FetchOp, Label: i18n.T("抓取"), Cmd: opCmdLine(args), Args: args}
}

// FetchRemote 只抓取一个远程（仓库菜单"远程"里的"抓取 origin"）。
func (om OpsMod) FetchRemote(r *Repo, name string) {
	om.RunOp(r, i18n.Tf("抓取 %s", name), "fetch", "--prune", "--end-of-options", name)
}

// Pull 按设置里的拉取方式拉取（默认 git pull --ff-only）。
func (om OpsMod) Pull(r *Repo) {
	if om.Blocked(PullWhy(r)) {
		return
	}
	om.enqueue(r, om.pullOrAsk(r, om.a.W.Shared.Settings.PullMode))
}

// pullOp 是按拉取方式 mode（设置里的 PullMode）拉取的那条命令。git pull 抓完马上就合，会不说一声盖掉被忽略的文件，所以分成两半：先抓取，
// 核对过再合进来（git.AfterFetch）。输出栏和 reflog 里照样记成 git pull。
// 拉取方式是合并、变基时会停在冲突上，和合并、变基一样不算失败（haltOp）。
func (om OpsMod) pullOp(r *Repo, mode string) *Op {
	pull := PullArgs(mode)
	return om.haltOp(r, &Op{Kind: repo.PullOp, Label: i18n.T("拉取"), Cmd: opCmdLine(pull), Args: []string{"fetch"}, Env: []string{"GIT_REFLOG_ACTION=" + strings.Join(pull, " ")},
		Rest: func(ctx context.Context, root string) ([]string, error) {
			rest, over, err := git.AfterFetch(ctx, root, pull)
			if err == nil && len(over) > 0 {
				err = wouldOverwrite(over)
			}
			if err == nil && slices.Contains(pull, "--ff-only") {
				err = canForward(ctx, root)
			}
			return rest, err
		}}, landing{})
}

// diverged 是只快进地拉取时，抓取完发现本地和上游都有新提交：git 的原话（Not possible to fast-forward）没说能怎么办。
type diverged struct {
	ahead, behind int
	rewrote       bool // 上游那几个是这个分支改写之前的
}

func (d *diverged) Error() string { return i18n.T("本地和远端都有新提交，不能只快进") }

// canForward 看能不能快进到上游（抓取完以后）；两边都有新的返回 *diverged。
func canForward(ctx context.Context, root string) error {
	ahead, behind, err := git.AheadBehind(ctx, root, "@{upstream}", "HEAD")
	if err != nil || ahead == 0 || behind == 0 { // 看不出来的让 git 自己说
		return nil
	}
	return &diverged{ahead: ahead, behind: behind, rewrote: git.Rewrote(ctx, root)}
}

// pullOrAsk 同 pullOp，不能只快进时不当失败，接着问用合并还是变基拉（只这一次，设置不动），做成了照样跑它的 Then。
func (om OpsMod) pullOrAsk(r *Repo, mode string) *Op {
	o := om.pullOp(r, mode)
	end := o.End
	o.End = func(out string, err error) Ending {
		if d := (*diverged)(nil); errors.As(err, &d) {
			return Ending{Quiet: true, Next: func() { om.askDiverged(r, d, o.Then) }}
		}
		return end(out, err)
	}
	return o
}

// askDiverged 问两边都有新提交时怎么拉；then 是拉完接着做的（同步的推送）。
func (om OpsMod) askDiverged(r *Repo, d *diverged, then func(out string)) {
	if r.Gone() {
		return
	}
	pull := func(mode string) func() {
		return func() {
			if om.Blocked(PullWhy(r)) {
				return
			}
			o := om.pullOp(r, mode)
			o.Then = then
			om.enqueue(r, o)
		}
	}
	msg := i18n.Tf("本地有 %d 个，远端有 %d 个，要合到一起才能拉下来。", d.ahead, d.behind)
	if d.rewrote {
		msg = i18n.Tf("本地有 %d 个，远端有 %d 个。远端的是这个分支改写之前的提交：要留下改写后的，用强制推送，不用拉。", d.ahead, d.behind)
	}
	om.a.Win().ShowDialog(&ConfirmReq{
		Title:   om.a.inRepo(r, i18n.Tf("%s 和 %s 都有新提交", r.HeadName(), Upstream(r))),
		Message: i18n.Sentences(msg, i18n.T("以后都用同一种，可以在设置里改“拉取方式”。")),
		Alt:     i18n.T("用变基拉取"), AltFn: pull("rebase"),
		Button: i18n.T("用合并拉取"), Fn: pull("merge"),
	})
}

// Push 推送当前分支；没有上游时推到 origin 并设置上游。
// 点下去时先再查一次 PushWhy（菜单开着时状态可能变了）。
func (om OpsMod) Push(r *Repo) {
	if om.Blocked(PushWhy(r)) {
		return
	}
	om.pushNow(r, "")
}

// pushNow 是不查 PushWhy 的推送：提交后推送、同步拉完再推时状态还没刷新（领先数是旧的），由调用方保证该推。
// also 不空时推完跟在"推送完成"后面说：前一条命令的提示这时候已经被换掉了。
func (om OpsMod) pushNow(r *Repo, also string) {
	label, args := i18n.T("推送"), []string{"push"}
	if Upstream(r) == "" {
		label, args = i18n.T("推送（设置上游 origin）"), []string{"push", "-u", "origin", "HEAD"}
	}
	om.enqueue(r, &Op{Kind: repo.PushOp, Label: label, Cmd: opCmdLine(args), Args: args, End: func(string, error) Ending { return Ending{Done: doneAlso(label, also)} }})
}

// doneAlso 是"X完成，also"；also 空时是空（照默认说）。
func doneAlso(label, also string) string {
	if also == "" {
		return ""
	}
	return i18n.Tf("%s完成", i18n.Gap(label)) + i18n.Comma() + also
}

// Pulling 是仓库里有拉取在跑或在排队（Pull、同步的前一半、全部拉取排进来的）：按钮转圈、不能再点。
func Pulling(r *Repo) bool { return r.Queued(repo.PullOp) }

// Pushing 是仓库里有推送（含"推送并设置上游"）在跑或在排队。
func Pushing(r *Repo) bool {
	return r.Queued(repo.PushOp)
}

// PullWaits / PushWaits 是仓库里的拉取 / 推送还在排队，没轮到。
func PullWaits(r *Repo) bool { return Pulling(r) && !r.RunningKind(repo.PullOp) }

func PushWaits(r *Repo) bool {
	return Pushing(r) && !r.RunningKind(repo.PushOp)
}
