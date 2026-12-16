package app

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/tasks"
)

// 这个文件是 RefreshRepo 读一次仓库的三步：planLoad 在主线程定下读什么，read 在后台读，apply 在主线程贴上去。

// repoLoad 是一次重读仓库。字段在 planLoad 里定好，之后只读（inc 归后台，见 read）。
type repoLoad struct {
	rm    ReposMod
	r     *Repo
	why   string
	at    time.Time
	limit time.Duration // git 命令的时限（RepoReadTimeout）

	extra    bool       // 也读 HEAD、合并、分支、标签、worktree：只有工作区的文件变了时它们没变
	wasPlain bool       // 上次读到的是普通文件夹
	stamp    string     // 上次认任务时那几个文件的戳
	prev     git.Status // 只问 paths 时在它上面改
	paths    []string   // 只问这几个路径的状态；空是整个仓库
	tree     reposTreeFilesDeps
	inc      *treeDiff // 文件树只看变了的地方；nil 是没在读文件树或要整棵读
}

// repoRead 是后台读到的（状态读失败的错误另外交回去）。
type repoRead struct {
	git.RefreshResult
	wts   wtList
	plain bool // 是普通文件夹
	stamp string
	tasks []tasks.Task // stamp 变了才有
	dirs  dirLists
	late  chan dirLists // 未跟踪目录还没列完，贴上去之后接着等（lateDirs）
	inc   *treeDiff     // 文件树只看变了的地方算出来的；没在算是 nil，到时限没算完的是一个"整棵读"
}

// planLoad 定下这次读什么（主线程），拿走攒着的变化提示。
func (rm ReposMod) planLoad(r *Repo, why string) *repoLoad {
	ld := &repoLoad{rm: rm, r: r, why: why, at: time.Now(), limit: rm.a.W.Proc.RepoReadTimeout,
		extra: !filesOnly(why) || !r.Loaded || r.Plain, wasPlain: r.Plain, stamp: r.TaskStamp(), tree: rm.treeFiles()}
	hints := r.TakeHints()
	if f := FilesOf(r); f.Loaded || f.Loading {
		ld.inc = ld.tree.startTreeDiff(r, hints)
	}
	if !ld.extra && r.Err == nil {
		ld.prev, ld.paths = r.Status, hintStatusPaths(hints)
	}
	return ld
}

// read 在后台读。读 git 的几条命令有时限；仓库移除、切工作区照样跟着 r.Ctx() 取消。
func (ld *repoLoad) read() (rr repoRead, err error) {
	r := ld.r
	ctx, cancel := context.WithTimeout(r.Ctx(), ld.limit)
	defer cancel()
	treeDone := make(chan struct{})
	if ld.inc != nil { // 和下面读状态一起跑，同一个时限：它问的 git 卡住了也杀掉
		core.Spawn(func() { ld.tree.runTreeDiff(ctx, ld.inc, r.Root); close(treeDone) })
	}
	// 普通文件夹每次先看一眼是不是 git init 了；仓库读状态失败再看是不是 .git 没了（或本来就不是仓库）
	var dirs chan dirLists
	if rr.plain = ld.wasPlain && git.NotRepo(r.Root); !rr.plain {
		rr.RefreshResult, dirs, err = ld.readGit(ctx)
		switch {
		case err == nil && ld.extra:
			rr.wts = buildWtList(r.Root, rr.Worktrees, rr.CommitTimes, rr.WorktreeErr)
		case err == nil || r.Ctx().Err() != nil:
		case ctx.Err() != nil:
			err = errors.New(i18n.Tn("读仓库状态超过 %d 秒没读完，停下了（git 卡住了？）", int((ld.limit+time.Second-1)/time.Second)))
		case git.NotRepo(r.Root):
			rr.plain, err = true, nil
		}
		if err != nil || rr.plain {
			rr.RefreshResult = git.RefreshResult{Status: rr.Status}
		}
	}
	if rr.stamp = tasks.Stamp(r.Root); rr.stamp != ld.stamp { // 任务：那几个文件变了才重扫
		var terr error
		if rr.tasks, terr = tasks.Scan(r.Root); terr != nil {
			log.Printf("认 %s 的任务: %v", r.Root, terr)
		}
	}
	if ld.inc != nil {
		rr.inc = ld.waitTree(ctx, treeDone)
	}
	rr.dirs, rr.late = waitDirs(dirs)
	return rr, err
}

