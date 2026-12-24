package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/app/langclient"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/testutil"
)

// 本地历史：这里的状态目录都是 t.TempDir()，history 子目录跟着测试删掉。

// localClock 把这个窗口的本地历史换成一只手拨的钟（从 at 开始），返回拨钟的函数。
func localClock(a *App, at time.Time) func(d time.Duration) {
	now := at
	a.Hist().LocalHist().Now = func() time.Time { return now }
	return func(d time.Duration) { now = now.Add(d) }
}

// localWhys 是 abs 现在的条目（旧的在前）的 why 和内容。
func localWhys(t *testing.T, a *App, abs string) (whys, texts []string) {
	t.Helper()
	s := a.Hist().LocalHist()
	for _, e := range s.Load(abs).Entries {
		data, err := s.Content(abs, e)
		if err != nil {
			t.Fatalf("读 %s 的 %d：%v", abs, e.T, err)
		}
		whys, texts = append(whys, e.Why), append(texts, string(data))
	}
	return whys, texts
}

// 保存（⌘S、退出时的全部保存、自动保存、格式化后保存）都经 diskWrite 记：第一次先记保存前磁盘上的那份，
// 10 s 内连着存的合成一条，内容没变的不记。
func TestLocalHistorySave(t *testing.T) {
	r0 := testutil.NewRepo(t, "lh")
	r0.Write("n.txt", "原来的\n")
	r0.Write("a.go", "package a\n")
	r0.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	r := a.Ws.Current()
	tick := localClock(a, time.Date(2026, 11, 1, 9, 0, 0, 0, time.Local))
	abs := filepath.Join(r0.Root, "n.txt")
	d := a.Ed().OpenFile(r, "n.txt", true)
	wait("读文件", func() bool { return !d.Loading })
	check := func(what string, whys, texts []string) {
		t.Helper()
		gw, gt := localWhys(t, a, abs)
		if !slices.Equal(gw, whys) || !slices.Equal(gt, texts) {
			t.Fatalf("%s：%q %q，要 %q %q", what, gw, gt, whys, texts)
		}
	}

	d.Buf.Set("一\n")
	if err := a.Ed().WriteDoc(d, true); err != nil {
		t.Fatal(err)
	}
	check("第一次保存", []string{"disk", "save"}, []string{"原来的\n", "一\n"})
	tick(3 * time.Second)
	d.Buf.Set("二\n")
	a.Ed().WriteDoc(d, true)
	check("10 s 内再存", []string{"disk", "save"}, []string{"原来的\n", "二\n"})
	tick(time.Minute)
	a.Ed().WriteDoc(d, true)
	check("没改又存", []string{"disk", "save"}, []string{"原来的\n", "二\n"})

	// 别的程序改了磁盘：再存前先记它那份
	os.WriteFile(abs, []byte("外面改的\n"), 0o644)
	a.Ed().Reload(d)
	wait("重读", func() bool { return !d.Loading && d.Buf.String() == "外面改的\n" })
	d.Buf.Set("三\n")
	a.Ed().SaveAll()
	check("全部保存", []string{"disk", "save", "disk", "save"}, []string{"原来的\n", "二\n", "外面改的\n", "三\n"})

	tick(time.Minute)
	a.W.Shared.Settings.AutoSave = "delay"
	d.Buf.Set("四\n")
	a.Ed().AutoSaveTick()
	a.Ws.Editor.autoVer[d] = autoSave{d.Buf.Version(), time.Now().Add(-AutoSaveDelay)}
	a.Ed().AutoSaveTick()
	if d.Modified() {
		t.Fatal("自动保存没存")
	}
	check("自动保存", []string{"disk", "save", "disk", "save", "save"}, []string{"原来的\n", "二\n", "外面改的\n", "三\n", "四\n"})
	a.W.Shared.Settings.AutoSave = ""

	// 格式化后保存：记的是格式化过的
	s := &a.W.Shared.Settings
	s.FormatOnSave, s.Formatters = true, map[string]string{"Go": "tr a-z A-Z"}
	g := a.Ed().OpenFile(r, "a.go", true)
	wait("读 a.go", func() bool { return !g.Loading })
	g.Buf.Set("package a\nvar x\n")
	a.Ed().Save(g)
	wait("格式化后保存", func() bool { return !langclient.FormatOf(g).Running && !g.Modified() })
	if gw, gt := localWhys(t, a, filepath.Join(r0.Root, "a.go")); !slices.Equal(gw, []string{"disk", "save"}) || gt[1] != "PACKAGE A\nVAR X\n" {
		t.Fatalf("格式化后保存：%q %q", gw, gt)
	}
	wait("空闲", idle(r))
}

