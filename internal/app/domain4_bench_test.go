package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/history"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/testutil"
)

// BenchmarkAllHistRows_20x1000 量 20 个仓库 × 1,000 条提交在缓存未命中时 AllHistRowsWithShown 的多路归并开销。
func BenchmarkAllHistRows_20x1000(b *testing.B) {
	a, err := New("", "")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(a.Close)

	const numRepos = 20
	const perRepo = 1000
	base := time.Now().Truncate(time.Second)

	for ri := range numRepos {
		r := repo.New(filepath.Join("/tmp/bench-d4", fmt.Sprintf("repo-%02d", ri)))
		r.Name = fmt.Sprintf("repo-%02d", ri)
		r.Loaded = true
		if ri < 2 {
			r.Status.Count = 1
		}
		h := HistOf(r)
		h.Loaded = true
		h.Done = true
		cs := make([]git.Commit, perRepo)
		for ci := range perRepo {
			// 交错时间戳并混入少量相等时间，覆盖多路归并与平局规则
			off := ci*numRepos + (ri &^ 1)
			hash := fmt.Sprintf("%02x%06x%032x", ri, ci, ci)
			cs[ci] = git.Commit{
				Hash:    hash,
				Short:   hash[:7],
				Subject: "commit",
				Date:    base.Add(-time.Duration(off) * time.Minute),
			}
		}
		h.Commits = cs
		a.Ws.Repos = append(a.Ws.Repos, r)
	}

	b.ReportAllocs()
	b.ResetTimer()
	sink := 0
	for range b.N {
		a.Ws.Hist.allCache.valid = false
		rows, shown := a.Hist().AllHistRowsWithShown()
		sink += len(rows) + shown
	}
	if sink == 0 {
		b.Fatal("应产出合并后的历史行")
	}
}

// BenchmarkGitRowsExpandedDir_2000 量展开含 2,000 个文件的未跟踪目录时 GitRows() 稳态命中缓存的每帧开销。
func BenchmarkGitRowsExpandedDir_2000(b *testing.B) {
	a, err := New("", "")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(a.Close)

	r := repo.New("/tmp/bench-d4/expanded-dir")
	r.Name = "expanded-dir"
	r.Loaded = true
	r.LoadedAt = time.Now()

	const nUnstaged = 200
	const nDirFiles = 2000
	changes := make([]git.Change, 0, nUnstaged+1)
	for i := range nUnstaged {
		changes = append(changes, git.Change{
			Kind: git.Unstaged,
			Path: fmt.Sprintf("pkg/mod%02d/file_%04d.go", i%16, i),
			Code: 'M',
		})
	}
	changes = append(changes, git.Change{
		Kind: git.Untracked,
		Path: "bigdir/",
		Code: '?',
		Dir:  true,
	})
	dirFiles := make([]string, nDirFiles)
	for i := range nDirFiles {
		dirFiles[i] = fmt.Sprintf("bigdir/sub%02d/asset_%04d.json", i%20, i)
	}
	r.Status = git.Status{
		Branch:    "main",
		Count:     len(changes),
		Unstaged:  nUnstaged,
		Untracked: 1,
		Changes:   changes,
		DirFiles:  map[string][]string{"bigdir/": dirFiles},
		DirMore:   map[string]bool{"bigdir/": false},
	}
	PanelOf(r).DirOpen = map[string]bool{"bigdir/": true}
	a.Ws.Repos = append(a.Ws.Repos, r)

	// 预热缓存，测每帧稳态命中路径
	warm := a.Git().GitRows()
	if len(warm) < nDirFiles {
		b.Fatalf("未跟踪目录未展开：仅 %d 行", len(warm))
	}

	b.ReportAllocs()
	b.ResetTimer()
	sink := 0
	for range b.N {
		rows := a.Git().GitRows()
		sink += len(rows)
	}
	if sink == 0 {
		b.Fatal("应有行")
	}
}

