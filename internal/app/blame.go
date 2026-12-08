package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
)

// blame 装订线（⌃⌘B）：文件、历史版本标签左边一列，连着几行是同一次提交改的就归成一段，标出是谁、什么时候、哪次提交。
// 只读（git blame --porcelain），按标签开关，不进 state.json。界面在 ui/blame.go。
// 还有行内 blame（设置 Git 页，所有标签一起开关）：光标所在行的行尾淡淡一句谁、什么时候、哪次提交，读的是同一份。

// blameMaxHistPages 是在历史里找 blame 的那次提交时最多往下多读几页。
const blameMaxHistPages = 3

// CanBlame 是这个标签能开 blame：Git 仓库里的文件或历史版本（读好了、不是图片、二进制和大文件）。
func (hm HistMod) CanBlame(d *docs.Doc) bool {
	if d == nil || d.Root == "" || d.Rel == "" || d.Buf == nil || d.Image != nil || d.Info != "" || d.Big || d.Hex {
		return false
	}
	if !d.WholeFile() {
		return false
	}
	r := hm.a.RepoFor(d.Root)
	return r != nil && !r.Plain
}

// ToggleBlame 开关当前标签的 blame 装订线。
func (hm HistMod) ToggleBlame() { hm.ToggleDocBlame(hm.edTabs().CurrentDoc()) }

// ToggleDocBlame 开关 d 的 blame 装订线（编辑器右键的那一项不一定是当前标签）。关掉时（行内、状态栏的也没开）扔掉读好的（再开重读）。
func (hm HistMod) ToggleDocBlame(d *docs.Doc) {
	if !hm.CanBlame(d) {
		return
	}
	b := BlameOf(d)
	b.Show = !b.Show
	if !hm.wantBlame(d) {
		dropBlame(d)
	}
}

// wantBlame 是 d 要读 blame：开着装订线，或者是文件标签、开着行内或状态栏 blame。
func (hm HistMod) wantBlame(d *docs.Doc) bool {
	return BlameOf(d).Show || hm.lineBlameOn() && d.IsFile()
}

// lineBlameOn 是要写光标所在行的 blame：行内的或状态栏的（默认都开）。
func (hm HistMod) lineBlameOn() bool {
	s := &hm.a.W.Shared.Settings
	return !s.NoInlineBlame || !s.NoBlameStatus
}

func dropBlame(d *docs.Doc) {
	b := BlameOf(d)
	b.Blame, b.Err, b.For, b.inCache = nil, "", BlameKey{}, inlineBlameCache{}
}

// ToggleInlineBlame 开关行内 blame（命令面板、视图菜单、编辑器右键；和设置 Git 页那一项是同一个，所有窗口一起）。
func (hm HistMod) ToggleInlineBlame() {
	hm.a.W.Shared.Settings.NoInlineBlame = !hm.a.W.Shared.Settings.NoInlineBlame
	hm.prefs().SettingsChanged()
}

// dropInlineBlames 在关掉行内和状态栏 blame 后扔掉没开装订线的标签读好的 blame（设置改了之后调）。行尾那一条下一帧画它的时候拿掉（SyncInlineBlame）。
func (hm HistMod) dropInlineBlames() {
	for _, d := range hm.edTabs().AllDocs() {
		if b := BlameOf(d); !hm.wantBlame(d) && (b.Blame != nil || b.Err != "") {
			dropBlame(d)
		}
	}
}

// inlineBlameMax 是行内 blame 里提交摘要最多几个字，再长截断加"…"。
const inlineBlameMax = 60

// SyncInlineBlame 每帧画编辑器前调：键盘所在（current）的文件标签、开着行内或状态栏 blame 时按需读 blame
// （状态栏那一条是 LineBlame）。开着行内的在光标所在行（多光标是最新的那个，和状态栏的行列一样）的行尾放一条"作者，多久前 · 摘要"。别的标签、关掉了、
// 改了没存或正在重读（行号可能对不上，免得说错人）、读不了、太大都不放（装订线那边有说明）。
// 界面（ui/gedfile.go）照 d.BlameInlay 画。
func (hm HistMod) SyncInlineBlame(d *docs.Doc, current bool) {
	var in text.Inlay
	if current && hm.lineBlameOn() && d.IsFile() && hm.CanBlame(d) {
		hm.EnsureBlame(d)
		if !hm.a.W.Shared.Settings.NoInlineBlame {
			in = inlineBlame(d)
		}
	}
	BlameOf(d).Inlay = in
}

