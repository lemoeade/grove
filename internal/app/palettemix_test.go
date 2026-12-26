package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/repo"
	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/workspace"
)

// mixRepo 建一个仓库，里面是 names 这些文件，提交好。
func mixRepo(t *testing.T, name string, names ...string) *testutil.Repo {
	r := testutil.NewRepo(t, name)
	for _, n := range names {
		r.Write(n, "x\n")
	}
	r.Commit("初始")
	return r
}

// openMix 开着 ws 的窗口，等仓库的状态和文件列表都读完；回来的 ask 在 ⌘P 里敲 q，给每一行的“种类 字”。
func openMix(t *testing.T, ws string) (a *App, ask func(q string) []string) {
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	a.Palette().OpenPalette("")
	for _, r := range a.Ws.Repos {
		a.Repos().RefreshRepo(r, WhyManual)
	}
	wait("读仓库", func() bool {
		return !slices.ContainsFunc(a.Ws.Repos, func(r *Repo) bool { return !idle(r)() || !FilesOf(r).Loaded })
	})
	return a, func(q string) []string {
		p := &a.Ws.Palette
		if !p.Open {
			a.Palette().OpenPalette(q)
		}
		p.Text = q
		a.Palette().UpdatePalette()
		var out []string
		for _, it := range p.Items {
			kind := map[PaletteKind]string{ItemFile: "文件", ItemRepo: "仓库", ItemCommand: "命令"}[it.Kind]
			out = append(out, kind+" "+it.Text)
		}
		return out
	}
}

// 一个框：文件、仓库、命令一起找，文件在前，三种都在第一屏里；中英文的命令名都认。
func TestPaletteMix(t *testing.T) {
	web := mixRepo(t, "web", "src/push.ts", "src/pushState.ts", "src/app.ts", "page/user/shell.ts")
	var many []string
	for i := range 12 {
		many = append(many, fmt.Sprintf("fetch/fetch%02d.go", i))
	}
	api := mixRepo(t, "api", append(many, "main.go")...)
	a, ask := openMix(t, testutil.Workspace(t, web.Root, api.Root))
	p := &a.Ws.Palette

	// 文件名对得齐的在前，有它们就不列零散凑齐的（Page/USer/SHell）；第一项是文件，照旧预选
	got := ask("push")
	if want := []string{"文件 web/src/push.ts", "文件 web/src/pushState.ts", "命令 推送", "命令 提交并推送"}; len(got) != 5 || !slices.Equal(got[:4], want) || p.Sel != 0 {
		t.Errorf("push：%v sel=%d", got, p.Sel)
	}
	for _, it := range p.Items {
		if it.Kind == ItemCommand && !it.Mixed {
			t.Errorf("%q 没标成混着列的", it.Text)
		}
	}
	// 文件再多，命令也在第一屏里
	const fetch = "命令 抓取（fetch --prune）"
	got = ask("fetch")
	if i := slices.Index(got, fetch); i != mixFiles || len(got) < 12+1 {
		t.Errorf("fetch：抓取排在第 %d（该是 %d）：%v", i, mixFiles, got)
	}
	// 中文名、另一个仓库的名字
	if got = ask("推送"); len(got) < 2 || got[0] != "命令 推送" {
		t.Errorf("推送：%v", got)
	}
	// 正好是仓库的名字：仓库在前面，只有目录对得上的文件在后面；回车切过去
	if got = ask("api"); got[0] != "仓库 api" || !slices.Contains(got, "文件 api/main.go") || p.Sel != 0 {
		t.Errorf("api：%v sel=%d", got, p.Sel)
	}
	if it := p.Items[0]; it.Detail != "仓库 · main" || it.Keys != "⌘2" {
		t.Errorf("仓库那一行：%q %q", it.Detail, it.Keys)
	}
	a.Palette().AcceptPalette(p.Sel)
	if p.Open || a.Ws.Current().Name != "api" {
		t.Errorf("回车没切到 api：open=%v 现在是 %s", p.Open, a.Ws.Current().Name)
	}
	// 带分组的词、仓库自己的命令不重复列
	if got = ask("git fetch"); !slices.Contains(got, fetch) {
		t.Errorf("git fetch：%v", got)
	}
	for _, q := range []string{"切到仓库", "web"} {
		if got = ask(q); slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "命令 切到仓库") }) {
			t.Errorf("%s：⌘1–9 不该再列成命令：%v", q, got)
		}
	}
	// 路径、一个字母、名字:行号 只找文件
	for _, q := range []string{"src/push", "p", "push:3"} {
		if got = ask(q); slices.ContainsFunc(got, func(s string) bool { return !strings.HasPrefix(s, "文件 ") }) {
			t.Errorf("%s：只该有文件：%v", q, got)
		}
	}
	// 都没有
	if got = ask("zzzz"); len(got) != 1 || p.Items[0].Kind != ItemSearch || p.Items[0].Detail != "没有匹配的文件、命令和仓库" || p.Note != "" || p.Sel != 0 {
		t.Errorf("zzzz：%v %q", got, p.Note)
	}
	// 移除了的仓库：选它只提示
	ask("web")
	a.Repos().RemoveRepo(a.Ws.Repos[0])
	a.Palette().AcceptPalette(0)
	if a.Ws.saying.Text != "web 已经不在列表里了" {
		t.Errorf("移除了的仓库：%q", a.Ws.saying.Text)
	}
	// 只剩一个仓库：没有可切的，不列也不提；命令上只写分支
	if got = ask("api"); slices.Contains(got, "仓库 api") || a.Palette().FindsRepos() {
		t.Errorf("只有一个仓库时：%v", got)
	}
	if ask("zzzz"); p.Items[0].Detail != "没有匹配的文件和命令" {
		t.Errorf("只有一个仓库时：%q", p.Items[0].Detail)
	}
	ask("抓取")
	if it := p.Items[0]; !strings.HasPrefix(it.Detail, "Git · main") {
		t.Errorf("只有一个仓库时命令上写 %q", it.Detail)
	}
}

