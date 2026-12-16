package app

import (
	"cmp"
	"context"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/core"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/fuzzy"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/highlight"
	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// 这个文件是本地历史：写盘前后各记一份（internal/history 存在状态目录的 history 下），右栏文件历史里
// 和提交按时间混排，比较标签里能恢复；删错的文件从"从本地历史恢复文件…"拿回来。写盘只经 diskWrite 这一个口：
// 保存、全部保存、格式化后保存、自动保存、转成 UTF-8 都走它。应用里的重命名 / 移动（rename）跟着挪。

// PruneDelay 是启动后多久在后台清理一次本地历史（删过期的、超总量的）。
var PruneDelay = 30 * time.Second

// LocalHist 是这个窗口的本地历史；没有状态目录（测试里的 New(ws, "")）是 nil。
func (hm HistMod) LocalHist() *history.Store {
	if hm.a.W.StateDir == "" {
		return nil
	}
	dir := filepath.Join(hm.a.W.StateDir, "history")
	h := &hm.a.W.Proc.shared.hist
	h.Lock()
	defer h.Unlock()
	s := h.stores[dir]
	if s == nil {
		s = history.New(dir)
		h.stores[dir] = s
	}
	return s
}

// keepsHistory 是 abs 记不记本地历史：开着、有状态目录；状态目录里的、.git 下面的、图片、files.exclude 藏掉的不记
// （二进制和太大的由调用方和 Record 挡）。
func (hm HistMod) keepsHistory(abs string) bool {
	if abs == "" || hm.a.W.Shared.Settings.NoLocalHistory || hm.LocalHist() == nil || docs.IsImage(abs) {
		return false
	}
	sep := string(filepath.Separator)
	if strings.HasPrefix(abs, filepath.Clean(hm.a.W.StateDir)+sep) || files.HasDotGit(abs) {
		return false
	}
	if r, rel := hm.a.Ws.repoOfPath(abs); r != nil && hm.tree().excluded(r, rel) {
		return false
	}
	return true
}

// diskWrite 是文件标签写盘的唯一的口：本地历史记下写之前和写进去的那份（recorded；10 s 内连着存的合成一条）。
// d 是 keybindings.json 时重读快捷键。
func (hm HistMod) diskWrite(d *docs.Doc, write func() error) (err error) {
	if d.IsFile() && d.Enc != textenc.Binary {
		err = hm.recorded(d.Abs, history.WhySave, write)
	} else {
		err = write()
	}
	if err == nil {
		hm.prefs().keybindingsSaved(d)
	}
	return err
}

// recorded 用 write 写文件 abs，本地历史跟着记：写之前磁盘上的那份还没记过就先记一条（第一次写、别的程序改过的那份），
// 写成了再记一条 why。这个文件不记本地历史就只写。
func (hm HistMod) recorded(abs, why string, write func() error) error {
	if !hm.keepsHistory(abs) {
		return write()
	}
	if _, err := hm.LocalHist().BeforeWrite(abs); err != nil {
		log.Printf("本地历史：记 %s 写之前的那份：%v", abs, err)
	}
	if err := write(); err != nil {
		return err
	}
	hm.recordLocal(abs, why)
	return nil
}

// recordLocal 把磁盘上 abs 现在的内容记一条 why（非普通文件、太大、读不了的不记），右栏开着它的历史就跟着刷新。
func (hm HistMod) recordLocal(abs, why string) {
	fp, fi, err := files.OpenRegular(abs)
	if err != nil {
		return
	}
	if fi.Size() > history.MaxSnapshot {
		_ = fp.Close()
		return
	}
	data, err := io.ReadAll(io.LimitReader(fp, history.MaxSnapshot+1))
	_ = fp.Close()
	if err == nil && int64(len(data)) > history.MaxSnapshot {
		return
	}
	var (
		es []history.Entry
		ok bool
	)
	if err == nil {
		es, ok, err = hm.LocalHist().RecordEntries(abs, data, why)
	}
	if err != nil {
		log.Printf("本地历史：记 %s：%v", abs, err)
		hm.localChanged(abs)
	} else {
		if ok {
			hm.a.Ws.Hist.localUsage.at = time.Time{}
		}
		hm.applyLocalEntries(abs, es)
	}
	if s := hm.LocalHist(); s.Due() { // 启动后清理过一次、一直开着又记了很多：再清理一次，总量守在上限上
		hm.pruneLocal(s, hm.a.W.Shared.Settings.LocalHistoryDays())
	}
}

// localMoved 跟着应用里的重命名 / 移动（rename，含撤销文件操作时改回去）挪本地历史；dir 是挪的目录。
// 挪在后台（目录的要走遍整个本地历史目录），按排的顺序一次一次做（history.Store.Mover）。右栏的路径模式、
// 本地历史的比较标签马上换到新路径；比较标签左边那份内容挪完了再换过去、重读。
func (hm HistMod) localMoved(oldAbs, newAbs string, dir bool) {
	s := hm.LocalHist()
	if s == nil {
		return
	}
	moved := func(p string) (string, bool) {
		switch {
		case p == oldAbs:
			return newAbs, true
		case dir && strings.HasPrefix(p, oldAbs+string(filepath.Separator)):
			return newAbs + p[len(oldAbs):], true
		}
		return p, false
	}
	pathMode := ""
	if p, ok := moved(hm.a.Ws.Hist.LocalPath); ok {
		hm.a.Ws.Hist.LocalPath, pathMode = p, p
	}
	var tabs []*docs.Doc
	for _, d := range hm.edTabs().AllDocs() {
		if right, ok := moved(d.Compare.Right); ok && IsLocalCompare(d) {
			d.Compare.Right, d.Title = right, localCompareTitle(right, d.Snapshot)
			tabs = append(tabs, d)
		}
	}
	move := s.Mover(oldAbs, newAbs, dir)
	ws := wsScope(hm.a)
	core.Go(ws, func(context.Context) (int, error) { return move() }, func(n int, err error) {
		if !ws.Alive() || errors.Is(err, context.Canceled) {
			return
		}
		if err != nil {
			log.Printf("本地历史：%s 改名成 %s（挪了 %d 个文件的）：%v", oldAbs, newAbs, n, err)
		}
		for _, d := range tabs {
			if !slices.Contains(hm.edTabs().AllDocs(), d) {
				continue
			}
			es := s.Load(d.Compare.Right).Entries
			if i := slices.IndexFunc(es, func(e history.Entry) bool { return e.T == d.Snapshot }); i >= 0 {
				if p, err := s.ContentPath(d.Compare.Right, es[i]); err == nil {
					d.Abs = p
				}
			}
			hm.edTabs().Reload(d)
		}
		if !dir {
			hm.localChanged(newAbs)
		}
		if pathMode != "" && pathMode != newAbs {
			hm.localChanged(pathMode)
		}
	})
}

// startLocalHistory 在启动后 PruneDelay 在后台清理一次：删超过保留天数的条目、超总量的从最早的删起。之后记进来的
// 多了（history.Store.Due）recordLocal 再清理。
func (hm HistMod) startLocalHistory() {
	s := hm.LocalHist()
	if s == nil {
		return
	}
	h := &hm.a.W.Proc.shared.hist
	h.Lock()
	done := h.pruned[s.Dir]
	h.pruned[s.Dir] = true
	h.Unlock()
	if done {
		return
	}
	days := hm.a.W.Shared.Settings.LocalHistoryDays()
	up, ws := hm.a.W.Update, wsScope(hm.a)
	time.AfterFunc(PruneDelay, func() {
		if !ws.Alive() {
			return
		}
		dispatch := func() {
			if ws.Alive() {
				hm.pruneLocal(s, days)
			}
		}
		if up != nil {
			up(dispatch)
		} else {
			dispatch()
		}
	})
}

// pruneLocal 在后台清理一次本地历史（Prune 只在每个目录上短短地拿锁，保存不用等它走完）。删了条目就重读这个窗口里
// 正看着的本地历史，删掉的行不再留着；别的窗口点到删掉的那一条时再重读（OpenLocalCompare）。
func (hm HistMod) pruneLocal(s *history.Store, days int) {
	ws := wsScope(hm.a)
	core.Go(ws, func(context.Context) (int, error) { return s.Prune(days) }, func(n int, err error) {
		if !ws.Alive() {
			return
		}
		if n > 0 || err != nil {
			log.Printf("本地历史：清理了 %d 条（留 %d 天）%v", n, days, cmp.Or[any](err, ""))
		}
		if n > 0 {
			hm.a.Ws.Hist.localUsage.at = time.Time{}
			for _, r := range hm.a.Ws.Repos {
				if HistOf(r).localFor != "" {
					hm.loadLocal(r)
				}
			}
			if p := hm.a.Ws.Hist.LocalPath; p != "" {
				hm.a.Ws.Hist.LocalRows = s.Load(p).Entries
			}
		}
	})
}

// LocalStamp 是本地历史条目的时间：今天的 "14:32"，今年的 "11-01 14:32"，更早的带年份。
func LocalStamp(t time.Time) string {
	now := time.Now()
	switch {
	case t.YearDay() == now.YearDay() && t.Year() == now.Year():
		return t.Format("15:04")
	case t.Year() == now.Year():
		return t.Format("01-02 15:04")
	}
	return t.Format("2006-01-02 15:04")
}

// LocalTitle 是本地历史一行的标题：保存 / 保存前磁盘上的 / 恢复前 / 改名自 old.go。
func LocalTitle(e history.Entry) string {
	switch e.Why {
	case history.WhyDisk:
		return i18n.T("保存前磁盘上的")
	case history.WhyRestore:
		return i18n.T("恢复前")
	case history.WhyRename:
		return i18n.Tf("改名自 %s", filepath.Base(e.From))
	case history.WhyRefactor:
		return i18n.T("重构")
	}
	return i18n.T("保存")
}

// LocalMeta 是本地历史一行的第二行："5 分钟前 · 1.2 KB"。
func LocalMeta(e history.Entry) string {
	return git.Ago(e.Time()) + " · " + docs.HumanSize(e.Size)
}

// localChanged 是 abs 的本地历史变了：右栏正看着它的（文件历史、路径模式）重读条目。
func (hm HistMod) localChanged(abs string) {
	for _, r := range hm.a.Ws.Repos {
		if h := HistOf(r); h.localFor == abs {
			hm.loadLocal(r)
		}
	}
	if hm.a.Ws.Hist.LocalPath == abs {
		hm.a.Ws.Hist.LocalRows = hm.LocalHist().Load(abs).Entries
	}
}

// applyLocalEntries 用刚写入得到的最新条目列表直接刷新右栏，避免保存后再读一次 index.json。
func (hm HistMod) applyLocalEntries(abs string, es []history.Entry) {
	for _, r := range hm.a.Ws.Repos {
		if h := HistOf(r); h.localFor == abs {
			hm.setLocalEntries(r, es)
		}
	}
	if hm.a.Ws.Hist.LocalPath == abs {
		hm.a.Ws.Hist.LocalRows = es
	}
}

// setLocalEntries 把 r 的文件历史对应的本地历史换成 es，选中的行跟着条目走。
func (hm HistMod) setLocalEntries(r *Repo, es []history.Entry) {
	h := HistOf(r)
	ci, file := histKey(r)
	var selT int64
	if ci == LocalRow && file >= 0 && file < len(h.Local) {
		selT = h.Local[file].T
	}
	h.Local = es
	switch {
	case selT != 0:
		setHistSel(r, LocalRow, slices.IndexFunc(h.Local, func(e history.Entry) bool { return e.T == selT }))
	case ci >= 0: // 本地历史只插在提交之间，上面"未提交的改动"、比较段的行号不变
		setHistSel(r, ci, file)
	}
}

// loadLocal 重读 r 的文件历史对应的本地历史（readLocal），选中的行跟着条目走（行号变了也还选着那条 / 那个提交）。
func (hm HistMod) loadLocal(r *Repo) {
	h := HistOf(r)
	ci, file := histKey(r)
	var selT int64
	if ci == LocalRow && file >= 0 && file < len(h.Local) {
		selT = h.Local[file].T
	}
	hm.readLocal(r)
	switch {
	case selT != 0:
		setHistSel(r, LocalRow, slices.IndexFunc(h.Local, func(e history.Entry) bool { return e.T == selT }))
	case ci >= 0: // 本地历史只插在提交之间，上面"未提交的改动"、比较段的行号不变
		setHistSel(r, ci, file)
	}
}

// readLocal 读 r 的文件历史（Path 是文件）对应的本地历史；不是文件历史就清掉。
func (hm HistMod) readLocal(r *Repo) {
	h := HistOf(r)
	h.Local, h.localFor = nil, ""
	if s := hm.LocalHist(); s != nil && h.Path != "" && !h.PathDir {
		h.localFor = filepath.Join(r.Root, filepath.FromSlash(h.Path))
		h.Local = s.Load(h.localFor).Entries
	}
}

// LocalAbs 是右栏现在看的本地历史是哪个文件：路径模式的，或文件历史的；都不是为空。
func (hm HistMod) LocalAbs(r *Repo) string {
	if hm.a.Ws.Hist.LocalPath != "" {
		return hm.a.Ws.Hist.LocalPath
	}
	if r != nil {
		return HistOf(r).localFor
	}
	return ""
}

// ShowLocalHistory 是"查看本地历史"（file.localHistory）：Git 仓库里已跟踪的文件就是文件历史（本地的混排在里面）；
// 仓库外、普通文件夹里、未跟踪的进右栏的路径模式，只列本地的。
func (hm HistMod) ShowLocalHistory(abs string) {
	if abs == "" {
		return
	}
	abs = filepath.Clean(abs)
	if r, rel := hm.a.Ws.repoOfPath(abs); r != nil && !r.Plain && ChangedIn(r, rel) != '?' {
		hm.a.Ws.Hist.LocalPath = ""
		hm.ShowFileHistory(r, rel, false)
		return
	}
	hm.a.Ws.Hist.LocalPath, hm.a.Ws.Hist.LocalSel = abs, -1
	hm.a.Ws.Hist.LocalRows = nil
	if s := hm.LocalHist(); s != nil {
		hm.a.Ws.Hist.LocalRows = s.Load(abs).Entries
	}
	hm.a.W.Lay.RightBar = true
	hm.a.MarkDirty()
}

// ClearLocalPath 退出右栏的路径模式（胶囊上的 ×、切仓库）。
func (hm HistMod) ClearLocalPath() {
	hm.a.Ws.Hist.LocalPath, hm.a.Ws.Hist.LocalRows, hm.a.Ws.Hist.LocalSel = "", nil, -1
}

func hasLocalHist(a *App) bool { return a.Hist().LocalHist() != nil }

// CanShowLocalHistory 是当前标签是磁盘上的文件（命令 file.localHistory）。
func (hm HistMod) CanShowLocalHistory() bool {
	d := hm.edTabs().CurrentDoc()
	return hm.LocalHist() != nil && d != nil && d.IsFile() && d.Abs != "" && d.Snapshot == 0
}

// OpenLocalCompare 打开 abs 的本地历史 e ↔ 工作区里的 abs 的只读比较标签（同一条再点切过去）；pin 为 false 是预览标签。
func (hm HistMod) OpenLocalCompare(abs string, e history.Entry, pin bool) *docs.Doc {
	s := hm.LocalHist()
	if s == nil {
		return nil
	}
	p, ok := hm.localContentPath(s, abs, e)
	if !ok {
		return nil
	}
	d := docs.NewCompare(p, abs, nil)
	d.Snapshot = e.T
	d.Title = localCompareTitle(abs, e.T)
	return hm.tree().openCompareAs(d, pin)
}

// localContentPath 是 abs 的本地历史 e 的内容文件。读不到时提示，ok 为假：已经清理、删掉了的（列表是之前读的）
// 说"没有了"，正看着的本地历史重读，那一行就不在了。
func (hm HistMod) localContentPath(s *history.Store, abs string, e history.Entry) (p string, ok bool) {
	p, err := s.ContentPath(abs, e)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		hm.a.Ws.Toast = i18n.T("这一条本地历史已经没有了")
		hm.localChanged(abs)
		return "", false
	case err != nil:
		hm.a.Fail(i18n.T("读本地历史失败"), err)
		return "", false
	}
	return p, true
}