// BenchmarkMergeWhy500Branches 量 500 个分支对照 2,000 条 HEAD 可达提交做 MergeWhy 的查找开销。
func BenchmarkMergeWhy500Branches(b *testing.B) {
	r := repo.New("/tmp/bench-d4/merge-why")
	r.Loaded = true

	const nCommits = 2000
	const nBranches = 500
	cs := make([]git.Commit, nCommits)
	for i := range nCommits {
		// 用乘法散列模拟真实 SHA-1 均匀分布的 7 位短哈希（避免人工顺序前缀全部 7 位冲突）
		h32 := uint32(i+1) * 2654435761
		hash := fmt.Sprintf("%08x%032x", h32, i+1)
		cs[i] = git.Commit{
			Hash:  hash,
			Short: hash[:7],
		}
	}
	for i := range nCommits - 1 {
		cs[i].Parents = []string{cs[i+1].Hash}
	}
	r.Extra.Head = cs[0].Hash
	HistOf(r).Commits = cs

	branches := make([]git.Branch, nBranches)
	branches[0] = git.Branch{Name: "main", Hash: cs[0].Short, Current: true}
	for i := 1; i < nBranches; i++ {
		if i%2 == 0 {
			// 可达提交（分布在历史后半段，模拟最坏线性扫描）
			idx := (nCommits / 2) + (i*3)%(nCommits/2)
			branches[i] = git.Branch{Name: fmt.Sprintf("merged-%03d", i), Hash: cs[idx].Short}
		} else {
			// 未合并分支（不在 HEAD 可达集合中）
			h32 := uint32(i+100000) * 2246822519
			branches[i] = git.Branch{Name: fmt.Sprintf("feat-%03d", i), Hash: fmt.Sprintf("%08x", h32)[:7]}
		}
	}
	r.Branches = branches

	// 预热 headReach，模拟分支菜单打开时对每个分支查 MergeWhy
	_ = MergeWhy(r, branches[2])

	b.ReportAllocs()
	b.ResetTimer()
	sink := 0
	for range b.N {
		for _, br := range branches {
			if MergeWhy(r, br) != "" {
				sink++
			}
		}
	}
	if sink == 0 {
		b.Fatal("应有已合并分支")
	}
}

// BenchmarkHistQueryErrSteady 量搜索框非空时 HistQueryErr() 的每帧稳态开销。
func BenchmarkHistQueryErrSteady(b *testing.B) {
	a, err := New("", "")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(a.Close)

	const query = "after:2025-01-01 author:alice fix"
	a.Ws.Hist.Query = query
	for i := range 3 {
		r := repo.New(filepath.Join("/tmp/bench-d4", fmt.Sprintf("q-%d", i)))
		r.Loaded = true
		h := HistOf(r)
		h.Loaded = true
		h.src.query = query
		a.Ws.Repos = append(a.Ws.Repos, r)
	}

	b.ReportAllocs()
	b.ResetTimer()
	sink := 0
	for range b.N {
		if s := a.Hist().HistQueryErr(); s != "" {
			sink += len(s)
		}
	}
	if sink != 0 {
		b.Fatalf("合法查询不应有错误：%d", sink)
	}
}

// refAllHistRows 是优化前的 O(N*R) 参考归并实现，用来逐行比对内联大顶堆归并是否 100% 等价。
func refAllHistRows(rs []*Repo, now time.Time) ([]AllHistRow, int) {
	hs := make([]*History, len(rs))
	for i, r := range rs {
		hs[i] = HistOf(r)
	}
	var rows []AllHistRow
	shown := 0
	for _, r := range rs {
		if r.Loaded && r.Err == nil && r.Status.Count > 0 {
			if len(rows) == 0 {
				rows = append(rows, AllHistRow{Kind: AllHeader, Title: i18n.T("未提交的改动")})
			}
			rows = append(rows, AllHistRow{Kind: AllDirty, Repo: r})
		}
	}
	if len(rows) > 0 {
		rows = append(rows, AllHistRow{Kind: AllHeader, Title: i18n.T("提交")})
	}
	next := make([]int, len(rs))
	bc := newBucketClock(now)
	prevBucket := -1
	for {
		best := -1
		for i, r := range rs {
			h := hs[i]
			if r.Plain || r.Err != nil || h.Err != nil {
				continue
			}
			if next[i] >= len(h.Commits) {
				if !h.Loaded || !h.Done {
					return rows, shown
				}
				continue
			}
			if best < 0 || h.Commits[next[i]].Date.After(hs[best].Commits[next[best]].Date) {
				best = i
			}
		}
		if best < 0 {
			break
		}
		r, h, ci := rs[best], hs[best], next[best]
		next[best]++
		if b := bc.bucket(h.Commits[ci].Date); prevBucket < 0 || b != prevBucket {
			rows = append(rows, AllHistRow{Kind: AllDay, Repo: r, CI: ci, File: -1})
			prevBucket = b
		}
		rows = append(rows, AllHistRow{Kind: AllCommit, Repo: r, CI: ci, File: -1})
		shown++
		if fs, ok := h.ShownFiles(h.Commits[ci].Hash); ok {
			for j := range fs {
				rows = append(rows, AllHistRow{Kind: AllFile, Repo: r, CI: ci, File: j})
			}
		}
	}
	return rows, shown
}