// 文件历史里本地行和提交按时间排（新的在前），没读完的提交后面先不列；仓库外、未跟踪的文件是路径模式；
// 应用里改名，本地历史跟着挪。
func TestLocalHistoryRows(t *testing.T) {
	r0 := testutil.NewRepo(t, "rows")
	base := time.Date(2026, 10, 1, 9, 0, 0, 0, time.Local)
	r0.Write("f.txt", "一\n")
	r0.CommitAt("c1", base)
	r0.Write("f.txt", "一\n二\n")
	r0.CommitAt("c2", base.Add(2*time.Hour))
	r0.Write("u.txt", "未跟踪\n")
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	r := a.Ws.Current()
	s := a.Hist().LocalHist()
	abs := filepath.Join(r0.Root, "f.txt")
	for i, h := range []int{-1, 1, 3} { // 比 c1 早、c1 和 c2 之间、比 c2 晚
		at := base.Add(time.Duration(h) * time.Hour)
		s.Now = func() time.Time { return at }
		if _, _, err := s.Record(abs, []byte(strings.Repeat("x", i+1)), history.WhySave); err != nil {
			t.Fatal(err)
		}
	}
	s.Now = nil

	a.Hist().ShowFileHistory(r, "f.txt", false)
	wait("读文件历史", func() bool { return HistOf(r).Loaded && !HistOf(r).Loading })
	es := HistOf(r).Local
	local := func(kind HistKind, i int) HistKey { return HistKey{Kind: kind, Repo: r, T: es[i].T} }
	want := []HistKey{local(HistDay, 2), local(HistLocal, 2), commitKey(r, 0), local(HistLocal, 1), commitKey(r, 1), local(HistLocal, 0)}
	if got := HistRows(r); !slices.Equal(got, want) || HistOf(r).localFor != abs {
		t.Fatalf("混排 %v，要 %v（localFor %q）", got, want, HistOf(r).localFor)
	}
	if h := HistOf(r); !h.LocalPass(es[1].Time()) || h.LocalPass(es[2].Time()) || h.LocalPass(es[0].Time()) {
		t.Error("竖线只该穿过两个提交中间的那条")
	}
	HistOf(r).Done = false // 提交没读完：比最后一个读到的还早的先不列
	if got := HistRows(r); !slices.Equal(got[:5], want[:5]) || len(got) != 6 || got[5].Kind != HistTail {
		t.Errorf("没读完时 %v", got)
	}
	HistOf(r).Done = true

	// 选中本地行：开只读比较（预览），快照是那一条
	sel := local(HistLocal, 1)
	a.Hist().Pick(ListHistory, r, sel)
	d := a.Ed().CurrentDoc()
	if d == nil || d.Kind != docs.Compare || d.Snapshot != HistOf(r).Local[1].T || d.Compare.Right != abs || d.Pinned {
		t.Fatalf("比较标签 %+v", d)
	}
	wait("读比较", func() bool { return !d.Loading })
	if d.DiffModel == nil || d.Info != "" {
		t.Errorf("比较没读出来：%q", d.Info)
	}

	// 保存这个文件：右栏跟着多一行，选中的那条还选着
	f := a.Ed().OpenFile(r, "f.txt", true)
	wait("读文件", func() bool { return !f.Loading })
	f.Buf.Set("改了\n")
	a.Ed().WriteDoc(f, true)
	if len(HistOf(r).Local) != 5 || HistOf(r).Sel != sel || !slices.Contains(HistRows(r), sel) {
		t.Fatalf("保存后 %d 条，选中 %v", len(HistOf(r).Local), HistOf(r).Sel)
	}

	// 跟踪的文件走文件历史；未跟踪的、仓库外的是路径模式
	a.Hist().ShowLocalHistory(abs)
	if a.Ws.Hist.LocalPath != "" || HistOf(r).Path != "f.txt" {
		t.Errorf("跟踪的文件：%q %q", a.Ws.Hist.LocalPath, HistOf(r).Path)
	}
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", func() bool { return idle(r)() && ChangedIn(r, "u.txt") == '?' })
	u := filepath.Join(r0.Root, "u.txt")
	s.Record(u, []byte("未跟踪\n"), history.WhyDisk)
	a.Hist().ShowLocalHistory(u)
	if a.Ws.Hist.LocalPath != u || len(a.Ws.Hist.Local) != 1 || !a.W.Lay.RightBar {
		t.Errorf("未跟踪的：%q %d", a.Ws.Hist.LocalPath, len(a.Ws.Hist.Local))
	}
	sel = a.Hist().LocalRows()[1] // 路径模式多了一条，选着的还是原来那条
	a.Ws.Hist.LocalSel = sel
	s.Record(u, []byte("未跟踪，改了\n"), history.WhySave)
	a.Hist().localChanged(u)
	if rows := a.Hist().LocalRows(); len(rows) != 4 || rows[2] != sel || a.Hist().Picked(ListLocal, nil) != sel {
		t.Errorf("多了一条后 %v，选中 %v", rows, a.Ws.Hist.LocalSel)
	}
	out := filepath.Join(t.TempDir(), "out.txt")
	a.Hist().ShowLocalHistory(out)
	if a.Ws.Hist.LocalPath != out || len(a.Ws.Hist.Local) != 0 {
		t.Errorf("仓库外的：%q %d", a.Ws.Hist.LocalPath, len(a.Ws.Hist.Local))
	}

	// 改名跟着挪（路径模式开着的也换过去）
	a.Hist().ShowLocalHistory(u)
	if err := a.Tree().rename(r, "u.txt", "v.txt"); err != nil {
		t.Fatal(err)
	}
	v := filepath.Join(r0.Root, "v.txt")
	if a.Ws.Hist.LocalPath != v {
		t.Fatalf("路径模式没马上换过去：%q", a.Ws.Hist.LocalPath)
	}
	wait("挪本地历史", func() bool { return len(a.Ws.Hist.Local) == 3 })
	es = s.Load(v).Entries
	if len(s.Load(u).Entries) != 0 || len(es) != 3 || es[2].Why != history.WhyRename || es[2].From != u || a.Ws.Hist.LocalPath != v {
		t.Fatalf("改名后 %+v，路径模式 %q", es, a.Ws.Hist.LocalPath)
	}
	if LocalTitle(es[2]) != "改名自 u.txt" {
		t.Errorf("改名条的标题 %q", LocalTitle(es[2]))
	}
	a.Hist().ShowFileHistory(r, "f.txt", false)
	if a.Ws.Hist.LocalPath != "" {
		t.Error("看文件历史时路径模式没退出")
	}
	wait("空闲", func() bool { return idle(r)() && !HistOf(r).Loading })
}