// localCompareTitle 是 abs 的本地历史（时间 t）↔ abs 的比较标签的标题。
func localCompareTitle(abs string, t int64) string {
	name := filepath.Base(abs)
	return i18n.Tf("%s · %s 的本地历史 ↔ %s", name, LocalStamp(time.UnixMilli(t)), name)
}

// IsLocalCompare 是本地历史的一条和工作区里的文件比较的标签。
func IsLocalCompare(d *docs.Doc) bool { return IsCompare(d) && d.Snapshot != 0 }

// LocalCompareFile 是本地历史比较标签比的那个工作区文件（d.Right）所在的仓库和路径，面包屑用；
// 不是这种标签、或文件在仓库外时 r 为 nil。
func (hm HistMod) LocalCompareFile(d *docs.Doc) (r *Repo, rel string) {
	if !IsLocalCompare(d) {
		return nil, ""
	}
	return hm.a.Ws.repoOfPath(d.Compare.Right)
}

// RestoreSnapshot 是本地历史比较标签上的"恢复到这一份"：d.Right 恢复到 d.Snapshot 那一条。
func (hm HistMod) RestoreSnapshot(d *docs.Doc) {
	s := hm.LocalHist()
	if s == nil || d.Snapshot == 0 {
		return
	}
	for _, e := range s.Load(d.Compare.Right).Entries {
		if e.T == d.Snapshot {
			hm.RestoreLocal(d.Compare.Right, e)
			return
		}
	}
	hm.a.Ws.Toast = i18n.T("这一条本地历史已经没有了")
}