// readGit 读状态（和 extra 时别的那几样）；有未跟踪目录时另外列里面的文件，和元数据一起跑，结果从 dirs 交回来。
func (ld *repoLoad) readGit(ctx context.Context) (res git.RefreshResult, dirs chan dirLists, err error) {
	list := func(st git.Status) {
		if !st.HasDirs() {
			return
		}
		ch := make(chan dirLists, 1)
		dirs = ch
		core.Spawn(func() {
			ctx, cancel := context.WithTimeout(ld.r.Ctx(), ld.limit)
			defer cancel()
			ch <- listDirs(ctx, ld.r, st)
		})
	}
	if len(ld.paths) == 0 {
		res, err = git.ReadRefresh(ctx, ld.r.Root, ld.extra, list)
		return res, dirs, err
	}
	res.Status, err = git.ReadStatusPaths(ctx, ld.r.Root, ld.prev, ld.paths)
	if err == nil {
		list(res.Status)
	}
	return res, dirs, err
}

// waitTree 等文件树那一半，也只等到时限：对磁盘的那几步（lstat、读目录）取消不了，卡住的卷上会一直不回来。那样 Loading
// 永远不清，之后监听、⌘R、切回窗口来的刷新全在开头返回。到点没回来的不要了（它还在写 ld.inc，不能再读），换一个"整棵读"。
func (ld *repoLoad) waitTree(ctx context.Context, done chan struct{}) *treeDiff {
	select {
	case <-done:
		return ld.inc
	case <-ctx.Done():
	}
	select {
	case <-done: // 两个一起到的算读完了
		return ld.inc
	default:
	}
	if ld.r.Ctx().Err() == nil {
		log.Printf("读 %s 的文件树变化超过 %v 没读完，改成整棵读", ld.r.Root, ld.limit)
	}
	return ld.tree.fullTreeDiff(ld.inc)
}

// apply 把读到的贴上去（主线程），让各模块跟上；读的时候又来过一次的接着再读一遍。
func (ld *repoLoad) apply(rr repoRead, err error) {
	rm, r := ld.rm, ld.r
	if r.Gone() { // 读的时候移除了仓库、切了工作区（scope 取消也在这里返回）
		r.Loading = false
		return
	}
	if rr.stamp != ld.stamp {
		r.SetTasks(rr.tasks, rr.stamp)
		rm.a.Ws.taskVer++
	}
	if err != nil && (r.Err == nil || r.Err.Error() != err.Error()) {
		log.Printf("读 %s 的状态: %v", r.Root, err) // 同一个错只记一次
	}
	took := time.Since(ld.at)
	dt := refreshDelta{first: !r.Loaded, extra: ld.extra, failed: err != nil, plain: rr.plain, wts: rr.wts, inc: rr.inc, dirtyRow: uncommittedRow(r)}
	r.Loading, r.Loaded, r.LoadedAt = false, true, time.Now()
	st := rr.Status
	if rr.late != nil {
		st.DirFiles, st.DirMore = keepDirs(r.Status, st)
		rm.lateDirs(r, rr.late)
	} else {
		st.DirFiles, st.DirMore = rr.dirs.files, rr.dirs.more
	}
	dt.moved = !dt.first && err == nil && r.Err == nil && !rr.plain && r.Status.Branch != st.Branch
	prevHead := r.Extra.Head
	r.Status, r.Err = st, err
	if err != nil {
		r.Status = git.Status{}
	}
	if ld.extra || err != nil || rr.plain {
		r.Branches, r.Tags, r.Extra = rr.Branches, rr.Tags, rr.Extra
	}
	dt.checkBase = dt.first || err != nil || rr.plain || ld.why == WhyFileOp || (ld.extra && r.Extra.Head != prevHead)
	rm.afterRefresh(r, dt)
	if again := r.Again(); again != "" {
		r.SetAgain("")
		rm.RefreshRepo(r, again)
	}
	if dt.first {
		rm.readyStatus(r, took)
	}
}