// 恢复：先记磁盘上现在的那份（恢复前），写回去，开着的标签重读；有没保存的改动先问；比较标签上的按钮也是它。
func TestLocalHistoryRestore(t *testing.T) {
	r0 := testutil.NewRepo(t, "rs")
	r0.Write("r.txt", "v1\n")
	r0.Commit("初始")
	os.Chmod(filepath.Join(r0.Root, "r.txt"), 0o600)
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	r := a.Ws.Current()
	at := time.Date(2026, 11, 1, 14, 32, 0, 0, time.Local)
	tick := localClock(a, at)
	stamp := LocalStamp(at) // 当天是 14:32，过了那天是 11-01 14:32：期望跟着它拼，不按跑测试的日子挂
	abs := filepath.Join(r0.Root, "r.txt")
	d := a.Ed().OpenFile(r, "r.txt", true)
	wait("读文件", func() bool { return !d.Loading })
	d.Buf.Set("v2\n")
	a.Ed().WriteDoc(d, true)
	tick(time.Minute)
	os.WriteFile(abs, []byte("v3\n"), 0o600) // 别的程序改的
	es := a.Hist().LocalHist().Load(abs).Entries

	a.Hist().RestoreLocal(abs, es[0])
	if got := testutil.ReadFile(t, abs); got != "v1\n" {
		t.Fatalf("恢复后磁盘上 %q", got)
	}
	if fi, _ := os.Stat(abs); fi.Mode().Perm() != 0o600 {
		t.Errorf("权限变成了 %v", fi.Mode().Perm())
	}
	if a.Ws.saying.Text != "已恢复到 "+stamp+" 的那一份（恢复前的留在本地历史里）" {
		t.Errorf("toast %q", a.Ws.saying.Text)
	}
	wait("标签重读", func() bool { return !d.Loading && d.Buf.String() == "v1\n" })
	whys, texts := localWhys(t, a, abs)
	if !slices.Equal(whys, []string{"disk", "save", "restore"}) || texts[2] != "v3\n" {
		t.Fatalf("恢复前那条：%q %q", whys, texts)
	}

	// 有没保存的改动：先问，点了才恢复（磁盘上那份照样记）
	d.Buf.Set("没存的\n")
	a.Hist().RestoreLocal(abs, es[1])
	if a.Win().Confirming() == nil || a.Win().Confirming().Button != "恢复" || !strings.Contains(a.Win().Confirming().Title, "恢复 r.txt，丢掉没保存的改动？") {
		t.Fatalf("没先问：%+v", a.Win().Confirming())
	}
	if testutil.ReadFile(t, abs) != "v1\n" {
		t.Fatal("还没确认就恢复了")
	}
	a.Win().Accept()
	wait("标签重读", func() bool { return !d.Loading && d.Buf.String() == "v2\n" && !d.Modified() })

	// 比较标签：恢复到这一份；这一条删掉了的提示
	tick(time.Minute)
	c := a.Hist().OpenLocalCompare(abs, es[0], true)
	if c.Title != "r.txt · "+stamp+" 的本地历史 ↔ r.txt" || c.Snapshot != es[0].T {
		t.Errorf("比较标签 %q %d", c.Title, c.Snapshot)
	}
	a.Hist().RestoreSnapshot(c)
	if testutil.ReadFile(t, abs) != "v1\n" {
		t.Fatal("比较标签上恢复没写回")
	}
	ro := a.Hist().OpenLocalFile(abs, es[0])
	wait("读那一份", func() bool { return !ro.Loading })
	if ro.Editable() || ro.Buf.String() != "v1\n" || ro.Title != "r.txt · "+stamp || ro.Lang != d.Lang {
		t.Errorf("编辑器里打开那一份：可改 %v %q %q %q", ro.Editable(), ro.Buf.String(), ro.Title, ro.Lang)
	}
	// 同一毫秒记下的别的文件的那一条（全部替换一次写好几个文件）不跟着关
	other := filepath.Join(r.Root, "other.txt")
	oes, _, err := a.Hist().LocalHist().Record(other, []byte("别的\n"), "save")
	if err != nil {
		t.Fatal(err)
	}
	oro := a.Hist().OpenLocalFile(other, oes[0])
	oro.Snapshot = es[0].T
	before := len(a.Hist().LocalHist().Load(abs).Entries)
	a.Hist().DeleteLocal(abs, es[0])
	if n := len(a.Hist().LocalHist().Load(abs).Entries); n != before {
		t.Errorf("还没答就删了：%d 条剩 %d 条", before, n)
	}
	if req := confirm(t, a, wait, "删除 r.txt 在 "+stamp+" 的那一份？"); !req.Danger {
		t.Error("删一条本地历史该是红的")
	}
	if n := len(a.Hist().LocalHist().Load(abs).Entries); n != before-1 {
		t.Errorf("答了以后：%d 条剩 %d 条", before, n)
	}
	if slices.Contains(a.Ed().AllDocs(), c) || slices.Contains(a.Ed().AllDocs(), ro) {
		t.Error("删掉的那条的标签还开着")
	}
	if !slices.Contains(a.Ed().AllDocs(), oro) {
		t.Error("别的文件的那一条的标签也关了")
	}
	c.Snapshot = es[0].T
	a.Hist().RestoreSnapshot(c)
	if a.Ws.saying.Text != "这一条本地历史已经没有了" {
		t.Errorf("删掉的那条：%q", a.Ws.saying.Text)
	}
	wait("空闲", idle(r))
}

