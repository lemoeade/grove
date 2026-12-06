package git

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

func assertCommitsEqual(t *testing.T, label string, got, want []Commit) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s 条数不一致: got=%d want=%d", label, len(got), len(want))
	}
	for i := range want {
		a, b := got[i], want[i]
		if a.Hash != b.Hash || a.Short != b.Short || a.Author != b.Author || a.Email != b.Email ||
			!a.Date.Equal(b.Date) || a.Subject != b.Subject || a.Body != b.Body || a.Agent != b.Agent ||
			!slices.Equal(a.Parents, b.Parents) || !slices.Equal(a.Refs, b.Refs) {
			t.Fatalf("%s 第 %d 条提交不一致:\n got: %+v\nwant: %+v", label, i, a, b)
		}
	}
}

// TestLogStream 验证 LogStream 在首页流式读取时先回调首批副本再返回完整结果，
// 且委托条件（分页、搜索、少于首批、空仓库）与 Log 保持一致。
func TestLogStream(t *testing.T) {
	ctx := context.Background()

	// 空仓库不报错、不回调
	empty := testutil.NewRepo(t, "logstream-empty")
	t.Cleanup(func() { ClosePool(empty.Root) })
	emptyCalls := 0
	if cs, err := LogStream(ctx, empty.Root, 0, 50, LogQuery{}, 10, func([]Commit) { emptyCalls++ }); err != nil || len(cs) != 0 || emptyCalls != 0 {
		t.Fatalf("空仓库 LogStream: len=%d calls=%d err=%v", len(cs), emptyCalls, err)
	}

	// 造 65 条提交（fast-import 毫秒级生成）
	r := testutil.NewRepo(t, "logstream")
	t.Cleanup(func() { ClosePool(r.Root) })
	var fi string
	for i := 1; i <= 65; i++ {
		ts := 1760000000 + i*60
		msg := fmt.Sprintf("commit #%02d\n\nbody line %d\n", i, i)
		fi += fmt.Sprintf("commit refs/heads/main\nmark :%d\nauthor Tester <test@example.com> %d +0000\ncommitter Tester <test@example.com> %d +0000\ndata %d\n%s",
			i, ts, ts, len(msg), msg)
		if i > 1 {
			fi += fmt.Sprintf("from :%d\n", i-1)
		}
		content := fmt.Sprintf("v%d\n", i)
		fi += fmt.Sprintf("M 100644 inline f.txt\ndata %d\n%s\n", len(content), content)
	}
	if _, err := RunRWInput(r.Root, fi, "fast-import", "--quiet"); err != nil {
		t.Fatalf("fast-import: %v", err)
	}
	r.Git("checkout", "-q", "-f", "main")

	want60, err := Log(ctx, r.Root, 0, 60, LogQuery{})
	if err != nil || len(want60) != 60 {
		t.Fatalf("Log(0, 60): len=%d err=%v", len(want60), err)
	}

	// 正常流式首页：firstBatch=20, count=60
	var firstCalls int
	var firstGot []Commit
	got60, err := LogStream(ctx, r.Root, 0, 60, LogQuery{}, 20, func(early []Commit) {
		firstCalls++
		firstGot = slices.Clone(early)
		// 篡改回调入参，核对不影响最终返回结果
		if len(early) > 0 {
			early[0].Subject = "mutated"
		}
	})
	if err != nil {
		t.Fatalf("LogStream: %v", err)
	}
	if firstCalls != 1 {
		t.Fatalf("期望 onFirst 回调 1 次，实际 %d", firstCalls)
	}
	assertCommitsEqual(t, "首批 20 条", firstGot, want60[:20])
	assertCommitsEqual(t, "完整 60 条", got60, want60)

	// 委托回 Log 的情形：skip > 0、有 Search、count <= firstBatch 均不触发 onFirst
	for _, tc := range []struct {
		name       string
		skip, n    int
		q          LogQuery
		firstBatch int
	}{
		{"skip>0", 10, 40, LogQuery{}, 10},
		{"search", 0, 40, LogQuery{Search: "commit #6"}, 10},
		{"count<=firstBatch", 0, 20, LogQuery{}, 20},
		{"firstBatch<=0", 0, 40, LogQuery{}, 0},
	} {
		calls := 0
		got, err := LogStream(ctx, r.Root, tc.skip, tc.n, tc.q, tc.firstBatch, func([]Commit) { calls++ })
		if err != nil {
			t.Fatalf("%s LogStream: %v", tc.name, err)
		}
		if calls != 0 {
			t.Errorf("%s 不应触发 onFirst，实际 %d 次", tc.name, calls)
		}
		want, err := Log(ctx, r.Root, tc.skip, tc.n, tc.q)
		if err != nil {
			t.Fatalf("%s Log: %v", tc.name, err)
		}
		assertCommitsEqual(t, tc.name, got, want)
	}
}
