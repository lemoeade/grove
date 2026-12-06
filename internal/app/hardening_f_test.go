package app

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// TestHardeningFSymbolItemsNilOutline 验证大纲为 nil（纯文本覆盖 / 十六进制模式）不 panic，
// 且 .txt 覆盖为 Go 语言后能正常列出大纲符号。
func TestHardeningFSymbolItemsNilOutline(t *testing.T) {
	r := testutil.NewRepo(t, "sym")
	r.Write("main.go", "package main\n\nfunc HelloWorld() {}\n")
	r.Write("notes.txt", "package notes\n\nfunc FromTxt() {}\n")
	r.Commit("init")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	rp := a.Ws.Repos[0]

	goDoc := a.Ed().OpenFile(rp, "main.go", true)
	wait("读 main.go", func() bool { return !goDoc.Loading && goDoc.Buf != nil })

	// 1. .go 文件语言强制改为 plaintext -> Outline() 为 nil，不能 panic
	goDoc.Lang = "plaintext"
	a.Palette().OpenPalette("@")
	a.Palette().UpdatePalette()
	if len(a.Ws.Palette.Items) != 0 || !strings.Contains(a.Ws.Palette.Note, "没有大纲") {
		t.Fatalf("plaintext 覆盖的 .go：items=%v note=%q", a.Ws.Palette.Items, a.Ws.Palette.Note)
	}

	// 2. .go 文件处于十六进制视图 -> Outline() 为 nil，不能 panic
	goDoc.Lang = ""
	goDoc.Hex = true
	a.Palette().OpenPalette("@")
	a.Palette().UpdatePalette()
	if len(a.Ws.Palette.Items) != 0 || !strings.Contains(a.Ws.Palette.Note, "没有大纲") {
		t.Fatalf("Hex 视图的 .go：items=%v note=%q", a.Ws.Palette.Items, a.Ws.Palette.Note)
	}
	goDoc.Hex = false

	// 3. .txt 文件语言强制改为 Go -> 应该正常显示大纲符号
	txtDoc := a.Ed().OpenFile(rp, "notes.txt", true)
	wait("读 notes.txt", func() bool { return !txtDoc.Loading && txtDoc.Buf != nil })
	txtDoc.Lang = "Go"
	a.Palette().OpenPalette("@")
	a.Palette().UpdatePalette()
	if !slices.ContainsFunc(a.Ws.Palette.Items, func(it PaletteItem) bool { return strings.Contains(it.Text, "FromTxt") }) {
		t.Fatalf("Go 覆盖的 .txt 应列出符号：items=%+v note=%q", a.Ws.Palette.Items, a.Ws.Palette.Note)
	}
}

// TestHardeningFRepoOfPath 验证 .. 前缀文件名（..env / ...md）以及嵌套仓库的最长前缀匹配。
func TestHardeningFRepoOfPath(t *testing.T) {
	base := t.TempDir()
	outer := repo.New(filepath.Join(base, "outer"))
	nested := repo.New(filepath.Join(base, "outer", "sub"))
	ws := &Workspace{Repos: []*Repo{outer, nested}}

	// .. 开头的文件名仍在 outer 内
	for _, name := range []string{"..env", "...md", "dir/..hidden"} {
		r, rel := ws.repoOfPath(filepath.Join(outer.Root, filepath.FromSlash(name)))
		if r != outer || rel != name {
			t.Errorf("repoOfPath(%q) = (%v, %q)，期望 (outer, %q)", name, r, rel, name)
		}
	}

	// 嵌套仓库里的文件应匹配最深（最长前缀）的 nested，而非排在前面的 outer
	r, rel := ws.repoOfPath(filepath.Join(nested.Root, "pkg", "a.go"))
	if r != nested || rel != "pkg/a.go" {
		t.Errorf("嵌套仓库 repoOfPath = (%v, %q)，期望 (nested, pkg/a.go)", r, rel)
	}

	// 仓库外的文件不能误匹配
	if r, rel := ws.repoOfPath(filepath.Join(base, "other", "x.go")); r != nil || rel != "" {
		t.Errorf("仓库外路径误匹配：(%v, %q)", r, rel)
	}
	if r, rel := ws.repoOfPath(filepath.Join(base, "outer2", "x.go")); r != nil || rel != "" {
		t.Errorf("同前缀兄弟目录误匹配：(%v, %q)", r, rel)
	}
}