// TestAllHistRowsMergeEquivalence 验证 AllHistRowsWithShown 在 <=4 与 >4 仓库、平局时间、未读完截断、
// 普通文件夹、报错仓库、展开文件及空未加载仓库等所有边界下与参考归并逐行一致。
func TestAllHistRowsMergeEquivalence(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	utc := time.UTC
	plus8 := time.FixedZone("+0800", 8*3600)

	checkCase := func(name string, build func() []*Repo) {
		t.Run(name, func(t *testing.T) {
			a, err := New("", "")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(a.Close)
			a.Ws.Repos = build()
			gotRows, gotShown := a.Hist().AllHistRowsWithShown()
			wantRows, wantShown := refAllHistRows(a.Ws.Repos, time.Now())
			if gotShown != wantShown || !slices.Equal(gotRows, wantRows) {
				t.Fatalf("结果不一致: shown got=%d want=%d, len got=%d want=%d\n got=%+v\nwant=%+v",
					gotShown, wantShown, len(gotRows), len(wantRows), gotRows, wantRows)
			}
		})
	}

	makeRepo := func(i int, done bool, loaded bool, dates []time.Time) *Repo {
		r := repo.New(fmt.Sprintf("/tmp/eq/%d", i))
		r.Name = fmt.Sprintf("r%d", i)
		r.Loaded = true
		h := HistOf(r)
		h.Loaded = loaded
		h.Done = done
		for j, d := range dates {
			hash := fmt.Sprintf("%02x%06x%032x", i, j, j)
			h.Commits = append(h.Commits, git.Commit{Hash: hash, Short: hash[:7], Date: d})
		}
		return r
	}

	// 1. <=4 仓库（线性快路径）含平局与不同时区同一时刻、展开文件、普通目录与报错仓库
	checkCase("small_4_with_ties_and_expanded", func() []*Repo {
		t0 := now.Add(-10 * time.Minute)
		t1 := now.Add(-25 * time.Hour)
		t2 := now.Add(-10 * 24 * time.Hour)
		t3 := now.Add(-65 * 24 * time.Hour)
		r0 := makeRepo(0, true, true, []time.Time{t0.In(utc), t2})
		r0.Status.Count = 2
		r1 := makeRepo(1, true, true, []time.Time{t0.In(plus8), t1, t3})
		// 展开 r1 的第一条提交
		h1 := HistOf(r1)
		h1.Exp.Open = map[string]bool{h1.Commits[0].Hash: true}
		h1.Exp.files = map[string][]git.Change{h1.Commits[0].Hash: {{Path: "a.go"}, {Path: "b.go"}}}
		r2 := makeRepo(2, true, true, nil)
		r2.Plain = true
		r3 := makeRepo(3, true, true, []time.Time{t1})
		r3.Err = errors.New("boom")
		r4 := makeRepo(4, true, true, []time.Time{t0, t1, t2})
		return []*Repo{r0, r1, r2, r3, r4}
	})

	// 2. >4 仓库（12 个仓库走内联大顶堆路径），含平局、部分耗尽、以及某个仓库 !Done 在中途截断
	checkCase("heap_12_partial_stop", func() []*Repo {
		rs := make([]*Repo, 0, 12)
		for i := range 12 {
			done := i != 5
			n := 15
			if i == 5 {
				n = 4 // 在第 4 条处未读完，必须精确截断
			}
			if i == 9 {
				n = 0 // 已读完的空仓库，不截断
			}
			dates := make([]time.Time, n)
			for j := range n {
				// 故意让偶数与奇数仓库产生大量平局时间戳
				dates[j] = now.Add(-time.Duration(j*6+(i&^1)) * time.Hour)
			}
			r := makeRepo(i, done, true, dates)
			if i == 0 || i == 7 {
				r.Status.Count = 1
			}
			if i == 3 {
				HistOf(r).Err = errors.New("log err")
			}
			rs = append(rs, r)
		}
		return rs
	})

	// 3. 含空且未加载仓库：有未提交改动段，但提交段立即截断为 0 条
	checkCase("blocked_empty_unloaded", func() []*Repo {
		r0 := makeRepo(0, true, true, []time.Time{now, now.Add(-time.Hour)})
		r0.Status.Count = 3
		r1 := makeRepo(1, false, false, nil)
		return []*Repo{r0, r1}
	})
}