// 磁盘上现在的那份太大、记不进本地历史：恢复先红色确认、照实说找不回来，toast 不说"留在本地历史里"；
// 问的时候还小、点下去之前变大了的不恢复。
func TestLocalHistoryRestoreBig(t *testing.T) {
	r0 := testutil.NewRepo(t, "big")
	r0.Write("b.txt", "v1\n")
	r0.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	r := a.Ws.Current()
	at := time.Date(2026, 11, 1, 14, 32, 0, 0, time.Local)
	localClock(a, at)
	abs := filepath.Join(r0.Root, "b.txt")
	d := a.Ed().OpenFile(r, "b.txt", true)
	wait("读文件", func() bool { return !d.Loading })
	d.Buf.Set("v2\n")
	a.Ed().WriteDoc(d, true)
	es := a.Hist().LocalHist().Load(abs).Entries
	big := strings.Repeat("大文件的一行\n", history.MaxSnapshot/10)
	os.WriteFile(abs, []byte(big), 0o644)
	n := len(es)

	a.Hist().RestoreLocal(abs, es[0])
	q := a.Win().Confirming()
	if q == nil || !q.Danger || q.Button != "恢复" || !strings.Contains(q.Message, "不会留下来") {
		t.Fatalf("太大的没先问 / 没照实说：%+v", q)
	}
	a.Win().Cancel()
	if testutil.ReadFile(t, abs) != big {
		t.Fatal("取消了还恢复了")
	}
	a.Hist().RestoreLocal(abs, es[0])
	a.Win().Accept()
	if testutil.ReadFile(t, abs) != "v1\n" || a.Ws.saying.Text != "已恢复到 "+LocalStamp(at)+" 的那一份" {
		t.Fatalf("确认后磁盘 %d 字节，toast %q", len(testutil.ReadFile(t, abs)), a.Ws.saying.Text)
	}
	if got := len(a.Hist().LocalHist().Load(abs).Entries); got != n {
		t.Errorf("太大的那份不该记，条目 %d → %d", n, got)
	}

	// 问的时候还小（有没保存的改动才问），点下去之前变大了：不恢复
	wait("标签重读", func() bool { return !d.Loading && d.Buf.String() == "v1\n" })
	d.Buf.Set("没存的\n")
	a.Hist().RestoreLocal(abs, es[1])
	if q := a.Win().Confirming(); q == nil || strings.Contains(q.Message, "不会留下来") {
		t.Fatalf("小文件的确认：%+v", q)
	}
	os.WriteFile(abs, []byte(big), 0o644)
	a.Win().Accept()
	if testutil.ReadFile(t, abs) != big || a.Win().Alerting() == nil || !strings.Contains(a.Win().AlertShown().Msg, "变大了") {
		t.Fatalf("变大了还恢复了：提示 %+v", a.Win().AlertShown())
	}
	a.Win().Dismiss(a.Win().Alerting())

	// 恢复删掉的文件，原处又有了一个大的：确认里照实说（标签还有没保存的改动，标题先说这个）
	a.Hist().RestoreDeleted(abs)
	if q := a.Win().Confirming(); q == nil || !strings.Contains(q.Title, "没保存的改动") || !strings.Contains(q.Message, "不会留下来") {
		t.Fatalf("恢复删掉的文件：%+v", q)
	}
	a.Win().Cancel()
	wait("空闲", idle(r))
}