// TestHardeningFLayoutNaNAndDepth 验证 EdNode/TermNode.Share 挡住 NaN/Inf，
// 且 restoreLayout 限制递归深度并规范化非法 Ratio。
func TestHardeningFLayoutNaNAndDepth(t *testing.T) {
	for _, bad := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), 0, 1, -0.5, 2} {
		en := &EdNode{Ratio: bad}
		if got := *en.Share(); got != 0.5 {
			t.Errorf("EdNode.Share(%v) = %v，期望 0.5", bad, got)
		}
		tn := &TermNode{Ratio: bad}
		if got := *tn.Share(); got != 0.5 {
			t.Errorf("TermNode.Share(%v) = %v，期望 0.5", bad, got)
		}
	}

	a := Blank()
	d1 := docs.NewPath("/tmp/a.go")
	d2 := docs.NewPath("/tmp/b.go")
	a.Ed().addDoc(d1, true)
	a.Ed().addDoc(d2, true)

	// 含 NaN Ratio 的两列布局应被修正为 0.5，不让 NaN 进入拆分树
	nanLay := &workspace.Layout{
		Row:   true,
		Ratio: float32(math.NaN()),
		A:     &workspace.Layout{Tabs: []int{0}, Focus: true},
		B:     &workspace.Layout{Tabs: []int{1}},
	}
	a.Ed().restoreLayout(nanLay, []*docs.Doc{d1, d2})
	if r := a.Ed().Editors().Ratio; math.IsNaN(float64(r)) || r != 0.5 {
		t.Fatalf("restoreLayout(NaN) Ratio = %v，期望 0.5", r)
	}

	// 100 层恶意嵌套布局不能栈溢出，且所有标签都保留
	a2 := Blank()
	d3 := docs.NewPath("/tmp/c.go")
	d4 := docs.NewPath("/tmp/d.go")
	a2.Ed().addDoc(d3, true)
	a2.Ed().addDoc(d4, true)
	deep := &workspace.Layout{Tabs: []int{0, 1}, Focus: true}
	for range 100 {
		deep = &workspace.Layout{Row: true, Ratio: 0.5, A: deep, B: &workspace.Layout{}}
	}
	a2.Ed().restoreLayout(deep, []*docs.Doc{d3, d4})
	if got := len(a2.Ed().AllDocs()); got != 2 {
		t.Fatalf("深嵌套 restoreLayout 后标签数 = %d，期望 2", got)
	}
}

type cancelableTestDialog struct {
	canceled int
}

func (*cancelableTestDialog) dialog()   {}
func (d *cancelableTestDialog) cancel() { d.canceled++ }

// TestHardeningFDialogDismissCallsCancel 验证 Dismiss 和 dismissIf 会调用被关对话框的 cancel 钩子。
func TestHardeningFDialogDismissCallsCancel(t *testing.T) {
	a := Blank()
	d1 := &cancelableTestDialog{}
	d2 := &cancelableTestDialog{}
	keep := &Alert{Title: "保留"}

	a.Win().ShowDialog(d1)
	a.Win().Dismiss(d1)
	if d1.canceled != 1 {
		t.Fatalf("Dismiss 后 canceled = %d，期望 1", d1.canceled)
	}
	// 不在栈里的再次 Dismiss 不应重复调 cancel
	a.Win().Dismiss(d1)
	if d1.canceled != 1 {
		t.Fatalf("重复 Dismiss 后 canceled = %d，期望 1", d1.canceled)
	}

	a.Win().ShowDialog(keep)
	a.Win().ShowDialog(d2)
	a.Win().dismissIf(func(d Dialog) bool { _, ok := d.(*Alert); return !ok })
	if d2.canceled != 1 {
		t.Fatalf("dismissIf 后 canceled = %d，期望 1", d2.canceled)
	}
	if !a.Win().Shown(keep) || a.Win().Shown(d2) {
		t.Fatalf("dismissIf 结果不对：dialogs=%+v", a.Win().Dialogs())
	}
}

// TestHardeningFEndFrameCap 验证自重排 AfterFrame 回调在单帧内有轮次上限，不会卡死主线程。
func TestHardeningFEndFrameCap(t *testing.T) {
	a := Blank()
	runs := 0
	var self func()
	self = func() {
		runs++
		a.AfterFrame(self)
	}
	a.AfterFrame(self)
	redraw := a.EndFrame()
	if !redraw || runs != maxAfterRounds {
		t.Fatalf("EndFrame 轮次上限：redraw=%v runs=%d，期望 true / %d", redraw, runs, maxAfterRounds)
	}
	a.W.after = nil
}