// OpenLocalFile 只读地打开 abs 的本地历史 e（右键"在编辑器中打开"）：标题 "a.go · 14:32"，不进会话、最近打开。
func (hm HistMod) OpenLocalFile(abs string, e history.Entry) *docs.Doc {
	s := hm.LocalHist()
	if s == nil {
		return nil
	}
	p, ok := hm.localContentPath(s, abs, e)
	if !ok {
		return nil
	}
	d := docs.NewPath(p)
	if old := hm.edTabs().reuse(d.Key(), true); old != nil {
		return old
	}
	d.Snapshot = e.T
	d.Title = filepath.Base(abs) + " · " + LocalStamp(e.Time())
	if l := highlight.LanguageFor(abs); l != nil { // 内容文件没有扩展名，语言按原来的文件认
		d.Lang = text.LanguageName(l)
	}
	hm.edTabs().addDoc(d, true)
	hm.edTabs().loadDoc(d)
	return d
}

// normalizeDarwinRoot 在 darwin 上把 /tmp、/var、/etc 开头展开成 /private/...，其余原样返回。
func normalizeDarwinRoot(cleanAbs string) string {
	if runtime.GOOS != "darwin" {
		return cleanAbs
	}
	for _, p := range []string{"/tmp", "/var", "/etc"} {
		if cleanAbs == p || strings.HasPrefix(cleanAbs, p+"/") {
			return "/private" + cleanAbs
		}
	}
	return cleanAbs
}

