package app

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是克隆仓库（gaps 2.9）：对话框填地址、放到哪、目录名，git clone --progress 在父目录里跑（git.RunStream，
// stderr 一段一段读进度），侧栏文件页顶上一行占位（转圈、进度字、✕、细进度条），状态栏和空工作区的主区也写着；
// 克隆完加进列表（空工作区时把它当工作区打开，CloneOpens）。
// 克隆不是哪个仓库的 Op（仓库还没有），跟着窗口走（a.Clones）；凭据提示和超时钟同写命令（askpass.go）。

// Clone 是一个正在跑的克隆。
type Clone struct {
	URL    string
	Parent string // 父目录（git 在这里跑）
	Name   string // 目录名
	Dest   string // Parent/Name
	Sub    bool   // --recurse-submodules
	Text   string // 进度，如"接收对象 45%"
	Pct    int    // 这一段的百分比，没有为 -1

	cancel  context.CancelFunc
	existed bool // 开始前那里就有东西（空目录、断了的符号链接），或者看不出来：失败、取消时不删
	ask     *askOwner
	ws      core.Scope   // 发起克隆时的工作区作用域：切工作区后不再改新工作区状态
	from    *CloneDialog // 填好的对话框：失败了能回到它（Ending.Again）
}

// CloneDialog 是"克隆仓库"对话框（a.CloneDlg）。
type CloneDialog struct {
	URL       string
	Parent    string
	Name      string
	Sub       bool
	Prefilled bool // 地址是从剪贴板填的（mygo 的输入框没有"打开时全选"，光标在末尾）

	auto   string // 上次从地址推出来的目录名
	edited bool   // 用户改过目录名：不再跟着地址变

	probe   cloneProbe  // 后台看到的（cloneProbed）
	asked   cloneProbe  // 最后一次叫后台看的（只有 parent、dest、at）
	probing core.Latest // 只认最后一次
}

// cloneProbe 是后台看过的"放到"目录和会克隆到的目录：画对话框不碰磁盘（挂死的网络卷、十几万个文件的目录都不卡界面）。
type cloneProbe struct {
	parent, dest string
	at           time.Time // 什么时候叫的
	parentWhy    string    // parent 为什么不能用；空是能用（parentState）
	parentNew    bool      // parent 还没有，克隆时会新建
	destFree     bool      // dest 不在，或者是空目录
}

// cloneProbeEvery 是对话框开着、填的没变时多久再看一次磁盘（别处建了、删了目录）。
const cloneProbeEvery = 2 * time.Second

var reGitURL = regexp.MustCompile(`^(https?://|ssh://|git://|file://|[\w.-]+@[\w.-]+:)`)

// LooksGitURL 是 s 像一个 git 地址（打开对话框时剪贴板里的才预填）：一行、没有空白，协议头或 user@host: 开头，或者以 .git 结尾。
func LooksGitURL(s string) bool {
	if s == "" || len(s) > 2048 || strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	return reGitURL.MatchString(s) || strings.HasSuffix(s, ".git")
}

var reCloneCmd = regexp.MustCompile(`^(?:\$\s*)?git\s+clone\s`)

// cloneAddr 是 s 里的仓库地址：s 是整条 git clone 命令（网页、说明里复制来的）时是里面的地址，是 GitHub / GitLab 的网页时是
// 那个仓库的（git.RepoOfPage）；都不是就是 s 自己，去掉两头的空白。
func cloneAddr(s string) string {
	s = strings.TrimSpace(s)
	if reCloneCmd.MatchString(s) {
		for _, f := range strings.Fields(s) {
			if f = strings.Trim(f, `"'`); LooksGitURL(f) {
				s = f
				break
			}
		}
	}
	return git.RepoOfPage(s)
}

