package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/history"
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
	s := &a.Ws.Search.SearchState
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
	if want := fmt.Sprintf("%d", wrote); wrote > 0 && !strings.Contains(a.Ws.saying.Text, want) {
		t.Errorf("提示 %q 里该有真写了的文件数 %d", a.Ws.saying.Text, wrote)
	}
	// 没写的那些还留在结果里，能接着换
	if left := len(s.Res.Matches); left != n-wrote {
		t.Errorf("结果里剩 %d 处，想要 %d", left, n-wrote)
	}
}

// replace.go 与 localhist.go：wsScope 取消（切换工作区）后，旧回调不得污染新工作区；用户 CancelReplace 仍正常收尾。
func TestSwitchDropsReplaceAndRestore(t *testing.T) {
	// 7a. replace.go：切换工作区取消 wsScope 时，旧替换回调不污染新工作区
	r1 := testutil.NewRepo(t, "ws1")
	r1.Write("a.txt", "needle one\n")
	r1.Write("b.txt", "needle two\n")
	r1.Commit("init")
	ws1 := testutil.Workspace(t, r1.Root)

	r2 := testutil.NewRepo(t, "ws2")
	r2.Write("c.txt", "other\n")
	r2.Commit("init")
	ws2 := testutil.Workspace(t, r2.Root)

	stateDir := t.TempDir()
	a, wait := newTestAppIn(t, ws1, stateDir)
	t.Cleanup(a.Close)

	searchFor(t, a, wait, search.Query{Text: "needle"})
	a.Ws.Search.Replace = "REPLACED"

	// 拦截 Update 回调，让磁盘替换先完成或排队，再在回调执行前切换工作区
	origUp := a.W.Update
	var heldMu sync.Mutex
	var held []func()
	hold := true
	a.W.Update = func(fn func()) {
		heldMu.Lock()
		if hold {
			held = append(held, fn)
			heldMu.Unlock()
			return
		}
		heldMu.Unlock()
		origUp(fn)
	}

	oldSearch := &a.Ws.Search.SearchState
	a.Search().ReplaceMatches([]int{0, 1})
	if oldSearch.replaceRun == nil {
		t.Fatal("应启动后台磁盘替换")
	}
	// 等后台磁盘替换把 apply 投递到 held
	deadline := time.Now().Add(testutil.Budget(3 * time.Second))
	for time.Now().Before(deadline) {
		heldMu.Lock()
		n := len(held)
		heldMu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	// 恢复正常 Update 并切换到新工作区 ws2（会取消旧 wsScope）
	heldMu.Lock()
	hold = false
	queued := held
	held = nil
	heldMu.Unlock()
	a.W.Update = origUp

	a.Space().switchTo(wsTarget{path: ws2, roots: []string{r2.Root}})
	if a.Ws.WsPath != ws2 {
		t.Fatalf("未切换到新工作区：%q", a.Ws.WsPath)
	}
	a.Say("NEW_WS_TOAST")

	// 排干旧工作区投递的回调：必须清理旧 replaceRun 且绝不覆写新工作区 Toast / Search
	for _, fn := range queued {
		fn()
	}
	if oldSearch.replaceRun != nil || oldSearch.replaceCancel != nil {
		t.Fatal("旧工作区的 replaceRun/replaceCancel 应已清理")
	}
	if a.Ws.saying.Text != "NEW_WS_TOAST" {
		t.Fatalf("旧工作区替换回调污染了新工作区 Toast：%q", a.Ws.saying.Text)
	}
	if a.Ws.Search.CanUndoReplace() {
		t.Fatal("旧工作区替换回调污染了新工作区能撤销的")
	}

	// 7b. localhist.go localMoved：切换工作区取消 wsScope 时，旧挪历史回调不污染新工作区
	a2, wait2 := newTestAppIn(t, ws1, t.TempDir())
	t.Cleanup(a2.Close)
	oldAbs := filepath.Join(a2.Ws.Repos[0].Root, "a.txt")
	newAbs := filepath.Join(a2.Ws.Repos[0].Root, "a_moved.txt")
	a2.Hist().recordLocal(oldAbs, history.WhySave)

	origUp2 := a2.W.Update
	var held2Mu sync.Mutex
	var held2 []func()
	hold2 := true
	a2.W.Update = func(fn func()) {
		held2Mu.Lock()
		if hold2 {
			held2 = append(held2, fn)
			held2Mu.Unlock()
			return
		}
		held2Mu.Unlock()
		origUp2(fn)
	}

	a2.Hist().localMoved(oldAbs, newAbs, false)
	deadline = time.Now().Add(testutil.Budget(3 * time.Second))
	for time.Now().Before(deadline) {
		held2Mu.Lock()
		n := len(held2)
		held2Mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	held2Mu.Lock()
	hold2 = false
	queued2 := held2
	held2 = nil
	held2Mu.Unlock()
	a2.W.Update = origUp2

	a2.Space().switchTo(wsTarget{path: ws2, roots: []string{r2.Root}})
	if a2.Ws.WsPath != ws2 {
		t.Fatalf("a2 未切换到新工作区：%q", a2.Ws.WsPath)
	}
	// 在新工作区里把 LocalPath 设成 newAbs 但留一个哨兵 Local；若旧回调执行了 localChanged 会改写它
	a2.Ws.Hist.LocalPath = newAbs
	a2.Ws.Hist.Local = []history.Entry{{T: 999999, Why: "sentinel"}}
	for _, fn := range queued2 {
		fn()
	}
	if len(a2.Ws.Hist.Local) != 1 || a2.Ws.Hist.Local[0].Why != "sentinel" {
		t.Fatalf("旧工作区 localMoved 回调污染了新工作区的 Local：%+v", a2.Ws.Hist.Local)
	}

	// 7c. 用户 CancelReplace（同一工作区内取消 rctx，wsScope 存活）仍正常清理并完成收尾
	r3 := testutil.NewRepo(t, "ws3")
	r3.Write("x.txt", "match\n")
	r3.Commit("init")
	a3, wait3 := newTestApp(t, testutil.Workspace(t, r3.Root))
	t.Cleanup(a3.Close)
	searchFor(t, a3, wait3, search.Query{Text: "match"})
	a3.Ws.Search.Replace = "done"
	a3.Search().ReplaceMatches([]int{0})
	a3.Search().CancelReplace()
	wait3("CancelReplace 完成", func() bool { return a3.Ws.Search.replaceRun == nil })
	if a3.Ws.Search.replaceCancel != nil {
		t.Fatal("CancelReplace 后 replaceCancel 应清空")
	}
	_ = wait2
}