// 删掉的文件：>restore 列出来，选了写回原处并打开；原处又有了的先问。
func TestRestoreDeleted(t *testing.T) {
	r0 := testutil.NewRepo(t, "del")
	r0.Write("keep.txt", "留着\n")
	r0.Write("sub/gone.txt", "旧的\n")
	r0.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	r := a.Ws.Current()
	at := time.Date(2026, 11, 1, 9, 5, 0, 0, time.Local)
	localClock(a, at)
	gone := filepath.Join(r0.Root, "sub", "gone.txt")
	d := a.Ed().OpenFile(r, "sub/gone.txt", true)
	wait("读文件", func() bool { return !d.Loading })
	d.Buf.Set("新的\n")
	a.Ed().WriteDoc(d, true)
	a.Ed().CloseDoc(d)
	k := a.Ed().OpenFile(r, "keep.txt", true)
	wait("读文件", func() bool { return !k.Loading })
	k.Buf.Set("还在\n")
	a.Ed().WriteDoc(k, true)

	// 删掉的文件在后台读：重读一次，等读好了再列
	deleted := func(q string) ([]PaletteItem, string) {
		t.Helper()
		a.Hist().forgetDeleted()
		if _, hint := a.Hist().deletedItems(q); hint != "正在读本地历史…" {
			t.Fatalf("第一次就同步读了：%q", hint)
		}
		wait("读删掉的文件", func() bool { _, ok := a.Hist().deletedFiles(); return ok })
		return a.Hist().deletedItems(q)
	}
	if items, hint := deleted(""); len(items) != 0 || hint != "本地历史里没有删掉的文件" {
		t.Fatalf("没删的时候 %v %q", itemTexts(items), hint)
	}
	os.RemoveAll(filepath.Join(r0.Root, "sub"))
	items, _ := deleted("gone")
	if len(items) != 1 || items[0].Kind != ItemDeleted || items[0].path != gone || !strings.HasPrefix(items[0].Detail, "2 条 · ") {
		t.Fatalf("删掉的 %+v", items)
	}
	if items, _ := deleted("keep"); len(items) != 0 {
		t.Errorf("还在的也列了：%v", itemTexts(items))
	}

	// 面板里敲字：只在打开后读好的那份里找，不每个字都走一遍本地历史（这期间删掉的 keep.txt 不出来）
	a.Palette().OpenPalette(">restore ")
	a.Palette().UpdatePalette()
	wait("面板读好删掉的文件", func() bool { a.Palette().UpdatePalette(); return len(a.Ws.Palette.Items) == 1 })
	os.Remove(filepath.Join(r0.Root, "keep.txt"))
	for _, q := range []string{"k", "ke", "kee", "keep"} {
		a.Ws.Palette.Text = ">restore " + q
		a.Palette().UpdatePalette()
		if slices.ContainsFunc(a.Ws.Palette.Items, func(it PaletteItem) bool { return filepath.Base(it.path) == "keep.txt" }) ||
			a.Ws.Palette.Note == "正在读本地历史…" {
			t.Fatalf("敲 %q 时重读了：%v %q", q, itemTexts(a.Ws.Palette.Items), a.Ws.Palette.Note)
		}
	}
	a.Palette().ClosePalette()
	a.Palette().OpenPalette(">restore keep")
	wait("重开面板重读", func() bool { a.Palette().UpdatePalette(); return len(a.Ws.Palette.Items) == 1 })
	os.WriteFile(filepath.Join(r0.Root, "keep.txt"), []byte("还在\n"), 0o644)

	a.Palette().ClosePalette()
	a.Palette().OpenPalette(">restore gone")
	wait("面板读好删掉的文件", func() bool { a.Palette().UpdatePalette(); return len(a.Ws.Palette.Items) == 1 })
	a.Palette().AcceptPalette(a.Ws.Palette.Sel)
	if got := testutil.ReadFile(t, gone); got != "新的\n" {
		t.Fatalf("恢复后 %q", got)
	}
	if c := a.Ed().CurrentDoc(); c == nil || c.Abs != gone || a.Ws.saying.Text != "已恢复 gone.txt（"+LocalStamp(at)+" 的那一份）" {
		t.Fatalf("没打开 / toast %q", a.Ws.saying.Text)
	}

	// 原处又有了：先问
	os.WriteFile(gone, []byte("又写了\n"), 0o644)
	a.Hist().RestoreDeleted(gone)
	if a.Win().Confirming() == nil || a.Win().Confirming().Button != "覆盖" || testutil.ReadFile(t, gone) != "又写了\n" {
		t.Fatalf("没先问：%+v", a.Win().Confirming())
	}
	a.Win().Cancel()

	// 磁盘上又被删了、开着的标签改过没保存：恢复会丢掉这些改动，也先问
	c := a.Ed().CurrentDoc()
	wait("读文件", func() bool { return !c.Loading })
	os.Remove(gone)
	c.Buf.Set("没保存的\n")
	a.Hist().RestoreDeleted(gone)
	if a.Win().Confirming() == nil || a.Win().Confirming().Button != "恢复" || c.Buf.String() != "没保存的\n" {
		t.Fatalf("有没保存的改动没先问：%+v", a.Win().Confirming())
	}
	a.Win().Cancel()
	wait("空闲", idle(r))
}

