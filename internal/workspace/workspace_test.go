package workspace

import (
	"bytes"
	"cmp"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	ws := filepath.Join(dir, "a.code-workspace")
	// 只写了 uri 的（VS Code 的远程文件夹）没有本地的路径，跳过
	data := "{\n  // 注释行\n  \"folders\": [{\"path\": \"x\"}, {\"uri\": \"vscode-remote://ssh-remote+h/srv\"}, {\"path\": \"/abs/y\"}]\n}\n"
	if err := os.WriteFile(ws, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	roots, err := Load(ws)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "x"), "/abs/y"}
	if !reflect.DeepEqual(roots, want) {
		t.Errorf("roots = %v，要 %v", roots, want)
	}
	if err := os.WriteFile(ws, []byte(`{"folders": []}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(ws); err == nil {
		t.Error("没有 folders 应该报错")
	}
}

func TestStateMigration(t *testing.T) {
	type want struct {
		sidebar, right, bottom bool
		mode                   string
	}
	cases := []struct {
		name, file, data string
		want             want
	}{
		{"没有文件", "", "", want{true, false, false, ModeFiles}},
		{"第 5 版 三栏都开着的照旧", StateFile, `{"version":5,"sidebar":true,"rightBar":true,"bottomBar":true}`, want{true, true, true, ModeFiles}},
		{"第 4 版", StateFile, `{"version":4,"sidebar":false,"rightBar":true,"bottomBar":false,"sidebarMode":"search"}`, want{false, true, false, ModeSearch}},
		{"第 4 版 模式读不懂", StateFile, `{"version":4,"sidebar":true,"rightBar":true,"bottomBar":true,"sidebarMode":"zzz"}`, want{true, true, true, ModeFiles}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.file != "" {
				if err := os.WriteFile(filepath.Join(dir, tc.file), []byte(tc.data), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			st, err := LoadState(dir)
			if err != nil {
				t.Fatal(err)
			}
			got := want{st.Sidebar, st.RightBar, st.BottomBar, st.SidebarMode}
			if got != tc.want {
				t.Errorf("迁移成 %+v，要 %+v", got, tc.want)
			}
			if st.Version != Version {
				t.Errorf("version = %d", st.Version)
			}
		})
	}
	// 语言服务器：只有 on / command 的读进来不变；自定义服务器（extensions、languageId）也读得进来
	t.Run("语言服务器", func(t *testing.T) {
		dir := t.TempDir()
		data := `{"version":5,"settings":{"lang":"en","languageServers":{"gopls":{"on":true,"command":"gopls -rpc.trace"},` +
			`"zls":{"on":true,"command":"zls","extensions":[".zig"],"languageId":"zig"}}}}`
		if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		st, err := LoadState(dir)
		want := map[string]LangServer{"gopls": {On: true, Cmd: "gopls -rpc.trace"}, "zls": {On: true, Cmd: "zls", Exts: []string{".zig"}, LangID: "zig"}}
		if err != nil || !reflect.DeepEqual(st.Settings.LangServers, want) {
			t.Fatalf("读成 %+v（%v）", st.Settings.LangServers, err)
		}
	})
}

// TestStateOlderFormats：比 4 老的格式（v0.1.0 以前、没发布过的版本写的）不再迁移，但照样读得进来：不报错、不挪开、
// 文件一个字节都不动；认得的键照读，认不得的（面板表、四个布尔、searches、treeStatusColors、只有 repos.json）用默认值。
func TestStateOlderFormats(t *testing.T) {
	type want struct {
		sidebar, right, bottom bool
		mode                   string
		added                  []string
		unified                bool
		sidebarW               float32
		rightW                 float32
	}
	open := want{sidebar: true, mode: ModeFiles} // 布局的默认：只开侧栏、文件树
	for _, tc := range []struct {
		name, file, data string
		want             want
	}{
		{"面板表", StateFile, `{"panels":{"files":false,"changes":true,"history":false,"terminal":false},"added":["/a"],"unified":true,"sidebarW":300,"centerPct":60}`,
			want{true, false, false, ModeFiles, []string{"/a"}, true, 300, 0}},
		{"面板表 第 1 版", StateFile, `{"version":1,"panels":{"files":false,"changes":true,"history":false,"terminal":true},"unified":true}`,
			want{true, false, false, ModeFiles, nil, true, 0, 0}},
		{"四个布尔", StateFile, `{"panels":[false,true,false,true]}`, open},
		{"只有 repos.json", "repos.json", `{"added":["/x"],"hidden":["/y"]}`, open},
		{"第 2 版", StateFile, `{"version":2,"added":["/a"],"sidebar":true,"rightBar":false,"bottomBar":true,"sidebarMode":"git","rightW":320,"searches":["needle"]}`,
			want{true, false, true, ModeGit, []string{"/a"}, false, 0, 320}},
		{"第 3 版", StateFile, `{"version":3,"sessions":{"/w/one.code-workspace":{"groups":{"/a":["stash"]}}},"settings":{"treeStatusColors":false,"theme":"dark"}}`, open},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, tc.file)
			if err := os.WriteFile(path, []byte(tc.data), 0o644); err != nil {
				t.Fatal(err)
			}
			st, err := LoadState(dir)
			if err != nil {
				t.Fatalf("老格式读不进来：%v", err)
			}
			got := want{st.Sidebar, st.RightBar, st.BottomBar, st.SidebarMode, st.Added, st.Diff == DiffUnified, st.SidebarW, st.RightW}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("读成 %+v，要 %+v", got, tc.want)
			}
			if st.Version != Version || len(st.SearchHistory) != 0 || st.Settings.TreeNoStatusColors {
				t.Errorf("version = %d，searchHistory = %v，treeNoStatusColors = %v：认不得的该是默认值", st.Version, st.SearchHistory, st.Settings.TreeNoStatusColors)
			}
			if tc.name == "第 3 版" {
				// 第 3 版的 groups 记的是收起的组，不再换算：照第 4 版的意思读（"stash" 是点开了的贮藏），别的设置照读
				if g := st.Sessions["/w/one.code-workspace"].Groups; !reflect.DeepEqual(g, map[string][]string{"/a": {"stash"}}) || st.Settings.Theme != "dark" {
					t.Errorf("groups = %v，theme = %q", g, st.Settings.Theme)
				}
			}
			// 读的时候文件不删、不截、不挪开，也不多写出别的文件
			if b, err := os.ReadFile(path); err != nil || string(b) != tc.data {
				t.Errorf("读过之后文件变了：%q（%v）", b, err)
			}
			if ents, _ := os.ReadDir(dir); len(ents) != 1 {
				t.Errorf("目录里多了文件：%v", ents)
			}
		})
	}
}

// 界面语言：5 以前的文件 lang 没写是中文，读成 "zh"；写了 "en" 的照旧；5 起没写是"按默认"，留空；没有文件也留空。
func TestStateLangMigration(t *testing.T) {
	for _, tc := range []struct{ name, data, want string }{
		{"没有文件", "", ""},
		{"原型时期", `{"panels":[true,false,true,false]}`, "zh"},
		{"4 没写", `{"version":4}`, "zh"},
		{"4 写了 en", `{"version":4,"settings":{"lang":"en"}}`, "en"},
		{"5 没写", `{"version":5}`, ""},
		{"5 写了 zh", `{"version":5,"settings":{"lang":"zh"}}`, "zh"},
		{"5 读不懂", `{"version":5,"settings":{"lang":"fr"}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.data != "" {
				if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(tc.data), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			st, err := LoadState(dir)
			if err != nil {
				t.Fatal(err)
			}
			if st.Settings.Lang != tc.want {
				t.Errorf("lang = %q，要 %q", st.Settings.Lang, tc.want)
			}
			// 存回去再读：不再迁移
			if err := SaveState(dir, st); err != nil {
				t.Fatal(err)
			}
			if again, _ := LoadState(dir); again.Settings.Lang != tc.want {
				t.Errorf("存回去再读 lang = %q，要 %q", again.Settings.Lang, tc.want)
			}
		})
	}
}