// LineBlame 是 d 光标所在行最后是哪次提交改的；没读好、正在重读、改了没保存（行号可能对不上，免得说错人）时为 nil。
func LineBlame(d *docs.Doc) *git.BlameCommit {
	st := BlameOf(d)
	if st.Blame == nil || st.Loading || d.Buf == nil || d.Modified() {
		return nil
	}
	line := d.CaretPos().Line
	if line < 0 || line >= len(st.Blame.Lines) {
		return nil
	}
	return st.Blame.Commits[st.Blame.Lines[line].Hash]
}

// StatusBlame 是状态栏给 d 写的那次提交（设置"状态栏 blame"，默认开）；关着、是预览、没有时为 nil。
func (hm HistMod) StatusBlame(d *docs.Doc) *git.BlameCommit {
	if hm.a.W.Shared.Settings.NoBlameStatus || d.Preview || !hm.CanBlame(d) {
		return nil
	}
	return LineBlame(d)
}

// inlineBlame 是 d 光标所在行行尾的那一条；Text 为空 = 不放。
// 按 (b, line, 分钟桶, 语言) 缓存格式化结果，避免每帧重算相对时间和分配字符串。
func inlineBlame(d *docs.Doc) text.Inlay {
	st := BlameOf(d)
	b := st.Blame
	if b == nil || st.Loading || BlameStale(d) {
		return text.Inlay{}
	}
	line := d.CaretPos().Line
	if line < 0 || line >= len(b.Lines) {
		return text.Inlay{}
	}
	minute := time.Now().Unix() / 60
	locale := i18n.Locale()
	if st.inCache.b != b || st.inCache.line != line || st.inCache.minute != minute || st.inCache.locale != locale {
		cm := LineBlame(d)
		if cm == nil {
			st.inCache = inlineBlameCache{b: b, line: line, minute: minute, locale: locale}
			return text.Inlay{}
		}
		txt := i18n.T("未提交的改动")
		if !cm.Uncommitted() {
			sum := []rune(cm.Summary)
			if len(sum) > inlineBlameMax {
				sum = append(sum[:inlineBlameMax], '…')
			}
			txt = cm.Author + i18n.Comma() + git.Ago(cm.Time) + " · " + string(sum)
		}
		// 和行里的字隔开四个空格；不能有 Tab（编辑器按制表位排，宽度会跟着列变）
		txt = "    " + strings.Map(func(r rune) rune {
			if r == '\t' || r == '\n' || r == '\r' {
				return ' '
			}
			return r
		}, txt)
		st.inCache = inlineBlameCache{b: b, line: line, minute: minute, locale: locale, text: txt}
	}
	if st.inCache.text == "" {
		return text.Inlay{}
	}
	return text.Inlay{Offset: d.Buf.Snapshot().LineEnd(line), Text: st.inCache.text}
}

// blameKey 是这个标签现在的内容算 blame 该用的那一版：重读、保存（缓冲区版本变了）、提交或切分支（HEAD 变了）都不一样。
func blameKeyOf(r *Repo, d *docs.Doc) BlameKey {
	k := BlameKey{Gen: d.Gen.Count(), Ver: d.Buf.Version()}
	if d.IsFile() {
		k.Head = r.Extra.Head
	}
	return k
}

// BlameStale 是装订线上画的 blame 对不上现在的内容：改了没保存（行号可能错开）。
func BlameStale(d *docs.Doc) bool {
	return BlameOf(d).Blame != nil && d.Modified()
}

// BlameDim 是装订线要画淡：上面那份 blame 对不上现在的内容——改了没保存（BlameStale），或者保存了、提交了、切了分支，
// 正按新的一版重读、画的还是上一版的（行可能错开，说的人可能不对）。读回来就不淡了。
func BlameDim(d *docs.Doc) bool {
	st := BlameOf(d)
	return st.Blame != nil && (st.Loading || d.Modified())
}