// CloneName 是地址对应的目录名（git clone 不给目录名时用的那个）：最后一段去掉尾部的 / 和 .git；推不出为空。
func CloneName(u string) string {
	s := strings.TrimSpace(u)
	if i := strings.IndexAny(s, "?#"); i >= 0 && strings.Contains(s, "://") {
		s = s[:i]
	}
	s = strings.TrimRight(s, "/")
	s = strings.TrimSuffix(s, ".git")
	s = strings.TrimRight(s, "/")
	if i := strings.LastIndexAny(s, "/:"); i >= 0 {
		s = s[i+1:]
	}
	if s == "" || s == "." || s == ".." || strings.HasPrefix(s, "-") {
		return ""
	}
	return s
}

var (
	reCloneStage = regexp.MustCompile(`^(?:remote: )?(Counting objects|Compressing objects|Enumerating objects|Receiving objects|Resolving deltas|Updating files|Checking out files):\s*(?:(\d+)%)?`)
	reCloneSub   = regexp.MustCompile(`^Submodule '([^']+)'`)
)

// CloneProgress 把 git clone --progress 的一段 stderr 换成占位行上的字和百分比（LC_ALL=C，英文的）；认不出的 ok 为 false。
func CloneProgress(s string) (text string, pct int, ok bool) {
	if strings.HasPrefix(s, "Cloning into ") {
		return i18n.T("连接中…"), -1, true
	}
	if m := reCloneSub.FindStringSubmatch(s); m != nil {
		return i18n.Tf("子模块 %s", m[1]), -1, true
	}
	m := reCloneStage.FindStringSubmatch(s)
	if m == nil {
		return "", 0, false
	}
	switch m[1] {
	case "Receiving objects":
		text = i18n.T("接收对象")
	case "Resolving deltas":
		text = i18n.T("解析差异")
	case "Updating files", "Checking out files":
		text = i18n.T("检出文件")
	default:
		text = i18n.T("整理对象")
	}
	pct = -1
	if m[2] != "" {
		pct, _ = strconv.Atoi(m[2])
		text += " " + m[2] + "%"
	}
	return text, pct, true
}

// OpenClone 打开克隆对话框：剪贴板里有仓库地址（cloneAddr）就预填，放到 cloneParent。
func (om OpsMod) OpenClone() {
	d := &CloneDialog{Parent: files.Tilde(om.cloneParent())}
	if s := cloneAddr(om.a.W.Proc.ReadClipboard()); LooksGitURL(s) {
		d.URL, d.Prefilled = s, true
	}
	d.Sync()
	om.a.Win().ShowDialog(d)
}

// CloneDlg 是开着的克隆对话框，没开为 nil。
func (om OpsMod) CloneDlg() *CloneDialog { return Top[*CloneDialog](om.a) }

// CloneOpens 是克隆好了就在这个窗口打开：空工作区没有可以加进去的列表。
func (om OpsMod) CloneOpens() bool { return om.a.Ws.WsPath == "" }

// cloneParent 是"放到"先填的：上次克隆的目录，没有就第一个仓库旁边；空工作区里是最近的工作区旁边。都没有才是家目录。
func (om OpsMod) cloneParent() string {
	if p := om.a.W.Shared.CloneDir; p != "" && isDir(p) {
		return p
	}
	for _, r := range om.a.Ws.Repos {
		if p := filepath.Dir(r.Root); isDir(p) {
			return p
		}
	}
	if ps := om.a.Space().openable(); om.CloneOpens() && len(ps) > 0 {
		return filepath.Dir(ps[0])
	}
	home, _ := os.UserHomeDir()
	return home
}

// ChooseCloneParent 弹系统的选目录对话框选"放到"（对话框里的"选择…"）；对话框会阻塞，所以在 goroutine 里开。
func (om OpsMod) ChooseCloneParent() {
	d := om.CloneDlg()
	if d == nil {
		return
	}
	def := typedPath(strings.TrimSpace(d.Parent))
	openDialog(om.a, om.a.W.Win, mygo.OpenDialogOptions{
		Title:       i18n.T("克隆到"),
		Message:     i18n.T("选克隆下来的仓库放在哪个目录里"),
		ButtonLabel: i18n.T("选择"),
		DefaultPath: def,
		Directory:   true,
	}, func(paths []string) {
		if om.a.Win().Shown(d) {
			d.Parent = files.Tilde(paths[0])
		}
	})
}