// pathWithinDir 报告已清理的绝对路径 target 是否在 dir 内（含等于 dir）；darwin / windows 兼顾大小写不敏感。
func pathWithinDir(dir, target string) bool {
	if rel, err := filepath.Rel(dir, target); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return true
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		return false
	}
	sep := string(filepath.Separator)
	d := strings.TrimRight(dir, sep)
	if d == "" {
		d = sep
	}
	if strings.EqualFold(target, dir) {
		return true
	}
	prefix := d + sep
	if d == sep {
		prefix = sep
	}
	return len(target) >= len(prefix) && strings.EqualFold(target[:len(prefix)], prefix)
}

// resolveOutsideTarget 从根目录起逐段 Lstat 校验仓库外目标 abs 的所有已存在分量：
// 拒绝任意符号链接分量（darwin 上仅放行系统根目录规范符号链接 /tmp、/var、/etc），返回解析后的规范路径 real。
func resolveOutsideTarget(abs string) (string, error) {
	vol := filepath.VolumeName(abs)
	rest := abs[len(vol):]
	cur := vol + string(filepath.Separator)
	var segs []string
	start := 0
	for i := 0; i <= len(rest); i++ {
		if i < len(rest) && rest[i] != '/' && (runtime.GOOS != "windows" || rest[i] != '\\') {
			continue
		}
		if seg := rest[start:i]; seg != "" && seg != "." {
			segs = append(segs, seg)
		}
		start = i + 1
	}
	var tail []string
	for _, seg := range segs {
		if seg == ".." {
			if len(tail) > 0 {
				tail = tail[:len(tail)-1]
			} else {
				cur = filepath.Dir(cur)
			}
			continue
		}
		if len(tail) > 0 {
			tail = append(tail, seg)
			continue
		}
		next := filepath.Join(cur, seg)
		fi, err := os.Lstat(next)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				tail = append(tail, seg)
				continue
			}
			return "", err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			if runtime.GOOS == "darwin" && cur == "/" && (seg == "tmp" || seg == "var" || seg == "etc") {
				if target, rerr := filepath.EvalSymlinks(next); rerr == nil && filepath.Clean(target) == "/private/"+seg {
					cur = "/private/" + seg
					continue
				}
			}
			return "", files.ErrOutsideRoot
		}
		cur = next
	}
	if len(tail) > 0 {
		cur = filepath.Join(append([]string{cur}, tail...)...)
	}
	return filepath.Clean(cur), nil
}

