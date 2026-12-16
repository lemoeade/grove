package app

import (
	"fmt"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
)

// TestUnstageManyPathsWithRenames 验证 Unstage 取消暂存一批文件时补齐重命名原路径且不重复。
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