// Sync 每帧调：用户没改过目录名就跟着地址推；改过（和上次推的不一样了）就不再动它。
func (d *CloneDialog) Sync() {
	if d.Name != d.auto {
		d.edited = true
	}
	if !d.edited {
		d.auto = CloneName(d.Addr())
		d.Name = d.auto
	}
}

// Addr 是会拿去克隆的地址：框里贴的是整条命令、网页时是里面的仓库（cloneAddr）。框里的字不动，打到一半的不该自己变。
func (d *CloneDialog) Addr() string { return cloneAddr(d.URL) }

// Dest 是会克隆到的目录（绝对路径，~ 展开）；父目录或目录名空时为空。
func (d *CloneDialog) Dest() string {
	parent, name := typedPath(strings.TrimSpace(d.Parent)), strings.TrimSpace(d.Name)
	if parent == "" || name == "" {
		return ""
	}
	return filepath.Join(parent, name)
}

// Command 是会跑的命令，带着克隆到的整个目录（家目录写成 ~）；还没填的写成 …。
func (d *CloneDialog) Command() string {
	s := "git clone"
	if d.Sub {
		s += " --recurse-submodules"
	}
	return s + " " + cmp.Or(RedactURL(d.Addr()), "…") + " " + cmp.Or(files.Tilde(d.Dest()), "…")
}

// cloneProbed 是 d 里填的父目录、目标目录后台看到的样子；known 为 false 是还没看过（这一帧刚改）。
// 填的变了、或者上次看过了 cloneProbeEvery 就叫后台再看（看完刷一帧）；再看的时候先给上次的。
func (om OpsMod) cloneProbed(d *CloneDialog) (p cloneProbe, known bool) {
	parent, dest := typedPath(strings.TrimSpace(d.Parent)), d.Dest()
	same := d.asked.parent == parent && d.asked.dest == dest
	busy := same && !d.probe.at.Equal(d.asked.at)
	if !same || !busy && time.Since(d.asked.at) > cloneProbeEvery {
		q := cloneProbe{parent: parent, dest: dest, at: time.Now()}
		d.asked = q
		core.GoLatest(&d.probing, wsScope(om.a), func(context.Context) (cloneProbe, error) {
			if q.parent != "" {
				q.parentNew, q.parentWhy = parentState(q.parent)
			}
			q.destFree = q.dest != "" && emptyOrMissing(q.dest)
			return q, nil
		}, func(q cloneProbe, _ error) { d.probe = q })
	}
	return d.probe, !d.probe.at.IsZero() && d.probe.parent == parent && d.probe.dest == dest
}

// CloneMakes 是"放到"的目录还没有，克隆时会新建。
func (om OpsMod) CloneMakes() bool {
	d := om.CloneDlg()
	if d == nil {
		return false
	}
	p, known := om.cloneProbed(d)
	return known && p.parentNew
}

// CloneErrs 是对话框里的红字：父目录不能用（还没有的会新建，CloneMakes）、目录名不合法 / 已经有了而且不空 / 正在往那里克隆。空的不算错（按钮灰着就行）。
// 磁盘上的样子是后台看的（cloneProbed）：还没看过的先不报。
func (om OpsMod) CloneErrs() (parentErr, nameErr string) {
	d := om.CloneDlg()
	if d == nil {
		return
	}
	parent, name := typedPath(strings.TrimSpace(d.Parent)), strings.TrimSpace(d.Name)
	p, known := om.cloneProbed(d)
	if known {
		parentErr = p.parentWhy
	}
	switch {
	case name == "":
	case strings.ContainsAny(name, "/\\") || name == "." || name == "..":
		nameErr = i18n.T("目录名里不能有 /")
	case parentErr != "" || parent == "":
	case slices.ContainsFunc(om.a.Ws.Net.Clones, func(c *Clone) bool { return c.Dest == d.Dest() }):
		nameErr = i18n.T("正在往这个目录克隆")
	case known && !p.destFree:
		nameErr = i18n.T("已经有这个目录了，而且不是空的")
	}
	return
}