// checkRestoreTarget 校验本地历史恢复的目标路径 abs，并返回可供写盘的规范真实路径 real：
// 在仓库里时（同时对照原始根与 EvalSymlinks 后的根）经 files.ConfinedPath 限制在仓库根内且不经过 .git；
// 仓库外时从根目录起逐段核对所有已存在分量，仅放行 darwin 根目录规范符号链接，拒绝其它符号链接分量与 .git。
func (hm HistMod) checkRestoreTarget(abs string) (string, error) {
	if abs == "" || !filepath.IsAbs(abs) {
		return "", files.ErrOutsideRoot
	}
	if r, _ := hm.a.Ws.repoOfPath(abs); r != nil {
		real, _, err := files.ConfinedPath(r.Root, abs)
		return real, err
	}
	clean := filepath.Clean(abs)
	norm := normalizeDarwinRoot(clean)
	for _, r := range hm.a.Ws.Repos {
		realRoot, err := filepath.EvalSymlinks(r.Root)
		if err != nil {
			continue
		}
		realRoot = filepath.Clean(realRoot)
		if pathWithinDir(realRoot, clean) || pathWithinDir(realRoot, norm) {
			real, _, err := files.ConfinedPath(r.Root, abs)
			return real, err
		}
	}
	if files.HasDotGit(abs) {
		return "", files.ErrDotGit
	}
	real, err := resolveOutsideTarget(abs)
	if err != nil {
		return "", err
	}
	if files.HasDotGit(real) {
		return "", files.ErrDotGit
	}
	return real, nil
}

// restoreEntry 是 RestoreLocal 与 RestoreDeleted 共用的恢复落地逻辑：二次校验目标路径得到 real，
// 读出快照内容、保留恢复前版本、建上级目录、经 files.WriteAtomic 写入 real 并刷新关联状态。
func (hm HistMod) restoreEntry(abs string, e history.Entry, big, keepPerm bool) bool {
	s := hm.LocalHist()
	if s == nil {
		return false
	}
	real, err := hm.checkRestoreTarget(abs)
	if err != nil {
		hm.a.Fail(i18n.T("恢复失败"), err)
		return false
	}
	data, err := s.Content(abs, e)
	if err != nil {
		hm.a.Fail(i18n.T("恢复失败"), err)
		return false
	}
	mode := os.FileMode(0o644)
	if keepPerm {
		if fi, serr := os.Stat(real); serr == nil {
			mode = fi.Mode().Perm()
		}
	}
	if err := hm.keepBeforeRestore(abs, real, big); err != nil {
		hm.a.Fail(i18n.T("恢复失败"), err)
		return false
	}
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		hm.a.Fail(i18n.T("恢复失败"), err)
		return false
	}
	if err := files.WriteAtomic(real, data, mode); err != nil {
		hm.a.Fail(i18n.T("恢复失败"), err)
		return false
	}
	hm.afterLocalWrite(abs)
	return true
}