// 不记的：关了的、状态目录里的、.git 下的、图片、files.exclude 藏掉的、太大的；没状态目录时照常保存。
func TestLocalHistoryExclude(t *testing.T) {
	r0 := testutil.NewRepo(t, "ex")
	r0.Write(".vscode/settings.json", "{\"files.exclude\": {\"*.log\": true}}\n")
	r0.Write("a.txt", "a\n")
	r0.Write("big.txt", strings.Repeat("x", history.MaxSnapshot+1))
	r0.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	r := a.Ws.Current()
	a.Tree().EnsureFiles(r)
	wait("读文件树", func() bool { return FilesOf(r).Loaded && !FilesOf(r).Loading })
	at := func(p string) string { return filepath.Join(r0.Root, p) }
	for p, want := range map[string]bool{
		at("a.txt"): true, at("x.log"): false, at("sub/y.log"): true, at(".git/config"): false, at("p.png"): false,
		filepath.Join(a.W.StateDir, "state.json"): false, filepath.Join(t.TempDir(), "外面.txt"): true,
	} {
		if got := a.Hist().keepsHistory(p); got != want {
			t.Errorf("keepsHistory(%s) = %v，要 %v", p, got, want)
		}
	}

	big := a.Ed().OpenFile(r, "big.txt", true)
	wait("读文件", func() bool { return !big.Loading })
	big.Buf.Set(big.Buf.String() + "y")
	if err := a.Ed().WriteDoc(big, true); err != nil {
		t.Fatal(err)
	}
	if n := len(a.Hist().LocalHist().Load(at("big.txt")).Entries); n != 0 {
		t.Errorf("太大的记了 %d 条", n)
	}

	a.W.Shared.Settings.NoLocalHistory = true
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读文件", func() bool { return !d.Loading })
	d.Buf.Set("b\n")
	a.Ed().WriteDoc(d, true)
	if n := len(a.Hist().LocalHist().Load(at("a.txt")).Entries); n != 0 || a.Hist().keepsHistory(at("a.txt")) {
		t.Errorf("关了还记了 %d 条", n)
	}
	wait("空闲", idle(r))

	// 没有状态目录：不记、照常保存，菜单里的几项是灰的
	b, wait2 := newTestAppIn(t, testutil.Workspace(t, r0.Root), "")
	if b.Hist().LocalHist() != nil || hasLocalHist(b) {
		t.Fatal("没状态目录也有本地历史")
	}
	e := b.Ed().OpenFile(b.Ws.Current(), "a.txt", true)
	wait2("读文件", func() bool { return !e.Loading })
	e.Buf.Set("c\n")
	if err := b.Ed().WriteDoc(e, true); err != nil || testutil.ReadFile(t, at("a.txt")) != "c\n" {
		t.Fatalf("没状态目录的保存：%v", err)
	}
	wait2("空闲", idle(b.Ws.Current()))
}

// 应用里给目录改名：本地历史在后台挪（不在主线程上走遍整个本地历史目录）；本地历史的比较标签、并排的 Markdown 预览
// 跟着换到新路径，挪完了比较标签左边那份也换过去、读得出来。
func TestLocalHistoryFollowsRename(t *testing.T) {
	r0 := testutil.NewRepo(t, "mv")
	r0.Write("docs/guide.md", "# 一\n")
	r0.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	r := a.Ws.Current()
	s := a.Hist().LocalHist()
	oldAbs := filepath.Join(r0.Root, "docs", "guide.md")
	newAbs := filepath.Join(r0.Root, "notes", "guide.md")
	if _, _, err := s.Record(oldAbs, []byte("# 早先\n"), history.WhySave); err != nil {
		t.Fatal(err)
	}
	e, _ := s.Load(oldAbs).Latest()
	cmp := a.Hist().OpenLocalCompare(oldAbs, e, true)
	md := a.Ed().OpenFile(r, "docs/guide.md", true)
	wait("读文件", func() bool { return !md.Loading && !cmp.Loading })
	a.Ed().ToggleSidePreview()
	pv := a.Ed().SidePreviewOf(md)
	if pv == nil {
		t.Fatal("没开出并排预览")
	}

	block := s.Mover(filepath.Join(t.TempDir(), "x"), filepath.Join(t.TempDir(), "y"), false) // 排在前面、还没做的一次挪动
	if err := a.Tree().rename(r, "docs", "notes"); err != nil {
		t.Fatal(err)
	}
	if len(s.Load(newAbs).Entries) != 0 || len(s.Load(oldAbs).Entries) != 1 {
		t.Error("目录改名在主线程上就把本地历史挪了")
	}
	if cmp.Compare.Right != newAbs || cmp.Title != localCompareTitle(newAbs, e.T) {
		t.Errorf("比较标签的右边 %q，标题 %q", cmp.Compare.Right, cmp.Title)
	}
	if pv.Abs != newAbs || pv.Rel != "notes/guide.md" || a.Ed().SidePreviewOf(md) != pv || pv.FullTitle() != "guide.md · 预览" {
		t.Errorf("并排预览 %q %q %q", pv.Abs, pv.Rel, pv.Title)
	}
	if _, err := block(); err != nil {
		t.Fatal(err)
	}
	wait("挪完、重读比较", func() bool {
		return len(s.Load(newAbs).Entries) == 2 && !cmp.Loading && cmp.Abs != "" && filepath.Dir(cmp.Abs) == filepath.Join(s.Dir, history.Key(newAbs))
	})
	if cmp.Info != "" || cmp.DiffModel == nil {
		t.Errorf("挪完后比较读不出来：%q", cmp.Info)
	}
}