// CloneReady 是能不能点"克隆"。磁盘还没看过的不算错：git clone 自己也不往不空的目录里克隆。
func (om OpsMod) CloneReady() bool {
	d := om.CloneDlg()
	if d == nil {
		return false
	}
	p, n := om.CloneErrs()
	return d.Addr() != "" && d.Dest() != "" && p == "" && n == ""
}

// StartClone 按对话框里填的开始克隆（点了"克隆"或 ⏎）。
func (om OpsMod) StartClone() {
	if !om.CloneReady() {
		return
	}
	d := om.CloneDlg()
	om.a.Win().Dismiss(d)
	cl := &Clone{from: d, URL: d.Addr(), Parent: typedPath(strings.TrimSpace(d.Parent)), Name: strings.TrimSpace(d.Name),
		Dest: d.Dest(), Sub: d.Sub, Text: i18n.T("连接中…"), Pct: -1}
	args := []string{"clone", "--progress"}
	if cl.Sub {
		args = append(args, "--recurse-submodules")
	}
	args = append(args, "--", cl.URL, cl.Name)
	ctx, cancel := context.WithCancel(context.Background())
	cl.cancel = cancel
	ws := wsScope(om.a)
	cl.ws = ws
	up := om.a.W.Update
	cl.ask = om.askRegister(nil, cl.Name, up)
	env := askEnv(cl.ask)
	om.a.Ws.Net.Clones = append(om.a.Ws.Net.Clones, cl)
	core.Spawn(func() { // 不用 core.Go：一路推进度要回主线程好几次
		_, err := os.Lstat(cl.Dest) // 后台看：卷挂死了不卡界面（只在这个 goroutine 里读写 existed）
		cl.existed = !errors.Is(err, fs.ErrNotExist)
		made, err := makeDirs(cl.Parent) // git 在父目录里跑，得先有它
		var out string
		var last time.Time
		progress := func(s string) {
			text, pct, ok := CloneProgress(s)
			if !ok || time.Since(last) < 100*time.Millisecond { // 进度一秒最多推 10 次
				return
			}
			last = time.Now()
			up(func() {
				if ws.Alive() {
					cl.Text, cl.Pct = text, pct
				}
			})
		}
		if err == nil {
			out, err = git.RunStream(ctx, cl.Parent, env, cl.ask.keep, progress, args...)
		}
		cancel()
		// 开始前没有的目录是这次克隆建的：失败、取消都不留半个仓库（git 自己一般也会删）。看过之后别处才建的，git 会这么说
		if err != nil && !cl.existed && !strings.Contains(err.Error(), "already exists and is not an empty directory") {
			os.RemoveAll(cl.Dest)
		}
		if err != nil {
			for _, p := range made { // 为它建的父目录也不留；只删得掉空的
				os.Remove(p)
			}
		}
		up(func() {
			om.askDone(cl.ask)
			om.cloneDone(cl, out, err)
		})
	})
}

// cloneDone 是克隆跑完（主线程）：成功的加进列表并选中，别的同别的命令（report）。
func (om OpsMod) cloneDone(cl *Clone, out string, err error) {
	if !cl.ws.Alive() {
		return
	}
	om.a.Ws.Net.Clones = slices.DeleteFunc(om.a.Ws.Net.Clones, func(c *Clone) bool { return c == cl })
	if cl.ask.canceled && err != nil {
		err = git.ErrCanceled
	}
	cmd := "$ git clone " + RedactURL(cl.URL) + " " + cl.Name
	label := i18n.Tf("克隆 %s", cl.Name)
	om.report(nil, label, cmd, opResult{out: out, err: err}, Ending{Quiet: err == nil, // 做成了的等打开了再说
		Again: func() { om.a.Win().ShowDialog(cl.from) }})
	if err == nil {
		om.a.W.Shared.CloneDir = cl.Parent
		if om.CloneOpens() {
			om.a.MarkDirty()
			om.a.Space().OpenWorkspace(cl.Dest)
			if om.CloneOpens() { // 还没换：有没保存的文件、别的克隆还在跑，正问着
				om.a.Say(i18n.Tf("已克隆 %s", cl.Name))
			} else {
				om.a.Say(i18n.Tf("已克隆并打开 %s", cl.Name))
			}
		} else if err := om.a.Repos().AddRepoDir(cl.Dest); err != nil {
			om.a.Fail(i18n.T("克隆好了，加进列表失败"), err)
		} else {
			om.a.Say(i18n.Tf("已克隆 %s", cl.Name))
		}
	}
	om.a.Space().writesStopped()
}