// 旧文件里的仓库列表、diff 设置和侧栏宽度要留下；存回去是新版，再读一样。
func TestStateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	old := `{"added":["/a"],"hidden":["/b"],"panels":{"files":false,"changes":true,"history":true,"terminal":false},"unified":true,"fullDiff":true,"sidebarW":300,"centerPct":60}`
	if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.Added, []string{"/a"}) || !reflect.DeepEqual(st.Hidden, []string{"/b"}) || st.Diff != DiffUnified || !st.FullDiff || st.SidebarW != 300 {
		t.Errorf("旧字段丢了: %+v", st)
	}
	st.RightW, st.BottomH = 360, 240
	if err := SaveState(dir, st); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, StateFile))
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["panels"]; ok {
		t.Error("新版不该再写 panels")
	}
	set, _ := raw["settings"].(map[string]any)
	if set["lang"] != "zh" { // 老版本默认中文，迁移时补上
		t.Errorf("老文件的语言没迁成中文：%v", set)
	}
	delete(set, "lang")
	if len(set) != 0 { // 别的设置全是默认（通透开、材质侧栏……）：一项都不写
		t.Errorf("默认设置不该写进文件：%v", set)
	}
	if raw["version"] != float64(Version) {
		t.Errorf("version = %v", raw["version"])
	}
	again, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, st) {
		t.Errorf("再读不一样:\n%+v\n%+v", again, st)
	}
}