// RestoreLocal 把 abs 恢复到本地历史里的 e（比较标签的"恢复到这一份"、右键）：先把磁盘上现在的记一条"恢复前"，
// 再写回那份（权限照旧），开着的标签重读。开着的标签有没保存的改动先问；磁盘上现在的那份太大、记不进本地历史
// （超过 history.MaxSnapshot）也先问，照实说恢复后找不回来。记"恢复前"出错就不恢复。
func (hm HistMod) RestoreLocal(abs string, e history.Entry) {
	if hm.LocalHist() == nil {
		return
	}
	real, err := hm.checkRestoreTarget(abs)
	if err != nil {
		hm.a.Fail(i18n.T("恢复失败"), err)
		return
	}
	msg, big := restoreWarning(real)
	run := func() {
		if !hm.restoreEntry(abs, e, big, true) {
			return
		}
		hm.a.Ws.Toast = i18n.Tf("已恢复到 %s 的那一份（恢复前的留在本地历史里）", LocalStamp(e.Time()))
		if big {
			hm.a.Ws.Toast = i18n.Tf("已恢复到 %s 的那一份", LocalStamp(e.Time()))
		}
	}
	switch {
	case slices.ContainsFunc(hm.edTabs().LiveDocs(), func(d *docs.Doc) bool { return d.IsFile() && d.Abs == abs && d.Modified() }):
		hm.a.AskDanger(i18n.Tf("%s 有没保存的改动，恢复会丢掉它们", filepath.Base(abs)), msg, i18n.T("恢复"), run)
	case big:
		hm.a.AskDanger(i18n.Tf("把 %s 恢复到 %s 的那一份？", filepath.Base(abs), LocalStamp(e.Time())), msg, i18n.T("恢复"), run)
	default:
		run()
	}
}

// restoreWarning 是恢复要盖掉磁盘上的 abs 时确认框里的那句：放得进本地历史的说会留着；太大（超过 history.MaxSnapshot）
// 记不进去的照实说找不回来，big 为真。
func restoreWarning(abs string) (msg string, big bool) {
	if fi, err := os.Stat(abs); err == nil && fi.Mode().IsRegular() && fi.Size() > history.MaxSnapshot {
		return i18n.Tf("磁盘上现在的那份有 %s，本地历史只记 %s 以内的文件，它不会留下来：恢复后找不回来。",
			docs.HumanSize(fi.Size()), docs.HumanSize(history.MaxSnapshot)), true
	}
	return i18n.T("磁盘上现在的那份会留在本地历史里。"), false
}

// keepBeforeRestore 在恢复盖掉 real 之前把磁盘上现在的那份记一条"恢复前"（按逻辑路径 abs 记进本地历史）。没有的、不是普通文件的不用记；
// 记不下（读文件、写本地历史出错）返回错误，恢复就不做。太大的只有问的时候说过（bigOK）才放过：
// 问完到点下去之间变大了的也停下。
func (hm HistMod) keepBeforeRestore(abs, real string, bigOK bool) error {
	f, fi, err := files.OpenRegular(real)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, files.ErrNotRegular) {
			return nil
		}
		return humanErr(i18n.Tf("没能把现在的那份记进本地历史，没有恢复：%s", err.Error()))
	}
	defer f.Close()
	if fi.Size() > history.MaxSnapshot {
		if bigOK {
			return nil
		}
		return humanErr(i18n.T("磁盘上现在的那份变大了，记不进本地历史；再点一次恢复，会先问"))
	}
	data, err := io.ReadAll(io.LimitReader(f, history.MaxSnapshot+1))
	if err == nil && int64(len(data)) > history.MaxSnapshot {
		if bigOK {
			return nil
		}
		return humanErr(i18n.T("磁盘上现在的那份变大了，记不进本地历史；再点一次恢复，会先问"))
	}
	var (
		es []history.Entry
		ok bool
	)
	if err == nil {
		es, ok, err = hm.LocalHist().RecordEntries(abs, data, history.WhyRestore)
	}
	if err != nil {
		hm.localChanged(abs)
		return humanErr(i18n.Tf("没能把现在的那份记进本地历史，没有恢复：%s", err.Error()))
	}
	if ok {
		hm.a.Ws.Hist.localUsage.at = time.Time{}
	}
	hm.applyLocalEntries(abs, es)
	return nil
}

// afterLocalWrite 是从本地历史写回 abs 之后：开着的标签重读，所在仓库重读状态，右栏的条目刷新。
func (hm HistMod) afterLocalWrite(abs string) {
	for _, d := range hm.edTabs().LiveDocs() {
		if d.IsFile() && d.Abs == abs || IsCompare(d) && (d.Abs == abs || d.Compare.Right == abs) {
			hm.edTabs().Reload(d)
		}
	}
	if r, rel := hm.a.Ws.repoOfPath(abs); r != nil {
		hm.repos().RefreshRepo(r, WhySave)
		hm.search().SearchFilesChanged(r, []string{rel}, false)
	}
	hm.localChanged(abs)
}

