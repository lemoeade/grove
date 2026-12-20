package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// TestSessionSavedWhileWorking：只改了会话、没有 MarkDirty 的改动（开关标签、换当前仓库、展开目录）不用等关窗口，
// 过了 sessionSaveGap 的那一拍就写进 state.json；没到时候的拍不存，内容没变的不写盘。
func TestSessionSavedWhileWorking(t *testing.T) {
	_, _, _, ws := testutil.ThreeRepos(t)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	a.W.Host.clock = func() time.Time { return now }
	file := filepath.Join(a.W.StateDir, workspace.StateFile)
	saved := func() string {
		t.Helper()
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	stamp := func() time.Time {
		t.Helper()
		fi, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		return fi.ModTime()
	}
	alpha, gamma := a.Ws.Repos[0], a.Ws.Repos[2]
	d := a.Ed().OpenFile(alpha, "alpha.txt", true)
	wait("文件读完", func() bool { return !d.Loading })
	a.Flush()
	session := func() *workspace.Session {
		t.Helper()
		st, err := workspace.LoadState(a.W.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		se := st.Sessions[a.Space().sessionKey()]
		if se == nil {
			t.Fatalf("state.json 里没有这个工作区的会话：\n%s", saved())
		}
		return se
	}
	if se := session(); len(se.Tabs) != 1 || se.Repo != alpha.Root {
		t.Fatalf("开头存的会话不对：%+v", se)
	}

	// 1. 关标签、换当前仓库都不 MarkDirty。没到时候的拍不存
	a.Ed().CloseDoc(d)
	a.UseRepo(gamma)
	wait("没有排着的存盘", func() bool { return !a.W.save.queued })
	now = now.Add(sessionSaveGap - time.Millisecond)
	a.EndFrame()
	if se := session(); len(se.Tabs) != 1 || se.Repo != alpha.Root {
		t.Fatalf("没到 sessionSaveGap 就存了：%+v", se)
	}

	// 2. 到时候的那一拍存上：标签没了，当前仓库换了
	now = now.Add(time.Millisecond)
	a.EndFrame()
	if se := session(); len(se.Tabs) != 0 || se.Repo != gamma.Root {
		t.Fatalf("到了 sessionSaveGap 的那一拍没把会话存上：%+v", se)
	}

	// 3. 之后内容没变：再过多久的拍都不写盘
	was := stamp()
	for range 3 {
		now = now.Add(time.Minute)
		a.EndFrame()
	}
	if got := stamp(); !got.Equal(was) {
		t.Errorf("内容没变也写了盘：%v → %v", was, got)
	}
}