// 没有 sessions 的第 4 版文件照原样读进来；工作区记录（连同 Git 栏收放和分组、所有分支、提交信息历史、
// 终端光标闪烁）存了再读一样，读不懂的标签丢掉。
func TestStateSessions(t *testing.T) {
	dir := t.TempDir()
	v4 := `{"version":4,"added":["/a"],"sidebar":true,"rightBar":false,"bottomBar":true,"sidebarMode":"git","sidebarW":280,"unified":true,"recent":["/a/x.go"]}`
	if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(v4), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Version != Version || st.RightBar || st.SidebarMode != ModeGit || st.SidebarW != 280 || st.Diff != DiffUnified ||
		!reflect.DeepEqual(st.Added, []string{"/a"}) || !reflect.DeepEqual(st.Recent, []string{"/a/x.go"}) || st.Sessions != nil {
		t.Fatalf("第 4 版读成了 %+v", st)
	}

	st.Sessions = map[string]*Session{
		"/w/one.code-workspace": {
			Tabs:   []Tab{{Path: "/a/x.go", Pinned: true, Line: 12, Col: 4, Top: 3}, {Path: "/a/README.md"}},
			Active: 1, Repo: "/a", Open: []string{"/a"}, Dirs: map[string][]string{"/a": {"docs", "docs/img"}},
			Git:    map[string]string{"/a": "closed", "/b": "open"},
			Groups: map[string][]string{"/a": {"stash", "untracked"}},
			Terms: map[string]*Terms{"/a": {Tabs: []TermTab{{Name: "构建", Dir: "/a/docs"}, {Sids: []string{"s1", "s2"}},
				{Split: &TermSplit{Row: true, Ratio: 0.4, A: &TermSplit{Hist: "1793001600000-3.vt"}, B: &TermSplit{Dir: "/a/src", Sid: "s3", Profile: "fish"}}},
				{InEditor: true, Num: 4}}, Active: 1}},
			Added: []string{"/x"}, Hidden: []string{"/b"}, Order: []string{"/b", "/a"},
			WtOpen: []string{"/a"},
			Layout: &Layout{Row: true, Ratio: 0.5, A: &Layout{Tabs: []int{0}}, B: &Layout{Tabs: []int{1, 2}, Sel: 1, Focus: true}},
			Panels: &Panels{Sidebar: true, BottomBar: true, SidebarMode: ModeGit, SidebarW: 300, TermW: 420, Diff: DiffUnified, DiffTrim: true, HistAll: true, HistNoGraph: true, OpenEditorsFolded: true},
		},
	}
	st.Sessions["/w/one.code-workspace"].Tabs = append(st.Sessions["/w/one.code-workspace"].Tabs,
		Tab{Path: "/a", Kind: TabVersion, Repo: "/a", Change: &TabChange{Kind: "commit", Path: "a.go", Code: "M", Commit: "5fd1", Parent: "d1e9"}, Enc: "gbk", Hex: true},
		Tab{Path: "/a", Kind: TabDiff, Repo: "/a", Change: &TabChange{Kind: "unstaged", Path: "a.go", Code: "M"}},
		Tab{Path: "/a", Kind: TabTerm, Repo: "/a", TermNum: 4},
		Tab{Path: "/a/x.go", Copy: 1, Lang: "Go", Indent: "tab", Preview: true})
	st.AppVersion, st.OpenEditorsFolded, st.TermW, st.CloneDir = "0.2.0", true, 420, "/src"
	st.MonoFont = "MesloLGS Nerd Font Mono"
	st.TaskHistory = []TaskRun{{Repo: "/a", Cmd: "make test"}}
	st.RecentCommands = []string{"git.push", "editor.wrap"}
	st.RecentWs = []string{"/w/one.code-workspace", "/w/dir"}
	st.HistNoGraph, st.DiffTrim = true, true
	st.HistBranches, st.CommitMsgs, st.Settings.TermBlink, st.Settings.TermTheme = true, []string{"修复登录", "初始提交"}, true, "Dracula"
	st.Settings.Accent, st.Settings.SolidSelection = "teal", true
	st.Settings.TreeNoFollow, st.Settings.TreeNoCompact, st.Settings.TreeNoGuides = true, true, true
	st.Settings.TreeNoStatusColors = true
	st.SearchHistory = []SearchEntry{{Text: "needle", Case: true, Word: true, Regexp: true, Include: "*.go", Exclude: "vendor/", Ignored: true, Big: true}, {Text: "TODO("}}
	st.FindHistory = []SearchEntry{{Text: "f[ab]", Regexp: true}, {Text: "needle"}}
	st.KeepCase, st.SearchLines = true, new(int) // 0 行是选过的，不是没选
	st.Windows = []string{"/w/one.code-workspace", "", "/w/dir"}
	if err := SaveState(dir, st); err != nil {
		t.Fatal(err)
	}
	again, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, st) {
		t.Fatalf("再读不一样:\n%+v\n%+v", again.Sessions, st.Sessions)
	}

	// 第 4 版的 groups 是和默认反过来的分组："stash" 是点开了的贮藏，照读
	v4 = `{"version":4,"sessions":{"/w/two.code-workspace":{"groups":{"/c":["stash"]}}}}`
	if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(v4), 0o644); err != nil {
		t.Fatal(err)
	}
	if st, err = LoadState(dir); err != nil {
		t.Fatal(err)
	}
	if g := st.Sessions["/w/two.code-workspace"].Groups; !reflect.DeepEqual(g, map[string][]string{"/c": {"stash"}}) {
		t.Errorf("第 4 版的分组读成了 %v", g)
	}
	if st.HistNoGraph {
		t.Error("旧文件没有 histNoGraph，应读成画提交图")
	}

	// 老版本存正面的 inlineBlame（默认关）：一样
	for data, off := range map[string]bool{
		`{"version":4,"settings":{"inlineBlame":false}}`:  true,
		`{"version":4,"settings":{"inlineBlame":true}}`:   false,
		`{"version":4,"settings":{}}`:                     false,
		`{"version":4,"settings":{"noInlineBlame":true}}`: true,
	} {
		if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		if st, err = LoadState(dir); err != nil {
			t.Fatal(err)
		}
		if st.Settings.NoInlineBlame != off {
			t.Errorf("%s 读成 noInlineBlame=%v", data, st.Settings.NoInlineBlame)
		}
	}

	// 老版本的 softWrap 开关（所有文件一起）：开着的读成 wrap "all"，没开、没写的照新的默认（只给文字文件换行）；
	// 已经写了 wrap 的照 wrap
	for data, want := range map[string]string{
		`{"version":4,"settings":{"softWrap":true}}`:              "all",
		`{"version":4,"settings":{"softWrap":false}}`:             "",
		`{"version":4,"settings":{}}`:                             "",
		`{"version":4,"settings":{"softWrap":true,"wrap":"off"}}`: "off",
	} {
		if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		if st, err = LoadState(dir); err != nil {
			t.Fatal(err)
		}
		if st.Settings.Wrap != want {
			t.Errorf("%s 读成 wrap=%q", data, st.Settings.Wrap)
		}
	}

	bad := `{"version":4,"sessions":{"/w/x.code-workspace":{"tabs":[{"path":"rel.go"},{"path":"/ok.go","line":-1},{"path":"/ok.go","line":2}],"active":7},"/w/nil.code-workspace":null}}`
	if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err = LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := st.Sessions["/w/x.code-workspace"]
	if len(st.Sessions) != 1 || s == nil || !reflect.DeepEqual(s.Tabs, []Tab{{Path: "/ok.go", Line: 2}}) || s.Active != -1 {
		t.Fatalf("读不懂的没丢干净：%+v", st.Sessions)
	}

	// 最近的工作区：相对路径和重复的丢掉，最多 MaxRecentWs 个；会话里加进来、移除的仓库也只认绝对路径
	recent := `"rel","/w/0","/w/0"`
	for i := range MaxRecentWs + 2 {
		recent += `,"/w/` + strconv.Itoa(i) + `"`
	}
	bad = `{"version":4,"recentWs":[` + recent + `],"sessions":{"/w/x.code-workspace":{"added":["rel","/x"],"hidden":["/b","b"]}}}`
	if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	if st, err = LoadState(dir); err != nil {
		t.Fatal(err)
	}
	if len(st.RecentWs) != MaxRecentWs || st.RecentWs[0] != "/w/0" || st.RecentWs[1] != "/w/1" || st.RecentWs[MaxRecentWs-1] != "/w/"+strconv.Itoa(MaxRecentWs-1) {
		t.Errorf("最近的工作区没理干净：%q", st.RecentWs)
	}
	if s := st.Sessions["/w/x.code-workspace"]; !reflect.DeepEqual(s.Added, []string{"/x"}) || !reflect.DeepEqual(s.Hidden, []string{"/b"}) {
		t.Errorf("会话里的仓库：added=%q hidden=%q", s.Added, s.Hidden)
	}

	// 终端标签：相对路径的仓库根和目录丢掉，多了截掉，当前标签越界回到第一个；主题名带换行的不认
	tabs := `{"name":"t","dir":"/a"}`
	for range MaxTermTabs {
		tabs += `,{}`
	}
	bad = `{"version":4,"settings":{"termTheme":"x\ny"},"sessions":{"/w/x.code-workspace":{"terms":{"rel":{"tabs":[{}]},"/a":{"tabs":[{"dir":"rel"},` + tabs + `],"active":999},"/b":null}}}}`
	if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err = LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	ts := st.Sessions["/w/x.code-workspace"].Terms
	if len(ts) != 1 || ts["/a"] == nil || len(ts["/a"].Tabs) != MaxTermTabs || !reflect.DeepEqual(ts["/a"].Tabs[0], TermTab{Name: "t", Dir: "/a"}) || ts["/a"].Active != 0 {
		t.Fatalf("终端标签没理干净：%+v", ts)
	}
	if st.Settings.TermTheme != "" {
		t.Fatalf("主题名 %q 应该不认", st.Settings.TermTheme)
	}

	// 以前的风格、窗口底、材质（和更早的通透开关）没有了：存着的读进来忽略，不报错，别的设置照留，再存就没有这几个键
	old := `{"version":4,"settings":{"look":"grove","backdrop":"vibrancy","material":"glass","opaque":true,"accent":"teal"}}`
	if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	if st, err = LoadState(dir); err != nil || !reflect.DeepEqual(st.Settings, Settings{Accent: "teal", Lang: st.Settings.Lang}) {
		t.Errorf("旧的外观设置读成了 %+v（%v）", st.Settings, err)
	}
	if b, err := json.Marshal(st.Settings); err != nil || strings.Contains(string(b), "look") || strings.Contains(string(b), "backdrop") || strings.Contains(string(b), "material") {
		t.Errorf("存出来的设置还带着旧键：%s（%v）", b, err)
	}

	// 强调色：认识的照读；存成默认那个的、不认识的读回来是 ""（默认）；跟随系统（不是默认）存实名
	for v, want := range map[string]string{"teal": "teal", "steel": "steel", "graphite": "graphite", "system": "system", DefaultAccent: "", "blue": "blue", "forest": "forest", "": ""} {
		if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(`{"version":4,"settings":{"accent":"`+v+`"}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if st, err = LoadState(dir); err != nil || st.Settings.Accent != want || AccentOf(st.Settings.Accent) != cmp.Or(want, DefaultAccent) {
			t.Errorf("存的强调色 %q 读成了 %q（%v）", v, st.Settings.Accent, err)
		}
	}
	if DefaultAccent != "black" || Accents[0] != "system" || Accents[1] != "" || len(Accents) != len(AccentKeys) || slices.Contains(Accents, DefaultAccent) {
		t.Errorf("强调色的选项 %q（默认 %q）", Accents, DefaultAccent)
	}
}

// 读的时候清理会话和几张表：该是绝对路径的（仓库根、工作区、文件）相对路径的丢掉，几张表截到上限；合法的原样留着。
func TestStateClamp(t *testing.T) {
	dir := t.TempDir()
	many := func(n int, f func(i int) string) string {
		var parts []string
		for i := range n {
			parts = append(parts, f(i))
		}
		return strings.Join(parts, ",")
	}
	data := `{"version":4,
	 "recent":["rel.go","/a/0.go","/a/0.go",` + many(MaxRecent+5, func(i int) string { return `"/a/` + strconv.Itoa(i) + `.go"` }) + `],
	 "commitMsgs":["", "  ",` + many(MaxCommitMsgs+5, func(i int) string { return `"m` + strconv.Itoa(i) + `"` }) + `],
	 "searchHistory":[{"text":""},` + many(MaxSearches+5, func(i int) string { return `{"text":"q` + strconv.Itoa(i) + `"}` }) + `],
	 "findHistory":[{"text":""},` + many(MaxSearches+5, func(i int) string { return `{"text":"f` + strconv.Itoa(i) + `"}` }) + `],
	 "recentCommands":["","c0",` + many(MaxRecentCommands+5, func(i int) string { return `"c` + strconv.Itoa(i) + `"` }) + `],
	 "windows":["rel.code-workspace","","/w/one.code-workspace",""],
	 "added":["rel","/x"],
	 "sessions":{"/w/one.code-workspace":{
	   "repo":"rel","open":["rel","/a"],"wtOpen":["/a","b"],
	   "dirs":{"rel":["docs"],"/a":["docs","/abs",""],"/b":["/abs"]},
	   "git":{"rel":"open","/a":"closed","/b":"sideways"},
	   "groups":{"rel":["stash"],"/a":["stash"]}}}}`
	if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Recent) != MaxRecent || st.Recent[0] != "/a/0.go" || st.Recent[1] != "/a/1.go" {
		t.Errorf("最近的文件：%d 个 %q…", len(st.Recent), st.Recent[:min(3, len(st.Recent))])
	}
	if len(st.CommitMsgs) != MaxCommitMsgs || st.CommitMsgs[0] != "m0" {
		t.Errorf("提交信息：%d 条 %q…", len(st.CommitMsgs), st.CommitMsgs[:min(3, len(st.CommitMsgs))])
	}
	if len(st.SearchHistory) != MaxSearches || st.SearchHistory[0].Text != "q0" {
		t.Errorf("最近搜索：%d 条 %+v…", len(st.SearchHistory), st.SearchHistory[:min(3, len(st.SearchHistory))])
	}
	if len(st.FindHistory) != MaxSearches || st.FindHistory[0].Text != "f0" {
		t.Errorf("以前找过的：%d 条 %+v…", len(st.FindHistory), st.FindHistory[:min(3, len(st.FindHistory))])
	}
	if len(st.RecentCommands) != MaxRecentCommands || st.RecentCommands[0] != "c0" || st.RecentCommands[1] != "c1" {
		t.Errorf("最近的命令：%q", st.RecentCommands)
	}
	if !reflect.DeepEqual(st.Windows, []string{"", "/w/one.code-workspace", ""}) || !reflect.DeepEqual(st.Added, []string{"/x"}) {
		t.Errorf("窗口 %q、added %q", st.Windows, st.Added)
	}
	s := st.Sessions["/w/one.code-workspace"]
	want := &Session{Active: -1, Open: []string{"/a"}, WtOpen: []string{"/a"},
		Dirs:   map[string][]string{"/a": {"docs"}},
		Git:    map[string]string{"/a": "closed"},
		Groups: map[string][]string{"/a": {"stash"}}}
	if !reflect.DeepEqual(s, want) {
		t.Errorf("会话读成了 %+v，要 %+v", s, want)
	}

	// 合法的一点不丢：满上限的表、空工作区的窗口重复、仓库根下的目录
	full := Default()
	for i := range MaxRecent {
		full.Recent = append(full.Recent, "/a/"+strconv.Itoa(i)+".go")
	}
	for i := range MaxCommitMsgs {
		full.CommitMsgs = append(full.CommitMsgs, "修了第 "+strconv.Itoa(i)+" 个\n\n正文")
	}
	for i := range MaxSearches {
		full.SearchHistory = append(full.SearchHistory, SearchEntry{Text: "q" + strconv.Itoa(i), Regexp: i%2 == 0})
		full.FindHistory = append(full.FindHistory, SearchEntry{Text: "f" + strconv.Itoa(i), Word: i%2 == 0})
	}
	full.Windows = []string{"", "", "/w/a.code-workspace", "/w/dir"}
	full.Sessions = map[string]*Session{"/w/a.code-workspace": {Active: -1, Repo: "/a", Open: []string{"/a", "/b"}, WtOpen: []string{"/b"},
		Dirs: map[string][]string{"/a": {"docs", "docs/img"}}, Git: map[string]string{"/a": "open", "/b": "closed"},
		Groups: map[string][]string{"/b": {"staged"}}}}
	if err := SaveState(dir, full); err != nil {
		t.Fatal(err)
	}
	if again, err := LoadState(dir); err != nil || !reflect.DeepEqual(again, full) {
		t.Errorf("合法的读回来变了（%v）:\n%+v\n%+v", err, again, full)
	}
}

// docs/architecture/state.md 的 state.json 示例要写出 State、Session（连同它挂的 Tab、Terms、Layout、Panels……）的每个键：
// 加了字段却没补文档时这里报。Settings 的键太多，不要求都在示例里。
func TestStateDocKeys(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "architecture", "state.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	start := strings.Index(doc, "### state.json")
	if start < 0 {
		t.Fatal("docs/architecture/state.md 里没有 \"### state.json\" 一节")
	}
	doc = doc[start:]
	if i := strings.Index(doc, "```json"); i >= 0 {
		doc = doc[i:]
		if j := strings.Index(doc[len("```json"):], "```"); j >= 0 {
			doc = doc[:len("```json")+j]
		}
	}
	seen := map[reflect.Type]bool{}
	var walk func(typ reflect.Type, path string)
	walk = func(typ reflect.Type, path string) {
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map {
			typ = typ.Elem()
		}
		if typ.Kind() != reflect.Struct || seen[typ] || typ == reflect.TypeOf(Settings{}) {
			return
		}
		seen[typ] = true
		for i := range typ.NumField() {
			f := typ.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "" || name == "-" {
				continue
			}
			if !strings.Contains(doc, `"`+name+`"`) {
				t.Errorf("docs/architecture/state.md 的 state.json 示例里没有 %s.%s（%q）：补进示例", path, f.Name, name)
			}
			walk(f.Type, path+"."+f.Name)
		}
	}
	walk(reflect.TypeOf(State{}), "State")
}

func TestStateBadFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, StateFile), []byte("{坏"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := LoadState(dir)
	if err == nil {
		t.Error("坏文件应该报错")
	}
	if !reflect.DeepEqual(st, Default()) {
		t.Errorf("坏文件应该回到默认: %+v", st)
	}
	// 坏文件改名留着（下次存盘不盖掉它），错误里说了新名字
	if _, err := os.Stat(filepath.Join(dir, StateFile)); !os.IsNotExist(err) {
		t.Errorf("坏文件该挪开：%v", err)
	}
	kept, _ := filepath.Glob(filepath.Join(dir, StateFile+".broken-*"))
	if len(kept) != 1 || err == nil || !strings.Contains(err.Error(), filepath.Base(kept[0])) {
		t.Fatalf("坏文件留着的：%v（错：%v）", kept, err)
	}
	if b, _ := os.ReadFile(kept[0]); string(b) != "{坏" {
		t.Errorf("留着的内容变了：%q", b)
	}
	if err := SaveState(dir, Default()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(kept[0]); string(b) != "{坏" {
		t.Errorf("存盘盖掉了留着的坏文件：%q", b)
	}
}

// M59：有 state.json 却读不了（权限不对）：和读不懂的一样挪开留着，用默认值，下次存盘不盖掉它。
func TestStateUnreadableFile(t *testing.T) {
	dir := t.TempDir()
	st := Default()
	st.Recent = []string{"/a"}
	if err := SaveState(dir, st); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, StateFile))
	if err := os.Chmod(filepath.Join(dir, StateFile), 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(filepath.Join(dir, StateFile)); err == nil {
		t.Skip("读得了权限 000 的文件（以 root 运行？）")
	}
	got, err := LoadState(dir)
	if err == nil {
		t.Error("读不了的 state.json 应该报错")
	}
	if !reflect.DeepEqual(got, Default()) {
		t.Errorf("读不了应该回到默认: %+v", got)
	}
	kept, _ := filepath.Glob(filepath.Join(dir, StateFile+".broken-*"))
	if len(kept) != 1 || err == nil || !strings.Contains(err.Error(), filepath.Base(kept[0])) {
		t.Fatalf("读不了的文件留着的：%v（错：%v）", kept, err)
	}
	if err := SaveState(dir, Default()); err != nil {
		t.Fatal(err)
	}
	os.Chmod(kept[0], 0o644)
	if b, _ := os.ReadFile(kept[0]); string(b) != string(before) {
		t.Errorf("存盘盖掉了读不了的那份：%q", b)
	}
}