// EnsureBlame 在开着 blame（装订线或行内）的标签上按需（重）读：界面每帧画装订线前、SyncInlineBlame 里调。改了没保存时不重读（git blame 读的是
// 磁盘上的那份），接着用上一次的、画淡一点；一次都还没读过（改着的时候才打开）就先读磁盘上的那份。
// 没开装订线（只为光标所在行那一条）的是自动读的：等 lineBlameDelay，这期间换到别的标签就不读了，读着的也停掉；
// 仓库还没读好、没跟踪的文件、改了没保存的（反正不写）不读。
func (hm HistMod) EnsureBlame(d *docs.Doc) {
	st := BlameOf(d)
	if !hm.wantBlame(d) || d.Loading || st.Loading || !hm.CanBlame(d) {
		return
	}
	dirty := d.Modified()
	if dirty && st.For != (BlameKey{}) {
		return
	}
	r := hm.a.RepoFor(d.Root)
	auto := !st.Show
	if auto && (dirty || !r.Loaded || ChangedIn(r, d.Rel) == '?') {
		return
	}
	key := blameKeyOf(r, d)
	if dirty {
		key.Ver = 0 // 读的是磁盘上的，不是这一版：存了以后要重读
	}
	if key == st.For {
		return
	}
	st.For = key
	if d.Buf.Len() > git.BlameMaxBytes || d.Buf.LineCount() > git.BlameMaxLines {
		st.Blame, st.Err = nil, blameErrText(git.ErrBlameTooBig)
		return
	}
	st.Loading = true
	root, commit, rel := r.Root, d.Commit, d.Rel
	apply := func(b *git.Blame, err error) {
		st.Loading = false
		if r.Gone() || !hm.wantBlame(d) || errors.Is(err, git.ErrCanceled) || errors.Is(err, context.Canceled) {
			st.For = BlameKey{} // 没留下结果：再要的时候重读
			return
		}
		if err != nil {
			st.Blame, st.Err = nil, blameErrText(err)
			return
		}
		st.Blame, st.Err = b, ""
	}
	if !auto {
		core.Go(repoScope(hm.a, r), func(ctx context.Context) (*git.Blame, error) {
			return git.ReadBlame(ctx, root, commit, rel)
		}, apply)
		return
	}
	run := &hm.a.Ws.Hist.lineBlame
	if run.st != nil { // 顶掉上一个标签还没读完的：它的 apply 不会来了，回到没读过，切回去再读
		run.st.Loading, run.st.For = false, BlameKey{}
	}
	run.st = st
	scope := repoScope(hm.a, r)
	n, ctx := run.latest.NextCtx(scope.Ctx)
	// 不用 GoLatest：仓库移除时它不回调，标签会一直停在"正在读"
	core.Go(core.Scope{Ctx: ctx, Up: scope.Up}, func(ctx context.Context) (*git.Blame, error) {
		select {
		case <-ctx.Done():
			return nil, git.ErrCanceled
		case <-time.After(lineBlameDelay):
		}
		return git.ReadBlame(ctx, root, commit, rel)
	}, func(b *git.Blame, err error) {
		if !run.latest.Is(int(n)) {
			return // 顶掉的：状态在顶掉的时候收拾过了
		}
		run.latest.Cancel()
		run.st = nil
		apply(b, err)
	})
}

// lineBlameDelay 是只为光标所在行读 blame 时先等多久：在文件树、标签之间快速翻的时候不给每个文件都跑一遍 git blame。
const lineBlameDelay = 250 * time.Millisecond

// lineBlameRun 是窗口里正在为光标所在行读的那一个（同时只读一个，换了标签顶掉上一个）。
type lineBlameRun struct {
	latest core.Latest
	st     *BlameState // 在读的那个标签的；nil 没有在读
}

// blameErrText 是读不了 blame 时装订线顶上的说明。
func blameErrText(err error) string {
	msg := err.Error()
	switch {
	case errors.Is(err, git.ErrBlameTooBig):
		return i18n.Tf("文件太大（超过 %d MB 或 %d 行），不算 blame", git.BlameMaxBytes>>20, git.BlameMaxLines)
	case strings.Contains(msg, "no such path"), strings.Contains(msg, "no such ref"):
		return i18n.T("这个文件还没提交过，没有 blame")
	}
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	return i18n.Tf("读 blame 失败：%s", msg)
}

// BlameCommits 是 blame 里有几次提交（不算还没提交的改动）。
func BlameCommits(b *git.Blame) int {
	n := len(b.Commits)
	if b.Commits[git.ZeroHash] != nil {
		n--
	}
	return n
}

// ShowInHistory 在右栏"当前仓库"的历史里选中、展开这次提交（单击 blame 的一段）。还没读到就往下多读几页
// （最多 blameMaxHistPages 页），还没有就说一声。
func (hm HistMod) ShowInHistory(r *Repo, hash string) {
	hm.a.UseRepo(r)
	if hm.a.W.Lay.HistAll || !hm.a.W.Lay.RightBar {
		hm.a.W.Lay.HistAll, hm.a.W.Lay.RightBar = false, true
		hm.a.MarkDirty()
	}
	h := HistOf(r)
	h.want.hash, h.want.left = hash, blameMaxHistPages
	if !h.Loaded && !h.Loading {
		hm.LoadHistory(r, true)
		return
	}
	hm.findWanted(r)
}