// 会改东西的命令排第一也不预选：敲完名字习惯地按回车，什么都不会发生，按了 ↓ 才算选中它。
func TestPaletteMixHold(t *testing.T) {
	web := mixRepo(t, "web", "src/app.ts")
	api := mixRepo(t, "api", "main.go")
	api.Write("main.go", "改了\n")
	a, ask := openMix(t, testutil.Workspace(t, web.Root, api.Root))
	p := &a.Ws.Palette
	a.SelectRepo(1)

	got := ask("stash")
	if len(got) < 2 || got[0] != "命令 贮藏改动（stash）…" || p.Sel != -1 || p.Note != "会改东西，按 ↓ 再回车" {
		t.Fatalf("stash：%v sel=%d %q", got, p.Sel, p.Note)
	}
	if d := p.Items[0].Detail; !strings.HasPrefix(d, "Git · api · main") { // 写明在哪个仓库、哪个分支上跑
		t.Errorf("命令上没写仓库：%q", d)
	}
	if len(p.Items[0].Hits) != len("stash") {
		t.Errorf("标题里的 stash 没标出来：%v", p.Items[0].Hits)
	}
	for _, side := range []bool{false, true} {
		if side {
			a.Palette().AcceptPaletteSide(p.Sel)
		} else {
			a.Palette().AcceptPalette(p.Sel)
		}
		if !p.Open || a.Ws.Repos[1].Ops.Busy != "" || a.Ws.saying.Text != "" {
			t.Fatalf("没选中时回车不该做什么：open=%v busy=%q %q", p.Open, a.Ws.Repos[1].Ops.Busy, a.Ws.saying.Text)
		}
	}
	a.Palette().UpdatePalette() // 没打字，再画一帧：还是不选
	if p.Sel != -1 {
		t.Errorf("下一帧自己选上了 %d", p.Sel)
	}
	a.Palette().MovePalette(-1)
	if p.Sel != len(p.Items)-1 {
		t.Errorf("没选中时 ↑ 应到最后一项：%d", p.Sel)
	}
	ask("stas")
	ask("stash") // 换了字：重来，又不选
	a.Palette().MovePalette(1)
	if p.Sel != 0 {
		t.Errorf("没选中时 ↓ 应到第一项：%d", p.Sel)
	}

	// 都不能用：还是不选，但不叫人去按回车，那一行写着为什么
	if ask("stash pop"); p.Sel != -1 || p.Note != "" || !strings.HasSuffix(p.Items[0].Detail, "没有贮藏") {
		t.Errorf("stash pop：sel=%d %q %q", p.Sel, p.Note, p.Items[0].Detail)
	}

	// 只是打开一页的命令照旧预选；> 里敲命令名的意思就是要跑它，也照旧
	if got = ask("设置"); len(got) == 0 || got[0] != "命令 设置…" || p.Sel != 0 {
		t.Errorf("设置：%v sel=%d", got, p.Sel)
	}
	if ask(">stash"); p.Sel != 0 {
		t.Errorf(">stash 应预选第一项：%d", p.Sel)
	}

	// 文件列表还没读完：排第一的命令、仓库都先不选——下一刻那里可能就是要找的文件
	f := FilesOf(a.Ws.Repos[0])
	f.Loaded = false
	for _, q := range []string{"设置", "api"} {
		if ask(q); p.Sel != -1 || p.Note != "正在读文件列表…" {
			t.Errorf("没读完时 %s：sel=%d %q", q, p.Sel, p.Note)
		}
	}
	f.Loaded = true
	if a.Palette().UpdatePalette(); p.Sel != 0 { // 读完了
		t.Errorf("读完了应选上：%d", p.Sel)
	}
}