// 写 state.json 是先写临时文件再改名：没有剩下的临时文件；写不进去（目录只读）时原来的文件原样留着。
func TestStateAtomicWrite(t *testing.T) {
	dir := t.TempDir()
	st := Default()
	st.Recent = []string{"/a"}
	if err := SaveState(dir, st); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, StateFile))
	if fi, _ := os.Stat(filepath.Join(dir, StateFile)); fi.Mode().Perm() != 0o644 {
		t.Errorf("权限 %v", fi.Mode().Perm())
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	st.Recent = []string{"/b"}
	if err := SaveState(dir, st); err == nil {
		t.Skip("目录只读也写进去了（以 root 运行？）")
	}
	if after, _ := os.ReadFile(filepath.Join(dir, StateFile)); string(after) != string(before) {
		t.Errorf("写失败时原来的文件变了：%s", after)
	}
	os.Chmod(dir, 0o755)
	if err := SaveState(dir, st); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		var names []string
		for _, e := range ents {
			names = append(names, e.Name())
		}
		t.Errorf("剩下了临时文件：%v", names)
	}
	if got, _ := LoadState(dir); len(got.Recent) != 1 || got.Recent[0] != "/b" {
		t.Errorf("读回来：%v", got.Recent)
	}

	// 是符号链接（放在 dotfiles 仓库里）：写到它指的文件，链接还是链接
	real := filepath.Join(t.TempDir(), "grove.json")
	if err := os.Rename(filepath.Join(dir, StateFile), real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(dir, StateFile)); err != nil {
		t.Fatal(err)
	}
	st.Recent = []string{"/c"}
	if err := SaveState(dir, st); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(filepath.Join(dir, StateFile)); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("链接被换成了普通文件：%v %v", fi, err)
	}
	if b, _ := os.ReadFile(real); !strings.Contains(string(b), `"/c"`) {
		t.Errorf("链接指的文件没写到：%s", b)
	}
}

