package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/testutil"
)

// 后台替换中途被中断（CancelReplace，退出 / 换工作区“中断并退出”也走它）：没轮到的文件没动，不算失败——
// 不弹“替换失败”，提示里的数和真写了的文件对得上。
func TestReplaceCancelNoFalseFailure(t *testing.T) {
	r := testutil.NewRepo(t, "many")
	const n = 400
	for i := range n {
		r.Write(fmt.Sprintf("f%03d.txt", i), "needle\n")
	}
	r.Commit("init")
	a, wait := newTestApp(t, testutil.Workspace(t, r.Root))
	t.Cleanup(a.Close)
	searchFor(t, a, wait, search.Query{Text: "needle"})
	s := &a.Ws.Search
	if len(s.Res.Matches) != n {
		t.Fatalf("搜到 %d 处，想要 %d", len(s.Res.Matches), n)
	}
	s.Replace = "done"
	all := make([]int, n)
	for i := range all {
		all[i] = i
	}
	a.Search().ReplaceMatches(all)
	a.Search().CancelReplace()
	wait("替换收尾", func() bool { return s.replaceRun == nil })

	if al := a.Win().Alerting(); al != nil {
		t.Fatalf("中断替换不该弹出错：%+v", al)
	}
	wrote := 0
	for i := range n {
		b, err := os.ReadFile(filepath.Join(r.Root, fmt.Sprintf("f%03d.txt", i)))
		if err != nil {
			t.Fatal(err)
		}
		if string(b) == "done\n" {
			wrote++
		}
	}
	if wrote == n {
		t.Logf("取消之前就全写完了，这次没测到中断的那条路")
	}
	if want := fmt.Sprintf("%d", wrote); wrote > 0 && !strings.Contains(a.Ws.Toast, want) {
		t.Errorf("提示 %q 里该有真写了的文件数 %d", a.Ws.Toast, wrote)
	}
	// 没写的那些还留在结果里，能接着换
	if left := len(s.Res.Matches); left != n-wrote {
		t.Errorf("结果里剩 %d 处，想要 %d", left, n-wrote)
	}
}