// 启动后清理过一次、一直开着又记了很多（超过总量上限的八分之一）：下一次保存后在后台再清理一次，总量回到上限以内。
func TestLocalHistoryPruneAgain(t *testing.T) {
	r0 := testutil.NewRepo(t, "again")
	r0.Write("a.txt", "a\n")
	r0.Commit("初始")
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	r := a.Ws.Current()
	s := a.Hist().LocalHist()
	s.Limit = 8 << 10
	tick := localClock(a, time.Date(2026, 11, 1, 14, 0, 0, 0, time.Local))
	for i := range 5 {
		tick(time.Minute)
		s.Record(filepath.Join(t.TempDir(), "big.bin"), []byte(strings.Repeat(string(rune('a'+i)), 3<<10)), history.WhySave)
	}
	total := func() (n int64) {
		for _, x := range s.All() {
			for _, e := range x.Entries {
				n += e.Size
			}
		}
		return n
	}
	if total() <= s.Limit {
		t.Fatalf("还没超：%d", total())
	}
	d := a.Ed().OpenFile(r, "a.txt", true)
	wait("读文件", func() bool { return !d.Loading })
	tick(time.Minute)
	d.Buf.Set("b\n")
	if err := a.Ed().WriteDoc(d, true); err != nil {
		t.Fatal(err)
	}
	wait("后台清理", func() bool { return total() <= s.Limit })
	if len(s.Load(filepath.Join(r0.Root, "a.txt")).Entries) == 0 {
		t.Error("刚存的那份也清掉了")
	}
}

// 清理掉的条目：清理的窗口里右栏重读，那一行没了；别处还列着的（之前读的）点了说"没有了"并重读，不开打不开的比较标签。
func TestLocalHistoryPruned(t *testing.T) {
	a, wait := newTestApp(t, testutil.Workspace(t, t.TempDir()))
	tick := localClock(a, time.Now().Add(-40*24*time.Hour))
	s := a.Hist().LocalHist()
	abs := filepath.Join(t.TempDir(), "外面.txt")
	s.Record(abs, []byte("很早以前"), history.WhySave)
	tick(40 * 24 * time.Hour)
	s.Record(abs, []byte("现在"), history.WhySave)
	a.Hist().ShowLocalHistory(abs)
	if len(a.Ws.Hist.Local) != 2 {
		t.Fatalf("路径模式 %d 行", len(a.Ws.Hist.Local))
	}
	stale := a.Ws.Hist.Local[0]

	a.Hist().pruneLocal(s, 30)
	wait("清理、重读", func() bool { return len(a.Ws.Hist.Local) == 1 })

	a.Ws.Hist.Local = append([]history.Entry{stale}, a.Ws.Hist.Local...) // 像别的窗口那样还列着
	n := len(a.Ed().AllDocs())
	if d := a.Hist().OpenLocalCompare(abs, stale, true); d != nil || len(a.Ed().AllDocs()) != n {
		t.Fatalf("清理掉的那条开了比较标签：%+v", d)
	}
	if a.Ws.saying.Text != "这一条本地历史已经没有了" || a.Win().AlertShown().Msg != "" || len(a.Ws.Hist.Local) != 1 {
		t.Errorf("toast %q，提示 %q，%d 行", a.Ws.saying.Text, a.Win().AlertShown().Msg, len(a.Ws.Hist.Local))
	}
}

// TestClearAllLocalHistoryAsync 验证 ClearAllLocalHistory 在后台算占用再弹红色确认，不阻塞主线程，且缓存命中时立即可弹。
func TestClearAllLocalHistoryAsync(t *testing.T) {
	r0 := testutil.NewRepo(t, "clearall")
	r0.Write("a.txt", "v1\n")
	r0.Commit("init")
	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	s := a.Hist().LocalHist()

	// 空历史：后台算完后弹 toast，不弹确认框
	a.Hist().ClearAllLocalHistory()
	wait("空历史提示", func() bool { return a.Ws.saying.Text == "还没有本地历史" })
	if a.Win().Confirming() != nil {
		t.Fatalf("空历史不应弹确认框：%+v", a.Win().Confirming())
	}

	// 写入一条本地历史：再清，后台算完弹红色确认，接受后清空并清 localUsage
	abs := filepath.Join(r0.Root, "a.txt")
	if _, _, err := s.Record(abs, []byte("v1\n"), history.WhySave); err != nil {
		t.Fatal(err)
	}
	a.Ws.Hist.localUsage = localUsage{} // 模拟冷缓存，走异步统计路径
	a.Hist().ClearAllLocalHistory()
	wait("弹出红色确认框", func() bool { return a.Win().Confirming() != nil })
	q := a.Win().Confirming()
	if !q.Danger || q.Button != "清除" {
		t.Fatalf("确认框异常：%+v", q)
	}
	a.Win().Accept()
	if a.Ws.saying.Text != "已清除本地历史" {
		t.Fatalf("toast = %q", a.Ws.saying.Text)
	}
	if _, n := s.Usage(); n != 0 {
		t.Fatalf("清空后仍有 %d 个文件", n)
	}

	// 命中 10 s 内热缓存时同步直接弹确认，不额外起后台扫描
	if _, _, err := s.Record(abs, []byte("v2\n"), history.WhySave); err != nil {
		t.Fatal(err)
	}
	a.Ws.Hist.localUsage = localUsage{bytes: 3, files: 1, at: time.Now()}
	a.Hist().ClearAllLocalHistory()
	if a.Win().Confirming() == nil || !a.Win().Confirming().Danger {
		t.Fatalf("热缓存时应立即弹出确认框：%+v", a.Win().Confirming())
	}
	a.Win().Cancel()
}