// Store：几个窗口共用的 state.json。存的是副本（State 改了不影响它）；没变就不写；没有目录不存；写出来的和 SaveState 一样。
func TestStore(t *testing.T) {
	dir := t.TempDir()
	st := Default()
	st.RecentWs, st.Sessions = []string{"/w/a"}, map[string]*Session{"/w/a": {Repo: "/a"}}
	s := NewStore(dir, st)
	st.RecentWs[0] = "/w/改了"
	got := s.State()
	got.RecentWs[0], got.Sessions["/w/b"] = "/w/也改了", &Session{}
	if again := s.State(); again.RecentWs[0] != "/w/a" || len(again.Sessions) != 1 {
		t.Fatalf("Store 拿的不是副本：%+v", again)
	}

	changed, err := s.Save(func(st *State) { st.Windows = []string{"/w/a", ""} })
	if !changed || err != nil {
		t.Fatalf("第一次存：%v %v", changed, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, StateFile))
	other := t.TempDir()
	if err := SaveState(other, s.State()); err != nil {
		t.Fatal(err)
	}
	if want, _ := os.ReadFile(filepath.Join(other, StateFile)); string(b) != string(want) {
		t.Errorf("Store 写的和 SaveState 不一样：\n%s\n%s", b, want)
	}
	os.Remove(filepath.Join(dir, StateFile))
	if changed, _ := s.Save(func(st *State) { st.Windows = []string{"/w/a", ""} }); changed {
		t.Error("没变也写了")
	}
	if _, err := os.Stat(filepath.Join(dir, StateFile)); !os.IsNotExist(err) {
		t.Errorf("没变也写了：%v", err)
	}
	if changed, _ := NewStore("", Default()).Save(func(st *State) { st.Recent = []string{"/x"} }); changed {
		t.Error("没有目录也存了")
	}
}

// TestLoadSettings 读 .code-workspace 的 settings 和 .vscode/settings.json 的 files.exclude：JSONC（行尾注释、块注释、
// 多余的逗号），只认值为 true 的，带 when 的对象和 false 的跳过；没有 .vscode/settings.json 不算错。
func TestLoadSettings(t *testing.T) {
	dir := t.TempDir()
	ws := filepath.Join(dir, "a.code-workspace")
	os.WriteFile(ws, []byte(`{
	// 文件夹
	"folders": [{"path": "x"},],
	"settings": {
		"files.exclude": {
			"**/node_modules": true, // 行尾注释
			"build": true,
			/* 块注释 */ "dist": false,
			"**/*.js": {"when": "$(basename).ts"},
			"a//b": true,
		},
	},
}`), 0o644)
	s, err := LoadSettings(ws)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"**/node_modules", "a//b", "build"}; !slices.Equal(s.Exclude, want) {
		t.Errorf("Exclude = %q, 要 %q", s.Exclude, want)
	}
	if roots, err := Load(ws); err != nil || len(roots) != 1 {
		t.Errorf("Load = %v, %v（多余的逗号也认）", roots, err)
	}
	if s, err := LoadFolderSettings(dir); err != nil || len(s.Exclude) != 0 {
		t.Errorf("没有 .vscode/settings.json：%v, %v", s, err)
	}
	os.MkdirAll(filepath.Join(dir, ".vscode"), 0o755)
	os.WriteFile(filepath.Join(dir, ".vscode", "settings.json"), []byte("{\"files.exclude\": {\"*.log\": true, \"x\": false}}\n"), 0o644)
	if s, err := LoadFolderSettings(dir); err != nil || !slices.Equal(s.Exclude, []string{"*.log"}) {
		t.Errorf("LoadFolderSettings = %v, %v", s, err)
	}
	os.WriteFile(filepath.Join(dir, ".vscode", "settings.json"), []byte("{\"files.exclude\": "), 0o644)
	if _, err := LoadFolderSettings(dir); err == nil {
		t.Error("坏的 JSON 要报错")
	}
	if got := string(StripJSONC([]byte(`{"a": "x // y /* z */", "b": [1, 2, ], } // c`))); got != `{"a": "x // y /* z */", "b": [1, 2 ] } ` {
		t.Errorf("StripJSONC = %q", got)
	}
}