// 输入没变、列表重算（文件列表读完了）时：用户自己挪过选中就留在那一项上，没挪过的选最好的。
func TestPaletteKeepsPick(t *testing.T) {
	one := mixRepo(t, "one", "lib/util_a.go", "lib/util_b.go", "lib/util_c.go")
	a, ask := openMix(t, testutil.Workspace(t, one.Root))
	p, f := &a.Ws.Palette, FilesOf(a.Ws.Repos[0])
	add := func(name string) { // 文件列表里多了一个排在最前面的
		f.Paths = append(slices.Clone(f.Paths), name)
		f.Count = len(f.Paths)
		a.Palette().UpdatePalette()
	}
	ask("util")
	a.Palette().MovePalette(1)
	picked := p.Items[p.Sel].Text
	if add("util"); p.Items[0].Text != "util" || p.Items[p.Sel].Text != picked || p.Sel != 2 {
		t.Errorf("挪过的选中没留在 %s 上：%d %v", picked, p.Sel, itemTexts(p.Items))
	}
	ask("uti")
	if ask("util"); p.Sel != 0 {
		t.Errorf("换了输入应选第一项：%d", p.Sel)
	}
	if add("util.c"); p.Sel != 0 {
		t.Errorf("没挪过时应还选第一项：%d", p.Sel)
	}
}

// 英文界面里也认中文名，标的字不越界。
func TestPaletteMixEnglish(t *testing.T) {
	one := mixRepo(t, "one", "a.go")
	a, ask := openMix(t, testutil.Workspace(t, one.Root))
	i18n.Set("en")
	defer i18n.Set("")
	for q, want := range map[string]string{"推送": "Push", "push": "Push", "new branch": "New Branch…", "branch new": "New Branch…", "新建分支": "New Branch…"} {
		if got := ask(q); len(got) == 0 || got[0] != "命令 "+want {
			t.Errorf("%s：%v，第一个该是 %s", q, got, want)
		}
		for _, it := range a.Ws.Palette.Items {
			if n := len(it.Hits); n > 0 && it.Hits[n-1] >= len(it.Text) {
				t.Errorf("%s：%q 上标的字越界了 %v", q, it.Text, it.Hits)
			}
		}
	}
}

// 每个 Git、文件、终端……的命令都要表态是不是会改东西（Command.Writes）：不会改的列在这里，新加的命令两边都没有时报出来。
func TestCommandWrites(t *testing.T) {
	harmless := strings.Fields(`
		git.refresh git.command git.amend git.rebaseInteractive git.openWeb git.newBranch git.newWorktree git.refreshWorktrees
		diff.unified diff.full diff.ignoreTrim diff.nextFile diff.prevFile diff.compareWithSel diff.nextHunk diff.prevHunk diff.peekHunk
		file.new file.newFolder file.open file.openFolder file.openWsFile file.newWindow file.openFolderNewWindow file.openWsFileNewWindow file.saveWsAs
		file.quickOpen file.close file.closeAll file.closeSaved file.closeWindow file.reopen file.history file.localHistory file.restoreFromHistory
		file.revealCurrent tree.expandChangedAll search.openInEditor
		term.find term.findNext term.findPrev term.splitRight term.splitDown term.prevTab term.nextTab term.prevPane term.nextPane term.prevPaneAlt term.nextPaneAlt term.splitRightAlt
		term.openText term.new term.newEditor term.newProfile term.rename term.copyAll task.run
		repo.1 repo.2 repo.3 repo.4 repo.5 repo.6 repo.7 repo.8 repo.9 repo.add repo.clone repo.showHidden
		app.about app.checkUpdates app.shortcuts app.settings app.settingsJSON app.settingsExport app.settingsImport
		lsp.log lint.run lint.clear`)
	seen := map[string]bool{}
	for _, c := range Commands {
		if c.Run == nil {
			continue
		}
		seen[c.ID] = true
		kind, _, _ := strings.Cut(c.ID, ".")
		switch listed := slices.Contains(harmless, c.ID); {
		case c.Writes && listed:
			t.Errorf("%s（%s）标了 Writes，又在不会改东西的名单里", c.ID, c.Title)
		case !c.Writes && !listed && slices.Contains([]string{"git", "changes", "diff", "file", "tree", "search", "term", "task", "repo", "app", "lsp", "lint"}, kind):
			t.Errorf("%s（%s）一跑就改文件、仓库、远程，或者停掉、清掉东西吗？是就标 Writes，不是就加进这个名单", c.ID, c.Title)
		}
	}
	for _, id := range harmless {
		if !seen[id] {
			t.Errorf("名单里的 %s 没有这个命令", id)
		}
	}
}