// cancelClones 取消正在跑的克隆（停掉全部写命令时、关窗口和换工作区时）。
func (om OpsMod) cancelClones() {
	for _, cl := range om.a.Ws.Net.Clones {
		om.CancelClone(cl)
	}
}

// CancelClone 取消一个克隆（占位行的 ✕、右键）：git 的进程组结束，建了一半的目录删掉。
func (om OpsMod) CancelClone(cl *Clone) {
	if cl.cancel != nil {
		cl.cancel()
	}
}

// gitCmdLine 是输出栏里记的那行命令（"$ git remote add origin https://…"）：参数里带密码 / 令牌的地址遮掉。
func gitCmdLine(args []string) string {
	shown := make([]string, len(args))
	for i, a := range args {
		shown[i] = RedactURL(a)
	}
	return "$ git " + strings.Join(shown, " ")
}

// RedactURL 是显示出来的地址（输出栏、日志、悬停提示、菜单、命令预览）：https://user:token@host 里的密码 / 令牌换成 ***。
// 屏幕上的字会进截图、录屏、被辅助功能读出来；要原样的地址（复制、交给 git）用原来那个。
func RedactURL(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.User == nil {
		return s
	}
	if _, ok := u.User.Password(); !ok {
		return s
	}
	u.User = url.UserPassword(u.User.Username(), "***")
	return strings.Replace(u.String(), "%2A%2A%2A", "***", 1)
}

// parentState 是"放到"填的 p 能不能用：已经有的目录；还没有、克隆时会新建的（makes）；不能用的说为什么（why）。
// 往上找到第一个在的看它是什么；没权限写的看不出来，建的时候再说。
func parentState(p string) (makes bool, why string) {
	for q := filepath.Clean(p); ; q = filepath.Dir(q) {
		fi, err := os.Stat(q)
		if err == nil {
			if !fi.IsDir() {
				return false, i18n.T("路径里有一段是文件，不是目录")
			}
			return q != filepath.Clean(p), ""
		}
		_, lerr := os.Lstat(q)
		if lerr == nil || filepath.Dir(q) == "/Volumes" || filepath.Dir(q) == q { // 断了的链接、没接上的硬盘：不是新建能解决的
			return false, i18n.T("没有这个目录")
		}
	}
}

// makeDirs 建出 p 和上面缺的几层；made 是这次建的，里面的在前。没建成的不留。
func makeDirs(p string) (made []string, err error) {
	for q := filepath.Clean(p); ; q = filepath.Dir(q) {
		if _, err := os.Lstat(q); err == nil || q == filepath.Dir(q) {
			break
		}
		made = append(made, q)
	}
	if err := os.MkdirAll(p, 0o755); err != nil {
		for _, q := range made {
			os.Remove(q)
		}
		var pe *fs.PathError
		if errors.As(err, &pe) {
			return nil, humanErr(i18n.Tf("建不了目录 %s：%s", files.Tilde(pe.Path), friendly(err).Error()))
		}
		return nil, err
	}
	return made, nil
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// emptyOrMissing 是 p 不存在，或者是个空目录（git clone 收的两种）。
func emptyOrMissing(p string) bool {
	ents, err := os.ReadDir(p)
	if err != nil {
		_, lerr := os.Lstat(p) // 断了的符号链接算有：git 不往那里克隆
		return errors.Is(lerr, fs.ErrNotExist)
	}
	return len(ents) == 0
}

// typedPath 是框里填的目录：~ 换成家目录（untilde），相对路径按当前目录变成绝对的。
func typedPath(p string) string {
	p = untilde(p)
	if p != "" && !filepath.IsAbs(p) {
		return absPath(p)
	}
	return p
}