// TestHardeningFSwitchToClearsAfterFrame 验证切换工作区时清空旧工作区排下的 AfterFrame 回调。
func TestHardeningFSwitchToClearsAfterFrame(t *testing.T) {
	_, ws1 := testutil.TempRepo(t)
	r2 := testutil.NewRepo(t, "ws2")
	r2.Write("b.txt", "hello\n")
	r2.Commit("init")
	ws2 := testutil.Workspace(t, r2.Root)

	a, _ := newTestApp(t, ws1)
	t.Cleanup(a.Close)

	ran := false
	a.AfterFrame(func() { ran = true })
	a.Space().switchTo(ws2, []string{r2.Root})
	if len(a.W.after) != 0 {
		t.Fatalf("switchTo 后仍有旧 AfterFrame：%d", len(a.W.after))
	}
	a.EndFrame()
	if ran {
		t.Fatal("旧工作区的 AfterFrame 不应在新工作区里执行")
	}
}

// TestHardeningFAutoSaveNoSpamLoop 验证自动保存失败后同一版本不无限每 1 秒重试弹错，
// 再次编辑后恢复自动保存，且连打时停掉旧计时器。
func TestHardeningFAutoSaveNoSpamLoop(t *testing.T) {
	r := testutil.NewRepo(t, "as")
	r.Write("sub/a.txt", "orig\n")
	r.Commit("init")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	rp := a.Ws.Repos[0]

	d := a.Ed().OpenFile(rp, "sub/a.txt", true)
	wait("读文件", func() bool { return !d.Loading && d.Buf != nil })

	// 将文件设为只读 0444，制造确定性的写盘失败（WriteAtomic 对 0444 原地走 os.WriteFile 并报权限错）
	filePath := filepath.Join(r.Root, "sub", "a.txt")
	if err := os.Chmod(filePath, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filePath, 0o644) })

	a.W.Shared.Settings.AutoSave = "delay"
	d.Buf.Set("edit 1\n")
	a.Ed().AutoSaveTick()
	t1 := a.Ws.Editor.autoAux.timers[d]
	if t1 == nil {
		t.Fatal("首次编辑应启动计时器")
	}

	// 再次编辑应替换并停掉旧计时器
	d.Buf.Set("edit 2\n")
	a.Ed().AutoSaveTick()
	t2 := a.Ws.Editor.autoAux.timers[d]
	if t2 == nil || t2 == t1 {
		t.Fatal("二次编辑应换成新计时器")
	}

	// 触发到期自动保存 -> 失败一次、弹错并记下失败版本
	a.Ws.Editor.autoVer[d] = autoSave{d.Buf.Version(), time.Now().Add(-AutoSaveDelay)}
	a.Ed().AutoSaveTick()
	if a.Win().Alerting() == nil {
		t.Fatal("写盘失败应弹一次出错提示")
	}
	a.Win().Dismiss(a.Win().Alerting())

	// 同一版本再次 tick：既不重排计时器也不再弹错
	for range 5 {
		a.Ed().AutoSaveTick()
	}
	if a.Win().Alerting() != nil {
		t.Fatal("同一版本失败后不应继续弹错刷屏")
	}
	if _, armed := a.Ws.Editor.autoVer[d]; armed {
		t.Fatal("同一版本失败后不应再次重排自动保存计时器")
	}

	// 恢复文件写权限并再次编辑：版本号变了，应重新计时并成功保存
	if err := os.Chmod(filePath, 0o644); err != nil {
		t.Fatal(err)
	}
	d.Buf.Set("edit 3\n")
	a.Ed().AutoSaveTick()
	if _, armed := a.Ws.Editor.autoVer[d]; !armed {
		t.Fatal("重新编辑后应重新排队自动保存")
	}
	a.Ws.Editor.autoVer[d] = autoSave{d.Buf.Version(), time.Now().Add(-AutoSaveDelay)}
	a.Ed().AutoSaveTick()
	got, err := os.ReadFile(filePath)
	if err != nil || string(got) != "edit 3\n" {
		t.Fatalf("恢复权限后自动保存失败：%q %v", got, err)
	}
}

