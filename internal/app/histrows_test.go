package app

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/testutil"
)

// histRepo 是一个状态和历史都读好了的仓库，提交的时间是 dates（新的在前）。
func histRepo(name string, done bool, dates ...time.Time) *Repo {
	r := repo.New("/tmp/histrows/" + name)
	r.Name, r.Loaded = name, true
	h := HistOf(r)
	h.Loaded, h.Done = true, done
	for i, d := range dates {
		h.Commits = append(h.Commits, git.Commit{Hash: fmt.Sprintf("%s%d", name, i), Date: d})
	}
	return r
}

// TestAllHistRows 是"所有仓库"视图的合并：按时间，同一时刻（时区不同也算）按仓库的顺序；普通文件夹和读不了的仓库
// 跳过；有仓库读到的用完了、后面还有就停在那里。
func TestAllHistRows(t *testing.T) {
	now := time.Now()
	noon := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	old := func(h int) time.Time { return noon.AddDate(0, -3, 0).Add(-time.Duration(h) * time.Hour) }

	a := histRepo("a", true, old(1), old(3))
	a.Status.Count = 2
	b := histRepo("b", true, old(1).UTC(), old(2))
	HistOf(b).Exp.Open = map[string]bool{"b0": true}
	HistOf(b).Exp.files = map[string][]git.Change{"b0": {{Path: "x"}, {Path: "y"}}}
	plain := histRepo("p", true, old(0))
	plain.Plain = true
	broken := histRepo("e", true, old(0))
	broken.Err = errors.New("boom")
	logErr := histRepo("l", false, old(0))
	HistOf(logErr).Err = errors.New("log")
	many := []*Repo{a}
	for i := range 9 {
		many = append(many, histRepo(string(rune('c'+i)), i != 4, old(1), old(3)))
	}

	for _, tc := range []struct {
		name  string
		repos []*Repo
		want  []string
	}{
		{"合并", []*Repo{a, b, plain, broken, logErr}, []string{"改动 a", "a0", "b0", "b0 的文件 0", "b0 的文件 1", "b1", "a1"}},
		{"没读完的停住", []*Repo{a, histRepo("g", false, old(2))}, []string{"改动 a", "a0", "g0"}},
		{"一条都没读到", []*Repo{a, histRepo("g", false)}, []string{"改动 a"}},
		{"很多仓库", many, []string{"改动 a", "a0", "c0", "d0", "e0", "f0", "g0", "h0", "i0", "j0", "k0", "a1", "c1", "d1", "e1", "f1", "g1"}},
	} {
		app := Blank()
		app.Ws.Repos = tc.repos
		rows := app.Hist().AllHistRows()
		var got []string
		for _, row := range rows {
			switch row.Kind {
			case AllDirty:
				got = append(got, "改动 "+row.Repo.Name)
			case AllCommit:
				got = append(got, row.Commit().Hash)
			case AllFile:
				got = append(got, fmt.Sprintf("%s 的文件 %d", row.Commit().Hash, row.File))
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s：\n got %q\nwant %q", tc.name, got, tc.want)
		}
		if again := app.Hist().AllHistRows(); &again[0] != &rows[0] {
			t.Errorf("%s：什么都没变，应给同一片", tc.name)
		}
		HistOf(a).Exp.rev++
		if again := app.Hist().AllHistRows(); &again[0] == &rows[0] {
			t.Errorf("%s：展开变了，应重来", tc.name)
		}
	}
}

// TestBucketClockMatchesBucket 验证 bucketClock.bucket 与 Bucket 在边界和跨时区时刻完全一致。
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

// TestHistRowsFollowChanges 验证 HistRows 与 AllHistRows 的缓存命中与各项变更时的失效一致性。
func TestHistRowsFollowChanges(t *testing.T) {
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