// 能用的终端配置（Profiles）：名字空的、重名的（留前面的）、命令空的、参数超过 4096 字节的不算，环境里不是 K=V 的行
// 去掉，最多 10 个；名字和命令去掉两头空白；sh -c 跟几百字节的脚本照样能用。Profile 按名字找，"" 和没有的是 nil；
// Command 没参数是 -l。Clamp（读 state.json）不拿它重写表：用不了的行原样留着，只去掉整行空着的、多出 10 个的。
func TestProfilesClamp(t *testing.T) {
	script := "echo " + strings.Repeat("x", 300)
	s := Settings{TermProfiles: []TermProfile{
		{Name: " fish ", Shell: " fish ", Env: []string{"A=1", "bad", "=x", "B C=2", "D="}},
		{Name: "", Shell: "/bin/zsh"},
		{Name: "fish", Shell: "/bin/bash"},
		{Name: "noshell"},
		{Name: "long", Shell: "/bin/sh", Args: []string{strings.Repeat("x", 4097)}},
		{Name: "nu", Shell: "/opt/homebrew/bin/nu", Args: []string{"--login", "-e", "echo hi"}},
		{Name: "script", Shell: "/bin/sh", Args: []string{"-c", script}},
	}}
	for i := range 12 {
		s.TermProfiles = append(s.TermProfiles, TermProfile{Name: "p" + strconv.Itoa(i), Shell: "/bin/sh"})
	}
	ps := s.Profiles()
	if len(ps) != MaxTermProfiles {
		t.Fatalf("能用的 %d 个：%+v", len(ps), ps)
	}
	f := ps[0]
	if f.Name != "fish" || f.Shell != "fish" || !slices.Equal(f.Env, []string{"A=1", "D="}) || !slices.Equal(f.Command(), []string{"fish", "-l"}) {
		t.Fatalf("第一个：%+v", f)
	}
	if nu := s.Profile("nu"); nu == nil || !slices.Equal(nu.Command(), []string{"/opt/homebrew/bin/nu", "--login", "-e", "echo hi"}) {
		t.Fatalf("nu：%+v", nu)
	}
	if sc := s.Profile("script"); sc == nil || !slices.Equal(sc.Command(), []string{"/bin/sh", "-c", script}) {
		t.Fatalf("script：%+v", sc)
	}
	if ps[1].Name != "nu" || ps[2].Name != "script" || ps[3].Name != "p0" || s.Profile("") != nil || s.Profile("long") != nil || s.Profile("p7") != nil {
		t.Fatalf("顺序、找不到的：%+v", ps)
	}

	raw := []TermProfile{
		{Name: "fish", Shell: "/bin/fish", Env: []string{"A=1", "bad"}},
		{},
		{Name: "long", Shell: "/bin/sh", Args: []string{strings.Repeat("x", 5000)}},
		{Name: "half"},
	}
	c := Settings{TermProfiles: slices.Clone(raw)}
	c.Clamp()
	if want := []TermProfile{raw[0], raw[2], raw[3]}; !reflect.DeepEqual(c.TermProfiles, want) {
		t.Fatalf("Clamp 以后：%+v", c.TermProfiles)
	}
	for i := range 12 {
		c.TermProfiles = append(c.TermProfiles, TermProfile{Name: "q" + strconv.Itoa(i), Shell: "/bin/sh"})
	}
	c.Clamp()
	if len(c.TermProfiles) != MaxTermProfiles {
		t.Fatalf("Clamp 留了 %d 行", len(c.TermProfiles))
	}
}

// 带 UTF-8 BOM 的工作区文件、.vscode/settings.json 照样读得出，拖动排序照样写得回去（BOM 留着）。
func TestJSONCBOM(t *testing.T) {
	dir := t.TempDir()
	ws := filepath.Join(dir, "a.code-workspace")
	data := "\xef\xbb\xbf{\n  // 注释\n  \"folders\": [{\"path\": \"x\"}, {\"path\": \"y\"},],\n}\n"
	if err := os.WriteFile(ws, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	x, y := filepath.Join(dir, "x"), filepath.Join(dir, "y")
	roots, err := Load(ws)
	if err != nil || !slices.Equal(roots, []string{x, y}) {
		t.Fatalf("带 BOM 的工作区：%v，%v", roots, err)
	}
	if err := Reorder(ws, []string{y, x}); err != nil {
		t.Fatalf("带 BOM 的工作区拖动排序：%v", err)
	}
	got, _ := os.ReadFile(ws)
	if want := "\xef\xbb\xbf{\n  // 注释\n  \"folders\": [{\"path\": \"y\"}, {\"path\": \"x\"},],\n}\n"; string(got) != want {
		t.Errorf("排完：%q", got)
	}
	os.MkdirAll(filepath.Join(dir, ".vscode"), 0o755)
	os.WriteFile(filepath.Join(dir, ".vscode", "settings.json"), []byte("\xef\xbb\xbf{\"files.exclude\": {\"*.log\": true}}"), 0o644)
	if s, err := LoadFolderSettings(dir); err != nil || !slices.Equal(s.Exclude, []string{"*.log"}) {
		t.Errorf("带 BOM 的 settings.json：%v，%v", s, err)
	}
}

// TestSaveBadFloat：存不进 JSON 的数（NaN、无穷）SaveState、Store.Save 都报错，磁盘上原来的 state.json 一个字节不动。
func TestSaveBadFloat(t *testing.T) {
	dir := t.TempDir()
	good := Default()
	good.Settings.Theme = "dark"
	good.SidebarW = 280
	if err := SaveState(dir, good); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(dir, StateFile))
	if err != nil {
		t.Fatal(err)
	}

	// SaveState 遇到 NaN / +Inf / -Inf 必须报错且不破坏现有 state.json
	for _, bad := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		st := good.Clone()
		st.SidebarW = bad
		if err := SaveState(dir, st); err == nil {
			t.Fatalf("SidebarW=%v 应该编码失败", bad)
		}
		after, _ := os.ReadFile(filepath.Join(dir, StateFile))
		if !bytes.Equal(before, after) {
			t.Fatalf("SaveState 失败后破坏了 state.json：%q", after)
		}
	}

	// Store.Save 同样不能覆盖 state.json
	store := NewStore(dir, good)
	changed, err := store.Save(func(st *State) {
		st.Settings.EditorSize = float32(math.NaN())
	})
	if changed || err == nil {
		t.Fatalf("Store.Save(NaN) changed=%v err=%v", changed, err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, StateFile))
	if !bytes.Equal(before, after) {
		t.Fatalf("Store.Save 失败后破坏了 state.json：%q", after)
	}
}

// TestClampNaN：Clamp、Set 把 NaN、无穷换成能用的值。
func TestClampNaN(t *testing.T) {
	nan32 := float32(math.NaN())
	inf32 := float32(math.Inf(1))
	p := Panels{SidebarW: nan32, RightW: inf32, BottomH: -inf32, TermW: nan32}
	p.Clamp()
	if p.SidebarW != 0 || p.RightW != 0 || p.BottomH != 0 || p.TermW != 0 {
		t.Fatalf("Panels.Clamp 未清除 NaN/Inf：%+v", p)
	}
	s := Settings{EditorSize: nan32, TermSize: inf32}
	s.Clamp()
	if s.EditorSize != 0 || s.TermSize != 0 {
		t.Fatalf("Settings.Clamp 未清除 NaN/Inf：%+v", s)
	}
	Number("editorSize").Set(&s, math.NaN())
	if math.IsNaN(float64(s.EditorSize)) || s.EditorSize != 12.5 {
		t.Fatalf("NumberSetting.Set(NaN) 存了 %v", s.EditorSize)
	}
	sp := clampSplit(&TermSplit{Row: true, Ratio: nan32, A: &TermSplit{}, B: &TermSplit{}})
	if sp == nil || sp.Ratio != 0.5 {
		t.Fatalf("clampSplit 未修复 NaN 比例：%+v", sp)
	}
	lay := clampLayout(&Layout{Row: true, Ratio: nan32, A: &Layout{Tabs: []int{0}}, B: &Layout{Tabs: []int{1}}}, []int{0, 1}, 0)
	if lay == nil || lay.Ratio != 0.5 {
		t.Fatalf("clampLayout 未修复 NaN 比例：%+v", lay)
	}
}

