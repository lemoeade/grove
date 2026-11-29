package ui

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/docs"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/textenc"
	"github.com/lemoeade/grove/internal/uitest"
	"github.com/lemoeade/grove/internal/workspace"
)

// TestScreenshotSearchExtras 是搜索小功能的截图（WORKBENCH_SHOT=目录 时才跑），浅色、深色各一套（-light / -dark），临时仓库 demo（没有远程）：
//
//	preview    替换预览：a.txt 的三处 needle 换成 pin 的只读 Diff，顶栏"替换这个文件（3 处）"
//	stale      改了替换词之后：顶栏"搜索结果变了，这个预览是旧的"、"重新生成"
//	searchdoc  搜索编辑器：needle 的结果，每处前后 2 行，段间 ⋯，匹配标底色
//	advanced   正则 \b(\w+) \1\b 的结果，摘要末尾" · 高级正则"
//	deltag     删标签 v1：没有远程，说明只写"只删本地的"
//	error      出错框：左下"Esc / ⏎ 好"
//	reopen     改了没存的 b.txt 按 GB18030 重新打开：红的问话
func TestScreenshotSearchExtras(t *testing.T) {
	dir := os.Getenv("WORKBENCH_SHOT")
	if dir == "" {
		t.Skip("设置 WORKBENCH_SHOT=目录 才渲染截图")
	}
	repo := testutil.NewRepo(t, "demo")
	var lines []string
	for i := 1; i <= 40; i++ {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	lines[4], lines[6], lines[29] = "needle five", "needle seven", "needle thirty"
	repo.Write("a.txt", strings.Join(lines, "\n")+"\n")
	repo.Write("b.txt", "needle in b\nother\n")
	repo.Write("c.txt", "it is the the end\nfoobar foobaz\nso so good\n")
	repo.Commit("初始")
	repo.Git("tag", "v1")

	a, tt, wait := newUI(t, testutil.Workspace(t, repo.Root), t.TempDir())
	tt.SetScale(2)
	tt.SetTitleBar(shotBar)
	uitest.SetBottomBar(a, false) // 测试里不起 shell，空终端占地方
	r := uitest.Repos(a)[0]
	a.Repos().RefreshRepo(r, app.WhyManual)
	wait("git status", uitest.Idle(r))
	shot := func(name string, dark bool) {
		t.Helper()
		tt.Frame()
		suffix := "-light.png"
		if dark {
			suffix = "-dark.png"
		}
		writeShot(t, tt, dir, name+suffix)
	}
	search := func(text string, re bool) {
		t.Helper()
		uitest.SetSearchText(a, text)
		uitest.SetSearchRegexp(a, re)
		a.Search().SearchNow()
		wait("搜索", func() bool { return uitest.SearchDone(a) })
	}
	closeAll := func() {
		for _, d := range a.Ed().AllDocs() {
			a.Ed().RemoveDoc(d)
		}
	}
	for _, dark := range []bool{false, true} {
		tt.SetDark(dark)
		closeAll()
		a.Search().ShowReplace()
		search("needle", false)
		uitest.SetReplaceText(a, "pin")
		a.Search().PreviewReplaceFirst()
		wait("替换预览", func() bool {
			d := a.Ed().CurrentDoc()
			return d != nil && uitest.Kind(d) == docs.ReplacePreview && uitest.DiffModel(d) != nil
		})
		shot("preview", dark)
		uitest.SetReplaceText(a, "pins")
		shot("stale", dark)
		uitest.SetReplaceText(a, "pin")

		closeAll()
		uitest.SetReplacing(a, false)
		a.Search().OpenSearchEditor()
		wait("搜索编辑器", func() bool {
			d := a.Ed().CurrentDoc()
			return d != nil && uitest.Kind(d) == docs.SearchDoc && uitest.Ready(d)
		})
		shot("searchdoc", dark)

		closeAll()
		search(`\b(\w+) \1\b`, true)
		shot("advanced", dark)
		uitest.SetSearchRegexp(a, false)

		a.Ed().ShowSidebar(workspace.ModeGit)
		a.Ops().OpenDeleteTag(r, git.Tag{Name: "v1"})
		shot("deltag", dark)
		a.Win().Dismiss(a.Ops().RefDlg())

		a.Fail("推送失败", errors.New("To https://github.com/owner/demo.git\n ! [rejected]        main -> main (fetch first)\nerror: failed to push some refs to 'https://github.com/owner/demo.git'\nhint: Updates were rejected because the remote contains work that you do not\nhint: have locally. This is usually caused by another repository pushing to\nhint: the same ref. If you want to integrate the remote changes, use\nhint: 'git pull' before pushing again.\nhint: See the 'Note about fast-forwards' in 'git push --help' for details.")) // 真的 git 原话，说明是 git.Explain 的
		shot("error", dark)
		a.Win().Dismiss(a.Win().Alerting())

		d := a.Ed().OpenFile(r, "b.txt", true)
		wait("b.txt", func() bool { return uitest.Buf(d) != nil })
		uitest.Buf(d).Set("x" + uitest.Text(d))
		a.Ed().ReopenWithEncoding(d, textenc.GB18030)
		wait("重新打开的问话", func() bool { return a.Win().Confirming() != nil })
		shot("reopen", dark)
		a.Win().Cancel()
		uitest.Buf(d).Undo()
	}
}