// DeleteLocal 删 abs 的一条本地历史（右键"删除这一条"），开着它的比较标签关掉。
func (hm HistMod) DeleteLocal(abs string, e history.Entry) {
	if s := hm.LocalHist(); s != nil {
		if err := s.Delete(abs, e.T); err != nil {
			hm.a.Fail(i18n.T("没能删掉"), err)
		}
		hm.a.Ws.Hist.localUsage.at = time.Time{}
		for _, d := range slices.Clone(hm.edTabs().AllDocs()) { // CloseDoc 改 Editor.Docs
			if d.Snapshot == e.T && (d.Compare.Right == abs || d.IsFile()) {
				hm.edTabs().CloseDoc(d)
			}
		}
		hm.localChanged(abs)
	}
}

// ClearLocal 问过之后删掉 abs 的全部本地历史（右键"清除这个文件的本地历史…"）。
func (hm HistMod) ClearLocal(abs string) {
	s := hm.LocalHist()
	if s == nil {
		return
	}
	n := len(s.Load(abs).Entries)
	hm.a.AskDanger(i18n.Tf("清除 %s 的本地历史？", filepath.Base(abs)), i18n.Tn("%d 条都会删掉，不能撤销。", n), i18n.T("清除"), func() {
		if err := s.Clear(abs); err != nil {
			hm.a.Fail(i18n.T("没能清除"), err)
		}
		hm.a.Ws.Hist.localUsage.at = time.Time{}
		hm.localChanged(abs)
	})
}

// ClearAllLocalHistory 是"清理本地历史…"（file.clearLocalHistory）：问过之后删掉整个 history 目录。
// 统计目录占用放到后台（或复用 10 s 内算过的 localUsage），避免大量快照时在主线程做上万次 Lstat 卡界面。
func (hm HistMod) ClearAllLocalHistory() {
	s := hm.LocalHist()
	if s == nil {
		return
	}
	confirm := func(size int64, n int) {
		if n == 0 {
			hm.a.Ws.Toast = i18n.T("还没有本地历史")
			return
		}
		hm.a.AskDanger(i18n.Tn("删掉全部 %d 个文件的本地历史（%s）？", n, docs.HumanSize(size)), i18n.T("比较、恢复都用不了了，不能撤销。"), i18n.T("全部删掉"), func() {
			if err := s.ClearAll(); err != nil {
				hm.a.Fail(i18n.T("没能清除"), err)
			}
			hm.a.Ws.Hist.localUsage = localUsage{}
			for _, r := range hm.a.Ws.Repos {
				if HistOf(r).localFor != "" {
					hm.loadLocal(r)
				}
			}
			if hm.a.Ws.Hist.LocalPath != "" {
				hm.a.Ws.Hist.LocalRows = nil
			}
			hm.a.Ws.Toast = i18n.T("已清除本地历史")
		})
	}
	u := &hm.a.Ws.Hist.localUsage
	if !u.at.IsZero() && time.Since(u.at) <= 10*time.Second {
		confirm(u.bytes, u.files)
		return
	}
	if u.clearing {
		return
	}
	u.clearing = true
	ws := wsScope(hm.a)
	type usageRes struct {
		bytes int64
		files int
	}
	core.Go(ws, func(context.Context) (usageRes, error) {
		b, n := s.Usage()
		return usageRes{bytes: b, files: n}, nil
	}, func(got usageRes, err error) {
		hm.a.Ws.Hist.localUsage.clearing = false
		if err != nil || !ws.Alive() {
			return
		}
		u := &hm.a.Ws.Hist.localUsage
		u.bytes, u.files, u.at = got.bytes, got.files, time.Now()
		confirm(got.bytes, got.files)
	})
}

// deletedItems 是 ">restore 名字"（"从本地历史恢复文件…"）：本地历史里记过、磁盘上已经没有的文件，最近的在前，
// 路径模糊匹配；右边"3 条 · 昨天"。
func (hm HistMod) deletedItems(q string) ([]PaletteItem, string) {
	s := hm.LocalHist()
	if s == nil {
		return nil, i18n.T("没有状态目录，不记本地历史")
	}
	xs, ok := hm.deletedFiles()
	if !ok {
		return nil, i18n.T("正在读本地历史…")
	}
	pat := fuzzy.New(q)
	var items []PaletteItem
	for _, x := range xs {
		text := files.Tilde(x.Path)
		name := strings.LastIndexByte(text, filepath.Separator) + 1
		if _, hits, ok := pat.Match(text, name); ok {
			last, _ := x.Latest()
			items = append(items, PaletteItem{Kind: ItemDeleted, Text: text, Name: name, Hits: hits, path: x.Path,
				Detail: i18n.Tn("%d 条 · %s", len(x.Entries), git.Ago(last.Time()))})
		}
	}
	if len(items) == 0 && q == "" {
		return nil, i18n.T("本地历史里没有删掉的文件")
	}
	return items, i18n.T("把删掉的文件写回原来的位置（用本地历史里最新的一份）")
}