// TestHardeningFHistRowsAndAllHistRowsCache 验证 HistRows 与 AllHistRows 的缓存命中与各项变更时的失效一致性。
func TestHardeningFHistRowsAndAllHistRowsCache(t *testing.T) {
	r1 := testutil.NewRepo(t, "alpha")
	r1.Write("a.txt", "1\n")
	r1.Commit("alpha 1")
	r1.Write("a.txt", "2\n")
	r1.Commit("alpha 2")

	r2 := testutil.NewRepo(t, "beta")
	r2.Write("b.txt", "1\n")
	r2.Commit("beta 1")

	a, wait := newTestApp(t, testutil.Workspace(t, r1.Root, r2.Root))
	t.Cleanup(a.Close)
	alpha, beta := a.Ws.Repos[0], a.Ws.Repos[1]
	a.Repos().RefreshAll(WhyOpen)
	wait("仓库读完", func() bool { return alpha.Loaded && beta.Loaded })
	a.Hist().EnsureAllHistory()
	wait("历史读完", func() bool { return HistOf(alpha).Loaded && HistOf(beta).Loaded })

	// 1. HistRows 命中缓存（返回同一底层切片）
	hr1 := HistRows(alpha)
	hr2 := HistRows(alpha)
	if len(hr1) == 0 || &hr1[0] != &hr2[0] {
		t.Fatalf("HistRows 连续两次调用未命中缓存：len=%d", len(hr1))
	}

	// 2. 展开提交后缓存失效并出现文件行
	a.Hist().ExpandCommit(alpha, 0)
	wait("读提交文件", func() bool { return !HistOf(alpha).Exp.FilesLoading && HistOf(alpha).Exp.FilesFor != "" })
	hr3 := HistRows(alpha)
	if len(hr3) <= len(hr1) {
		t.Fatalf("展开提交后 HistRows 未更新：%d → %d", len(hr1), len(hr3))
	}

	// 3. 未提交改动变化时缓存失效
	alpha.Status.Count = 1
	hr4 := HistRows(alpha)
	if len(hr4) != len(hr3)+1 || hr4[0] != (HistRow{-1, -1}) {
		t.Fatalf("未提交改动出现后 HistRows 未更新：%v", hr4)
	}
	alpha.Status.Count = 0

	// 4. AllHistRows 命中缓存，且语言切换 / 脏状态变更后立即失效
	ar1 := a.Hist().AllHistRows()
	ar2 := a.Hist().AllHistRows()
	if len(ar1) == 0 || &ar1[0] != &ar2[0] {
		t.Fatalf("AllHistRows 连续两次调用未命中缓存：len=%d", len(ar1))
	}

	alpha.Status.Count = 2
	ar3 := a.Hist().AllHistRows()
	if len(ar3) <= len(ar1) || ar3[0].Kind != AllHeader || ar3[0].Title != i18n.T("未提交的改动") {
		t.Fatalf("仓库变脏后 AllHistRows 未更新：%+v", ar3[:min(3, len(ar3))])
	}

	oldLang := i18n.Lang()
	t.Cleanup(func() { i18n.Set(oldLang) })
	i18n.Set("en")
	ar4 := a.Hist().AllHistRows()
	if ar4[0].Title == ar3[0].Title {
		t.Fatalf("切换语言后 AllHistRows 缓存未刷新：%q", ar4[0].Title)
	}
}

// TestHardeningFSearchSummaryCachedCounts 验证 SearchSummary / Count / Dismissed 缓存与变更一致，且 close 停掉 followTimer。
func TestHardeningFSearchSummaryCachedCounts(t *testing.T) {
	a := Blank()
	s := &a.Ws.Search
	ms := []search.Match{
		{Repo: "one", Root: "/r", Path: "a.go", Line: 1, Col: 0, Len: 3},
		{Repo: "one", Root: "/r", Path: "a.go", Line: 2, Col: 0, Len: 3},
		{Repo: "one", Root: "/r", Path: "b.go", Line: 1, Col: 0, Len: 3},
	}
	s.show(search.Result{Matches: ms, Files: 2}, search.Query{Text: "foo"})

	if n, f := s.Count(); n != 3 || f != 2 || s.Dismissed() != 0 {
		t.Fatalf("初始统计不对：n=%d f=%d dis=%d", n, f, s.Dismissed())
	}
	if sum, failed := a.Search().SearchSummary(); failed || !strings.HasPrefix(sum, "3 处，2 个文件") {
		t.Fatalf("SearchSummary = %q failed=%v", sum, failed)
	}

	a.Search().DismissMatch(0)
	if n, f := s.Count(); n != 2 || f != 2 || s.Dismissed() != 1 {
		t.Fatalf("排除 1 处后：n=%d f=%d dis=%d", n, f, s.Dismissed())
	}
	a.Search().DismissFile(2)
	if n, f := s.Count(); n != 1 || f != 1 || s.Dismissed() != 2 {
		t.Fatalf("排除文件后：n=%d f=%d dis=%d", n, f, s.Dismissed())
	}

	// close 应停掉 followTimer 并调用 replaceCancel
	canceled := false
	s.followTimer = time.AfterFunc(time.Hour, func() {})
	s.replaceCancel = func() { canceled = true }
	s.close()
	if s.followTimer != nil || !canceled || s.replaceCancel != nil {
		t.Fatalf("close 未清理 followTimer/replaceCancel：timer=%v canceled=%v", s.followTimer, canceled)
	}
}