// TestBucketClockMatchesBucket 验证 Unix 秒快路径的 bucketClock.bucket 与 Bucket 在边界和跨时区时刻完全一致。
func TestBucketClockMatchesBucket(t *testing.T) {
	now := time.Now()
	bc := newBucketClock(now)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	samples := []time.Time{
		now,
		now.Add(2 * time.Hour),
		today,
		today.Add(-time.Nanosecond),
		today.AddDate(0, 0, -1),
		today.AddDate(0, 0, -1).Add(-time.Nanosecond),
		today.AddDate(0, 0, -3).UTC(),
		today.AddDate(0, 0, -7).In(time.FixedZone("-0500", -5*3600)),
		today.AddDate(0, 0, -14),
		today.AddDate(0, -1, 0),
		today.AddDate(0, -3, -5),
		today.AddDate(-2, 0, 0),
	}
	for _, d := range samples {
		want, _ := Bucket(d, now)
		if got := bc.bucket(d); got != want {
			t.Errorf("bucket(%v) = %d, want %d", d, got, want)
		}
	}
}

// TestHeadHasPrefixShort7AndCollision 验证 headHasPrefix 的 short7 索引、长前缀核对、7 位碰撞回退及缓存失效。
func TestHeadHasPrefixShort7AndCollision(t *testing.T) {
	r := repo.New("/tmp/bench-d4/collision")
	r.Loaded = true

	// 构造含 7 位碰撞的两条可达提交 + 一条不可达提交
	c0 := git.Commit{Hash: "1234567aaaa00000000000000000000000000001", Short: "1234567a"}
	c1 := git.Commit{Hash: "1234567bbbb00000000000000000000000000002", Short: "1234567b"}
	c2 := git.Commit{Hash: "abcdef0111100000000000000000000000000003", Short: "abcdef0"}
	cUnreach := git.Commit{Hash: "deadbee999900000000000000000000000000004", Short: "deadbee"}
	c0.Parents = []string{c1.Hash}
	c1.Parents = []string{c2.Hash}
	r.Extra.Head = c0.Hash
	HistOf(r).Commits = []git.Commit{cUnreach, c0, c1, c2}

	cases := []struct {
		short string
		want  bool
	}{
		{"abcdef0", true},     // 唯一 7 位命中
		{"abcdef0111", true},  // 唯一 7 位 + 长前缀命中
		{"abcdef0222", false}, // 7 位相同但第 8 位不同
		{"1234567a", true},    // 7 位碰撞，回退线性扫命中 c0
		{"1234567b", true},    // 7 位碰撞，回退线性扫命中 c1
		{"1234567c", false},   // 7 位碰撞，回退线性扫未命中
		{"deadbee", false},    // 在 Commits 里但不可达
		{"9999999", false},    // 完全不存在
		{"abcd", true},        // 短于 7 位回退 withPrefix
		{"dead", false},       // 短于 7 位但不可达
	}
	for _, tc := range cases {
		if got := headHasPrefix(r, tc.short); got != tc.want {
			t.Errorf("headHasPrefix(%q) = %v, want %v", tc.short, got, tc.want)
		}
	}

	// HEAD 变了后 short7 必须同步刷新（c0 不再可达，c1 仍可达）
	r.Extra.Head = c1.Hash
	if headHasPrefix(r, "1234567a") {
		t.Error("HEAD 挪到 c1 后 c0 不应再命中")
	}
	if !headHasPrefix(r, "1234567b") || !headHasPrefix(r, "abcdef0") {
		t.Error("HEAD 挪到 c1 后 c1 与 c2 仍应命中")
	}
}