// deletedList 是 ">restore " 列的删掉的文件。读一次要走遍整个本地历史目录、每个 index.json 都解析、每个路径都 Lstat，
// 几千个文件时每敲一个字都读会卡住界面：面板这次打开后在后台读一次，之后敲字只在读好的里面模糊匹配；
// 面板关了、重新打开就忘掉，下次重读。
type deletedList struct {
	list    []history.Index
	loaded  bool
	running bool
	ver     int // 读回来一次加一（面板的签名跟着它，回来了重算列表）
	load    core.Latest
}

// deletedFiles 是读好的删掉的文件；ok 为假是还没读好（第一次调时在后台开始读）。
func (hm HistMod) deletedFiles() ([]history.Index, bool) {
	dl := &hm.a.Ws.Hist.deleted
	if dl.loaded {
		return dl.list, true
	}
	s := hm.LocalHist()
	if s == nil {
		return nil, true
	}
	if !dl.running {
		dl.running = true
		core.GoLatest(&dl.load, wsScope(hm.a), func(context.Context) ([]history.Index, error) {
			return s.Deleted(), nil
		}, func(got []history.Index, _ error) {
			dl := &hm.a.Ws.Hist.deleted
			dl.list, dl.loaded, dl.running = got, true, false
			dl.ver++
		})
	}
	return nil, false
}

// deletedVer 是删掉的文件读回来过几次（面板的签名）。
func (hm HistMod) deletedVer() int { return hm.a.Ws.Hist.deleted.ver }

// forgetDeleted 忘掉读好的删掉的文件（面板开、关时）；在读的那次作废。
func (hm HistMod) forgetDeleted() {
	dl := &hm.a.Ws.Hist.deleted
	dl.load.Cancel()
	dl.list, dl.loaded, dl.running = nil, false, false
	dl.ver++
}

// RestoreDeleted 把本地历史里 abs 最新的一份写回 abs（目录不在就建；路径又有了先问要不要覆盖），再打开它。
func (hm HistMod) RestoreDeleted(abs string) {
	s := hm.LocalHist()
	if s == nil {
		return
	}
	e, ok := s.Load(abs).Latest()
	if !ok {
		hm.a.Ws.Toast = i18n.Tf("本地历史里没有 %s", filepath.Base(abs))
		return
	}
	real, err := hm.checkRestoreTarget(abs)
	if err != nil {
		hm.a.Fail(i18n.T("恢复失败"), err)
		return
	}
	msg, big := restoreWarning(real)
	run := func() {
		if !hm.restoreEntry(abs, e, big, false) {
			return
		}
		hm.edOpen().OpenPath(abs)
		hm.a.Ws.Toast = i18n.Tf("已恢复 %s（%s 的那一份）", filepath.Base(abs), LocalStamp(e.Time()))
	}
	switch {
	case slices.ContainsFunc(hm.edTabs().LiveDocs(), func(d *docs.Doc) bool { return d.IsFile() && d.Abs == abs && d.Modified() }):
		// 文件在磁盘上被删了、标签还开着改过：恢复后标签重读，没保存的改动会丢
		hm.a.AskDanger(i18n.Tf("%s 有没保存的改动，恢复会丢掉它们", filepath.Base(abs)), msg, i18n.T("恢复"), run)
	case fileExists(real):
		hm.a.AskDanger(i18n.Tf("%s 又有了，覆盖它？", filepath.Base(abs)), msg, i18n.T("覆盖"), run)
	default:
		run()
	}
}

// fileExists 是 p 在磁盘上有（符号链接本身也算）。
func fileExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// localUsage 是设置页那行"现在 12.3 MB · 87 个文件"：后台走一遍目录算的，10 s 内不再算。
type localUsage struct {
	bytes    int64
	files    int
	at       time.Time
	running  bool
	clearing bool // ClearAllLocalHistory 正在后台算占用，避免连点弹两个确认框
}

// LocalUsage 是本地历史占了多少、记了几个文件（设置页那行）；ok 为假是还没算出来（在后台算着）。
func (hm HistMod) LocalUsage() (bytes int64, files int, ok bool) {
	u := &hm.a.Ws.Hist.localUsage
	if s := hm.LocalHist(); s != nil && !u.running && time.Since(u.at) > 10*time.Second {
		u.running = true
		// 换了工作区：新的那份自己再算，这次的不往里写
		core.Go(wsScope(hm.a), func(context.Context) (localUsage, error) {
			b, n := s.Usage()
			return localUsage{bytes: b, files: n}, nil
		}, func(got localUsage, err error) {
			u := &hm.a.Ws.Hist.localUsage
			u.running = false
			if err == nil {
				u.bytes, u.files, u.at = got.bytes, got.files, time.Now()
			}
		})
	}
	return u.bytes, u.files, !u.at.IsZero()
}

// LocalHistDir 是本地历史的目录（设置页的"在访达中显示"）；没有时建出来，访达才有东西可指。
func (hm HistMod) LocalHistDir() string {
	s := hm.LocalHist()
	if s == nil {
		return ""
	}
	os.MkdirAll(s.Dir, 0o700)
	return s.Dir
}