// TestHardeningFReplaceConfinedPath 验证替换会拒绝父目录符号链接逃逸到仓库外或指向 .git 的路径
// （即使目标文件本身不是符号链接，且无论是否已在编辑器里打开）。
func TestHardeningFReplaceConfinedPath(t *testing.T) {
	r := testutil.NewRepo(t, "confine")
	r.Write("real.txt", "foo ok\n")
	r.Commit("init")

	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("foo secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 父目录是符号链接，目标 secret.txt 本身是普通文件：os.Lstat(sub/secret.txt) 看不出符号链接，必须靠 ConfinedPath 拦住
	if err := os.Symlink(outsideDir, filepath.Join(r.Root, "esc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(r.Root, ".git"), filepath.Join(r.Root, "dotgit")); err != nil {
		t.Fatal(err)
	}

	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	rp := a.Ws.Repos[0]

	m, err := search.Compile(search.Query{Text: "foo"})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 后台 replaceOnDisk 拒绝父目录符号链接逃逸
	job := diskJob{
		repo: rp, name: rp.Name, root: rp.Root, rel: "esc/secret.txt",
		ms: []search.Match{{Repo: rp.Name, Root: rp.Root, Path: "esc/secret.txt", Line: 0, Col: 0, Len: 3, Span: 3}},
	}
	done := replaceOnDisk(job, m, "bar", 1<<20)
	if done.res.err == nil || done.res.wrote {
		t.Fatalf("replaceOnDisk 应拒绝父目录符号链接逃逸：%+v", done.res)
	}
	if got, _ := os.ReadFile(outsideFile); string(got) != "foo secret\n" {
		t.Fatalf("仓库外文件被改写了：%q", got)
	}

	// 2. 后台 replaceOnDisk 拒绝指向 .git 的符号链接
	gitCfg := filepath.Join(r.Root, ".git", "config")
	beforeCfg, err := os.ReadFile(gitCfg)
	if err != nil {
		t.Fatal(err)
	}
	gitJob := diskJob{
		repo: rp, name: rp.Name, root: rp.Root, rel: "dotgit/config",
		ms: []search.Match{{Repo: rp.Name, Root: rp.Root, Path: "dotgit/config", Line: 0, Col: 0, Len: 3, Span: 3}},
	}
	gitDone := replaceOnDisk(gitJob, m, "bar", 1<<20)
	if gitDone.res.err == nil || gitDone.res.wrote {
		t.Fatalf("replaceOnDisk 应拒绝 .git 路径：%+v", gitDone.res)
	}
	if afterCfg, _ := os.ReadFile(gitCfg); string(afterCfg) != string(beforeCfg) {
		t.Fatal(".git/config 被改写了")
	}

	// 3. 已打开在编辑器里的父目录逃逸文件也必须被 replaceIn 拒绝
	d := a.Ed().OpenFile(rp, "esc/secret.txt", true)
	wait("读逃逸文件", func() bool { return !d.Loading && d.Buf != nil })
	a.Ws.Search.matcher = m
	a.Ws.Search.Replace = "bar"
	res := a.Search().replaceIn(rp.Root, "esc/secret.txt", job.ms)
	if res.err == nil || res.wrote || d.Modified() {
		t.Fatalf("replaceIn 应拒绝已打开的父目录逃逸文件：res=%+v modified=%v", res, d.Modified())
	}
	if got, _ := os.ReadFile(outsideFile); string(got) != "foo secret\n" {
		t.Fatalf("仓库外文件被 replaceIn 改写了：%q", got)
	}
}

// TestHardeningFCommandCacheAndMenuSig 验证 Find O(1)、WindowKeys 缓存、findTermCommand 和 ProfileSig。
func TestHardeningFCommandCacheAndMenuSig(t *testing.T) {
	for _, c := range Commands {
		if got := Find(c.ID); got != c {
			t.Fatalf("Find(%q) = %v，期望 %v", c.ID, got, c)
		}
	}
	if Find("no.such.command") != nil {
		t.Fatal("不存在的命令应返回 nil")
	}

	wk1 := WindowKeys()
	wk2 := WindowKeys()
	if len(wk1) == 0 || &wk1[0] != &wk2[0] {
		t.Fatal("WindowKeys 连续两次调用应返回缓存切片")
	}

	// 终端快捷键 O(1) 查找
	if got := findTermCommand(nil, ui.Cmd, ui.KeyK); got == nil || got.ID != "term.clear" {
		t.Fatalf("findTermCommand(⌘K) = %v，期望 term.clear", got)
	}
	if got := findTermCommand(nil, 0, 0); got != nil {
		t.Fatalf("findTermCommand(0, 0) = %v，期望 nil", got)
	}

	// menuSignature 使用 ProfileSig：增删终端配置后签名变化
	a := Blank()
	sig1 := a.menuSignature()
	a.W.Shared.Settings.TermProfiles = []workspace.TermProfile{{Name: "fish", Shell: "/bin/sh"}}
	sig2 := a.menuSignature()
	if sig1 == sig2 {
		t.Fatalf("增加终端配置后 menuSignature 未变化：%x", sig1)
	}
}

// TestHardeningFPaletteFileItemsTop100 验证 fileItems 使用 ScorePath + top-100 堆后排序、高亮和计数准确。
func TestHardeningFPaletteFileItemsTop100(t *testing.T) {
	a := Blank()
	rp := repo.New("/tmp/bigrepo")
	paths := make([]string, 250)
	for i := range paths {
		paths[i] = fmt.Sprintf("pkg/dir%02d/file_%03d.go", i%10, i)
	}
	FilesOf(rp).Loaded = true
	FilesOf(rp).Paths = paths
	a.Ws.Repos = []*Repo{rp}

	items, note := a.Palette().fileItems("file", docs.Jump{}, false)
	if len(items) != maxPaletteItems {
		t.Fatalf("fileItems 长度 = %d，期望 %d", len(items), maxPaletteItems)
	}
	if !strings.Contains(note, "250") || !strings.Contains(note, "100") {
		t.Fatalf("fileItems 提示应包含总数和上限：%q", note)
	}
	for i, it := range items {
		if len(it.Hits) != 4 {
			t.Fatalf("第 %d 项 %q 缺少高亮下标：%v", i, it.Text, it.Hits)
		}
	}
}

// TestHardeningFWatchSkipsBranchesAndBaseOnSave 验证 filesOnly 刷新跳过 Branches/Tags 与 git.Blob，
// 同时保留已有 Branches 与 d.Base 不被清空。
func TestHardeningFWatchSkipsBranchesAndBaseOnSave(t *testing.T) {
	r := testutil.NewRepo(t, "savefast")
	r.Write("a.go", "package a\n\nvar X = 1\n")
	r.Commit("init")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	rp := a.Ws.Repos[0]

	a.Repos().RefreshRepo(rp, WhyOpen)
	wait("首次刷新", func() bool { return rp.Loaded && !rp.Loading && len(rp.Branches) > 0 })
	origBranches := slices.Clone(rp.Branches)

	d := a.Ed().OpenFile(rp, "a.go", true)
	wait("读文件和 HEAD 基准", func() bool { return !d.Loading && !d.BasePending && d.Buf != nil && d.Base != nil })
	origBase, origSum := d.Base, d.BaseSum

	d.Buf.Set("package a\n\nvar X = 2\n")
	if err := a.Ed().WriteDoc(d, false); err != nil {
		t.Fatalf("保存失败：%v", err)
	}
	wait("保存后刷新完", func() bool { return !rp.Loading })

	if !slices.Equal(rp.Branches, origBranches) {
		t.Fatalf("WhySave 后 Branches 被清空或改变：%v vs %v", rp.Branches, origBranches)
	}
	if d.Base != origBase || d.BaseSum != origSum {
		t.Fatalf("WhySave 后 HEAD 基准不应被清空或重建：base=%v sum=%v", d.Base, d.BaseSum)
	}
	if got := rp.Status.Count; got != 1 {
		t.Fatalf("WhySave 后应检测到 1 处改动，实际 %d", got)
	}
	_ = files.ErrOutsideRoot
}