// BenchmarkPaletteMix50k 量 3 个仓库共 50,000 个文件时敲一个词整张列表的开销（文件、仓库、命令一起）。
func BenchmarkPaletteMix50k(b *testing.B) {
	a, err := New("", "")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(a.Close)
	for _, name := range []string{"alpha", "beta", "gamma"} {
		r := repo.New(filepath.Join("/tmp/bench", name))
		r.Name = name
		f := FilesOf(r)
		for i := range 50000 / 3 {
			f.Paths = append(f.Paths, "pkg/sub"+strconv.Itoa(i%20)+"/commit_"+strconv.Itoa(i)+".go")
		}
		f.Loaded, f.Count = true, len(f.Paths)
		a.Ws.Repos = append(a.Ws.Repos, r)
	}
	for _, q := range []string{"commit", "new branch"} {
		b.Run(q, func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				if items, _ := a.Palette().mixItems(q); len(items) == 0 {
					b.Fatal("应有匹配项")
				}
			}
		})
	}
	b.Run("只算命令", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			a.Palette().mixCommands("commit")
		}
	})
}

// 找文件：有对得齐的就不列零零散散凑的，几个词先后不管，一样好时当前仓库的在前。
func TestPaletteFindFiles(t *testing.T) {
	web := mixRepo(t, "web", "design/Button.tsx", "src/CreditCardExpirationDateInput.tsx", "src/page/one.ts", "same/index.ts")
	lib := mixRepo(t, "lib", "design/List.tsx", "same/index.ts")
	a, ask := openMix(t, testutil.Workspace(t, web.Root, lib.Root))
	p := &a.Ws.Palette
	for _, c := range []struct {
		q    string
		want []string
	}{
		{"page", []string{"文件 web/src/page/one.ts"}},
		{"pdi", []string{"文件 web/src/CreditCardExpirationDateInput.tsx"}}, // 没有对得齐的：散的也列
		{"button design", []string{"文件 web/design/Button.tsx"}},
		{"design button", []string{"文件 web/design/Button.tsx"}},
		{"list lib", []string{"文件 lib/design/List.tsx"}},
		{"button list", []string{" 在所有文件里搜 “button list”"}}, // 每个词都要有
		{"index", []string{"文件 web/same/index.ts", "文件 lib/same/index.ts"}},
	} {
		if got := ask(c.q); !slices.Equal(got, c.want) {
			t.Errorf("%s：%v，应为 %v", c.q, got, c.want)
		}
	}
	a.JumpRepo(1)
	ask("")
	if got := ask("index"); !slices.Equal(got, []string{"文件 lib/same/index.ts", "文件 web/same/index.ts"}) {
		t.Errorf("当前仓库是 lib 时 index：%v", got)
	}

	// 没找到：回车到搜索页里搜这几个字，搜索范围和别的条件不带过去
	a.Search().SearchIn(a.Ws.Repos[0], "src")
	s := &a.Ws.Search.SearchState
	s.Query.Text, s.Query.Regexp, s.Query.Include = "old", true, "*.go"
	for _, q := range []string{"zz (x", "zz (x:3"} {
		if got := ask(q); len(got) != 1 || p.Items[0].Kind != ItemSearch || p.Items[0].Keys != "⇧⌘F" {
			t.Fatalf("%s：%v", q, got)
		}
		a.Palette().AcceptPalette(p.Sel)
		if want := (search.Query{Text: q}); p.Open || s.Query != want || s.Scope != nil || a.W.Lay.SidebarMode != workspace.ModeSearch || !a.Win().WantsFocus(FocusSearch) {
			t.Errorf("%s 回车后：open=%v %+v scope=%v", q, p.Open, s.Query, s.Scope)
		}
	}
}