// TestStateNotAnObject：内容是 "null"、数组、数字或空白的 state.json 必须当损坏文件隔离，
// 不能静默重置成默认值。
func TestStateNotAnObject(t *testing.T) {
	for _, raw := range []string{"null", "  null\n", "[1,2,3]", "42", `""`, "   "} {
		t.Run(raw, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(raw), 0o644); err != nil {
				t.Fatal(err)
			}
			st, err := LoadState(dir)
			if err == nil {
				t.Fatalf("LoadState(%q) 应该报错并隔离", raw)
			}
			if !reflect.DeepEqual(st, Default()) {
				t.Fatalf("报错时应返回 Default：%+v", st)
			}
			if _, statErr := os.Stat(filepath.Join(dir, StateFile)); !os.IsNotExist(statErr) {
				t.Fatalf("损坏的 state.json 未被挪开：%v", statErr)
			}
			broken, _ := filepath.Glob(filepath.Join(dir, StateFile+".broken-*"))
			if len(broken) != 1 {
				t.Fatalf("隔离文件数 = %d：%v", len(broken), broken)
			}
		})
	}
}

// TestClampRemapsLayout：移除非法 Tab 时，Active 与 Layout 叶子节点的下标按新表重映射，不会错位。
func TestClampRemapsLayout(t *testing.T) {
	dir := t.TempDir()
	raw := `{
  "version": 5,
  "sessions": {
    "/w/ws": {
      "tabs": [
        {"path": "rel.go"},
        {"path": "/a.go"},
        {"path": "/bad.go", "line": -1},
        {"path": "/c.go"},
        {"path": "/d.go"}
      ],
      "active": 3,
      "layout": {
        "row": true,
        "ratio": 0.4,
        "a": {"tabs": [0, 1], "sel": 1},
        "b": {"tabs": [2, 3, 4], "sel": 2, "focus": true}
      }
    },
    "/w/collapse": {
      "tabs": [
        {"path": "rel.go"},
        {"path": "/only.go"}
      ],
      "active": 0,
      "layout": {
        "row": true,
        "ratio": 0.5,
        "a": {"tabs": [0]},
        "b": {"tabs": [1], "sel": 0}
      }
    }
  }
}`
	if err := os.WriteFile(filepath.Join(dir, StateFile), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := st.Sessions["/w/ws"]
	if len(s.Tabs) != 3 || s.Tabs[0].Path != "/a.go" || s.Tabs[1].Path != "/c.go" || s.Tabs[2].Path != "/d.go" {
		t.Fatalf("Tabs = %+v", s.Tabs)
	}
	if s.Active != 1 {
		t.Fatalf("Active = %d，要 1（/c.go）", s.Active)
	}
	if s.Layout == nil || s.Layout.A == nil || s.Layout.B == nil {
		t.Fatalf("Layout = %+v", s.Layout)
	}
	if !slices.Equal(s.Layout.A.Tabs, []int{0}) || s.Layout.A.Sel != 0 {
		t.Fatalf("Layout.A = %+v，要 tabs=[0] sel=0", s.Layout.A)
	}
	if !slices.Equal(s.Layout.B.Tabs, []int{1, 2}) || s.Layout.B.Sel != 1 || !s.Layout.B.Focus {
		t.Fatalf("Layout.B = %+v，要 tabs=[1 2] sel=1 focus=true", s.Layout.B)
	}

	// Active 指向被删掉的标签 → -1；只剩一个叶子组 → Layout 折叠为 nil
	sc := st.Sessions["/w/collapse"]
	if len(sc.Tabs) != 1 || sc.Tabs[0].Path != "/only.go" || sc.Active != -1 || sc.Layout != nil {
		t.Fatalf("collapse session = %+v", sc)
	}
}

// FuzzLoadState：任意字节内容喂给 LoadState 都不应 panic；读成功的状态一定能正常 encode 回 JSON。
func FuzzLoadState(f *testing.F) {
	f.Add([]byte(`{}`))
	f.Add([]byte(`null`))
	f.Add([]byte(`[]`))
	f.Add([]byte(`{"version":5,"sidebar":true,"settings":{"theme":"dark","editorSize":14}}`))
	f.Add([]byte(`{"version":3,"sessions":{"/w":{"tabs":[{"path":"rel"},{"path":"/a"}],"active":1,"layout":{"row":true,"ratio":0.5,"a":{"tabs":[0]},"b":{"tabs":[1]}}}}}`))
	f.Add([]byte(`{"panels":[true,false,true,false]}`))
	f.Add([]byte(`{"version":4,"searches":["a",""]}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, StateFile), data, 0o644); err != nil {
			return
		}
		st, err := LoadState(dir)
		if err != nil {
			return
		}
		if _, err := encode(st); err != nil {
			t.Fatalf("LoadState 成功但 encode 失败：%v", err)
		}
	})
}

// diff 怎么排：没选过不写，选过的写成 true / false，读回来一样；认不得的当没选过。
func TestDiffLayoutJSON(t *testing.T) {
	for _, tc := range []struct {
		lay  DiffLayout
		want string
	}{{DiffAuto, ``}, {DiffUnified, `"unified":true`}, {DiffSplit, `"unified":false`}} {
		b, err := json.Marshal(Panels{Diff: tc.lay})
		if err != nil {
			t.Fatal(err)
		}
		if got := string(b); tc.want != "" && !strings.Contains(got, tc.want) || tc.want == "" && strings.Contains(got, "unified") {
			t.Errorf("%d 写成了 %s", tc.lay, got)
		}
		var p Panels
		if err := json.Unmarshal(b, &p); err != nil || p.Diff != tc.lay {
			t.Errorf("%d 读回来是 %d：%v", tc.lay, p.Diff, err)
		}
	}
	p := Panels{Diff: DiffSplit}
	if err := json.Unmarshal([]byte(`{"unified":null}`), &p); err != nil || p.Diff != DiffAuto {
		t.Errorf("null 该是没选过：%d %v", p.Diff, err)
	}
}