// findWanted 接着找 ShowInHistory 要的那次提交：读完一页历史后也调。
func (hm HistMod) findWanted(r *Repo) {
	h := HistOf(r)
	if h.want.hash == "" || h.Loading {
		return
	}
	if i := slices.IndexFunc(h.Commits, func(c git.Commit) bool { return c.Hash == h.want.hash }); i >= 0 {
		h.want.hash = ""
		setHistSel(r, i, -1)
		hm.ExpandCommit(r, i)
		hm.win().ListDo(ListHistory, ScrollIntoView, h.Sel)
		return
	}
	if h.Err != nil || h.Done || h.want.left <= 0 {
		h.want.hash = ""
		if h.Err == nil {
			hm.a.Ws.Toast = i18n.T("这次提交太早，历史里没读到")
		}
		return
	}
	h.want.left--
	hm.LoadHistory(r, false)
}

// blamePath 是这个文件在那次提交里的路径（改过名时和标签上的不一样）。
func blamePath(d *docs.Doc, c *git.BlameCommit) string {
	if c.Path != "" {
		return c.Path
	}
	return d.Rel
}

// BlameDiff 打开这次提交里这个文件的 diff（blame 一段的右键菜单）。第一次加进来的文件是新增。
func (hm HistMod) BlameDiff(d *docs.Doc, c *git.BlameCommit) {
	r := hm.a.RepoFor(d.Root)
	if r == nil || c.Uncommitted() {
		return
	}
	ch := git.Change{Kind: git.InCommit, Commit: c.Hash, Parent: c.Previous, Path: blamePath(d, c), Code: 'M'}
	switch {
	case c.Previous == "":
		ch.Code = 'A'
	case c.PrevPath != "" && c.PrevPath != ch.Path:
		ch.Code, ch.Orig = 'R', c.PrevPath
	}
	hm.edOpen().OpenDiff(r, ch, true)
}

// BlamePrevious 只读地打开这一段改之前的那一版（blame 一段的右键菜单"查看上一版"）；第一次加进来的没有上一版。
func (hm HistMod) BlamePrevious(d *docs.Doc, c *git.BlameCommit) {
	r := hm.a.RepoFor(d.Root)
	if r == nil || c.Uncommitted() || c.Previous == "" {
		return
	}
	rel := c.PrevPath
	if rel == "" {
		rel = blamePath(d, c)
	}
	hm.edOpen().OpenVersion(r, git.Change{Kind: git.InCommit, Commit: c.Previous, Path: rel, Code: 'M'})
}

// CopyBlameHash 把这次提交的完整哈希复制到剪贴板。
func (hm HistMod) CopyBlameHash(c *git.BlameCommit) {
	hm.a.W.Proc.CopyText(c.Hash)
	hm.a.Ws.Toast = i18n.Tf("已复制 %s", c.Short)
}

// hideBlame 关掉 d 的行内 blame（换成十六进制视图时）。
func (hm HistMod) hideBlame(d *docs.Doc) { BlameOf(d).Show = false }

// inlineBlameCache 缓存最近一次格式化出的行内 blame 文本，按 (blame, 行号, 分钟桶, 语言) 命中。
type inlineBlameCache struct {
	b      *git.Blame
	line   int
	minute int64
	locale string
	text   string
}

// BlameState 是一个标签的 blame（装订线和行内），挂在标签上（docs.Ext，标签关了一起丢），不进 state.json。
type BlameState struct {
	Show    bool       // 开着装订线（⌃⌘B）
	Blame   *git.Blame // 读好的；nil 为还没读或读不了
	Err     string     // 读不了的说明（太大、还没提交过、git 报的错）
	For     BlameKey   // Blame / Err 是哪一版内容的；和现在的不一样、又没有改了没存时重读
	Loading bool
	Inlay   text.Inlay       // 行内 blame 现在交给编辑器的那一条；Text 为空 = 没放
	inCache inlineBlameCache // 行内 blame 文本缓存
}

// BlameKey 是 blame 算的是哪一版：第几次（重）读、缓冲区的版本（保存后变了要重算）、仓库的 HEAD（提交、切分支后重算）。
type BlameKey struct {
	Gen  int
	Ver  uint64
	Head string
}

func blameExtKey() docs.ExtKey[BlameState] { return docs.ExtKey[BlameState]{Name: "app.blame"} }

// BlameOf 是 d 的 blame 状态，没有就建一个。
func BlameOf(d *docs.Doc) *BlameState { return docs.Ext(d, blameExtKey()) }