// TestHistQueryErrCacheAndBadDates 验证 HistQueryErr 的缓存不会因拼接 h.BadDates 串改缓存且稳态零分配。
func TestHistQueryErrCacheAndBadDates(t *testing.T) {
	a, err := New("", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)

	r := repo.New("/tmp/bench-d4/qerr")
	r.Loaded = true
	h := HistOf(r)
	h.Loaded = true
	a.Ws.Repos = append(a.Ws.Repos, r)

	a.Ws.Hist.Query = "after:2025-01-01 author:alice fix"
	h.src.query = a.Ws.Hist.Query
	if got := a.Hist().HistQueryErr(); got != "" {
		t.Fatalf("合法查询出错：%q", got)
	}
	if !testutil.Race {
		if allocs := testing.AllocsPerRun(50, func() {
			if a.Hist().HistQueryErr() != "" {
				t.Fatal("不应出错")
			}
		}); allocs != 0 {
			t.Errorf("HistQueryErr 稳态命中缓存应零分配，实际 %.1f allocs/op", allocs)
		}
	}

	// 写错的日期 + 仓库侧 git 认不出的日期：清除 BadDates 后缓存里的 Bad 不应被污染
	a.Ws.Hist.Query = "after:2026-13-01 before:zzz"
	h.src.query = a.Ws.Hist.Query
	h.BadDates = []string{"zzz"}
	msg1 := a.Hist().HistQueryErr()
	if msg1 == "" || msg1 == "日期看不懂：2026-13-01" {
		t.Fatalf("应同时包含 2026-13-01 与 zzz：%q", msg1)
	}
	h.BadDates = nil
	msg2 := a.Hist().HistQueryErr()
	if msg2 != "日期看不懂：2026-13-01" {
		t.Fatalf("清空 BadDates 后缓存被污染：%q", msg2)
	}
}

// TestUnstageManyPathsWithRenames 验证 Unstage 在 >8 个路径走 map 快路径时仍补齐重命名原路径且不重复。
func TestUnstageManyPathsWithRenames(t *testing.T) {
	r0 := testutil.NewRepo(t, "unstage")
	for i := range 12 {
		r0.Write(fmt.Sprintf("f%02d.txt", i), fmt.Sprintf("v%d\n", i))
	}
	r0.Commit("init")
	for i := range 10 {
		r0.Write(fmt.Sprintf("f%02d.txt", i), fmt.Sprintf("changed%d\n", i))
	}
	r0.Git("mv", "f10.txt", "f10_renamed.txt")
	r0.Git("mv", "f11.txt", "f11_renamed.txt")
	r0.Git("add", "-A")

	a, wait := newTestApp(t, testutil.Workspace(t, r0.Root))
	r := a.Ws.Current()
	a.Repos().RefreshRepo(r, WhyManual)
	wait("读状态", func() bool { return idle(r)() && r.Status.Staged == 12 })

	paths := make([]string, 0, 11)
	for i := range 10 {
		paths = append(paths, fmt.Sprintf("f%02d.txt", i))
	}
	paths = append(paths, "f10_renamed.txt") // 超过 8 个路径，且包含重命名的新路径
	a.Ops().Unstage(r, paths...)
	wait("取消暂存完成", func() bool { return idle(r)() && r.Status.Staged == 1 })
	// f10 的原路径删除也一并取消暂存，只剩 f11_renamed.txt 仍在暂存区
	if r.Status.Staged != 1 {
		t.Fatalf("暂存区应只剩 1 项（f11 重命名），实际 %+v", r.Status.Changes)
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
	wait("空历史提示", func() bool { return a.Ws.Toast == "还没有本地历史" })
	if a.Win().Confirming() != nil {
		t.Fatalf("空历史不应弹确认框：%+v", a.Win().Confirming())
	}

	// 写入一条本地历史：再清，后台算完弹红色确认，接受后清空并清 localUsage
	abs := filepath.Join(r0.Root, "a.txt")
	if _, err := s.Record(abs, []byte("v1\n"), history.WhySave); err != nil {
		t.Fatal(err)
	}
	a.Ws.Hist.localUsage = localUsage{} // 模拟冷缓存，走异步统计路径
	a.Hist().ClearAllLocalHistory()
	wait("弹出红色确认框", func() bool { return a.Win().Confirming() != nil })
	q := a.Win().Confirming()
	if !q.Danger || q.Button != "全部删掉" {
		t.Fatalf("确认框异常：%+v", q)
	}
	a.Win().Accept()
	if a.Ws.Toast != "已清除本地历史" {
		t.Fatalf("toast = %q", a.Ws.Toast)
	}
	if _, n := s.Usage(); n != 0 {
		t.Fatalf("清空后仍有 %d 个文件", n)
	}

	// 命中 10 s 内热缓存时同步直接弹确认，不额外起后台扫描
	if _, err := s.Record(abs, []byte("v2\n"), history.WhySave); err != nil {
		t.Fatal(err)
	}
	a.Ws.Hist.localUsage = localUsage{bytes: 3, files: 1, at: time.Now()}
	a.Hist().ClearAllLocalHistory()
	if a.Win().Confirming() == nil || !a.Win().Confirming().Danger {
		t.Fatalf("热缓存时应立即弹出确认框：%+v", a.Win().Confirming())
	}
	a.Win().Cancel()
}