// localhist.go：拒绝仓库外深层祖先符号链接与 .git，且 macOS 上 /tmp 规范根符号链接可正常恢复。
func TestLocalHistRestorePaths(t *testing.T) {
	alpha, _, _, ws := testutil.ThreeRepos(t)
	stateDir := t.TempDir()
	a, _ := newTestAppIn(t, ws, stateDir)
	t.Cleanup(a.Close)

	// 4a. keepsHistory 拒绝 .git 与 .GIT
	if a.Hist().keepsHistory(filepath.Join(alpha.Root, ".GIT", "config")) {
		t.Fatal("keepsHistory 应拒绝大写 .GIT")
	}
	if a.Hist().keepsHistory(filepath.Join(alpha.Root, ".git")) {
		t.Fatal("keepsHistory 应拒绝 .git 尾段")
	}

	// 4b. 仓库外：祖先符号链接下面还有已存在的真子目录（ancestor_link/nested/file.txt）必须被拒绝
	base := t.TempDir()
	victim := filepath.Join(base, "victim")
	if err := os.MkdirAll(filepath.Join(victim, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	victimFile := filepath.Join(victim, "nested", "target.txt")
	if err := os.WriteFile(victimFile, []byte("original-victim\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	holder := filepath.Join(base, "holder")
	if err := os.MkdirAll(holder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(holder, "ancestor_link")); err != nil {
		t.Fatal(err)
	}
	attackPath := filepath.Join(holder, "ancestor_link", "nested", "target.txt")
	if _, err := a.Hist().checkRestoreTarget(attackPath); !errors.Is(err, files.ErrOutsideRoot) {
		t.Fatalf("深层祖先符号链接未被拦截：err=%v", err)
	}
	st := a.Hist().LocalHist()
	if _, _, err := st.Record(attackPath, []byte("restored-payload\n"), "save"); err != nil {
		t.Fatal(err)
	}
	entry, ok := st.Load(attackPath).Latest()
	if !ok {
		t.Fatal("期望记录到本地历史")
	}
	a.Hist().RestoreLocal(attackPath, entry)
	if got, _ := os.ReadFile(victimFile); string(got) != "original-victim\n" {
		t.Fatalf("RestoreLocal 穿过了深层祖先符号链接：%q", got)
	}
	a.Win().Dismiss(a.Win().Alerting())

	// 4c. 仓库外：macOS /tmp（系统根规范符号链接 /tmp -> /private/tmp）下正常恢复与恢复已删文件均应成功
	if runtime.GOOS == "darwin" {
		tmpSub, err := os.MkdirTemp("/tmp", "grove-localhist-*")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(tmpSub) })
		tmpTarget := filepath.Join(tmpSub, "deep", "note.txt")
		if _, _, err := st.Record(tmpTarget, []byte("hello from /tmp\n"), "save"); err != nil {
			t.Fatal(err)
		}
		e, ok := st.Load(tmpTarget).Latest()
		if !ok {
			t.Fatal("期望记录到本地历史")
		}
		real, err := a.Hist().checkRestoreTarget(tmpTarget)
		if err != nil || !strings.HasPrefix(real, "/private/tmp/") {
			t.Fatalf("darwin /tmp 应放行并返回 /private/tmp 路径：real=%q err=%v", real, err)
		}
		a.Hist().RestoreLocal(tmpTarget, e)
		if a.Win().Alerting() != nil {
			t.Fatalf("darwin /tmp RestoreLocal 失败：%+v", a.Win().AlertShown())
		}
		if got, err := os.ReadFile(tmpTarget); err != nil || string(got) != "hello from /tmp\n" {
			t.Fatalf("RestoreLocal 写入不对：%q %v", got, err)
		}
		// 删除后用 RestoreDeleted 写回
		_ = os.RemoveAll(filepath.Join(tmpSub, "deep"))
		a.Hist().RestoreDeleted(tmpTarget)
		if a.Win().Alerting() != nil {
			t.Fatalf("darwin /tmp RestoreDeleted 失败：%+v", a.Win().AlertShown())
		}
		if got, err := os.ReadFile(tmpTarget); err != nil || string(got) != "hello from /tmp\n" {
			t.Fatalf("RestoreDeleted 写入不对：%q %v", got, err)
		}
	}
}

// localhist.go resolveOutsideTarget：Unix 下 '\' 不能被当成路径分隔符绕过符号链接祖先校验。
func TestResolveOutsideTargetBackslash(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("仅测 Unix 反斜杠文件名语义")
	}
	holder := t.TempDir()
	victim := t.TempDir()
	symName := `dir\link`
	if err := os.Symlink(victim, filepath.Join(holder, symName)); err != nil {
		t.Fatal(err)
	}
	if real, err := resolveOutsideTarget(filepath.Join(holder, symName, "secret.txt")); !errors.Is(err, files.ErrOutsideRoot) {
		t.Fatalf("含反斜杠的符号链接目录必须被拒绝：real=%q err=%v", real, err)
	}

	// 普通含反斜杠文件名（非符号链接）仍应正常解析且保留文件名中的反斜杠
	plain := filepath.Join(holder, `plain\name.txt`)
	if err := os.WriteFile(plain, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := resolveOutsideTarget(plain)
	if err != nil {
		t.Fatalf("普通含反斜杠路径不应报错：%v", err)
	}
	if filepath.Base(got) != `plain\name.txt` {
		t.Fatalf("普通含反斜杠路径被错误切分：%q", got)
	}
}
