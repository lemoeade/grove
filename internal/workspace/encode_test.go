package workspace

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"testing"
)

func marshalStdlib(st State) ([]byte, error) {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// fullPopulatedState 构造把 State 可达的所有结构体每一个字段都填上非零值的样例，用于与标准库逐字节比对。
func fullPopulatedState() State {
	return State{
		Version: Version,
		Shared: &Shared{
			AppVersion: "1.2.3-beta.1",
			RecentWs:   []string{"/ws/alpha.code-workspace", "/ws/beta"},
			Recent:     []string{"/repo/a/main.go", "/repo/b/README.md"},
			CommitMsgs: []string{"feat: initial", "fix: edge case\n\nbody"},
			SearchHistory: []SearchEntry{
				{
					Text:    "needle",
					Case:    true,
					Word:    true,
					Regexp:  true,
					Include: "*.go",
					Exclude: "vendor/",
					Ignored: true,
					Big:     true,
				},
				{Text: "plain"},
			},
			TaskHistory: []TaskRun{
				{Repo: "/repo/a", Cmd: "go test ./..."},
				{Repo: "/repo/b", Cmd: "make build"},
			},
			CloneDir: "/Users/dev/code",
			Settings: Settings{
				Theme:              "dark",
				Look:               "grove",
				Backdrop:           "vibrancy",
				Material:           "glass",
				Accent:             "teal",
				SolidSelection:     true,
				Zoom:               125,
				Frost:              85,
				NoDiagrams:         true,
				NoRemoteImages:     true,
				NoPreviewSync:      true,
				NoEditorSync:       true,
				EditorFont:         "JetBrains Mono",
				EditorSize:         13.5,
				Indent:             "4",
				Wrap:               "all",
				Whitespace:         "all",
				AutoSave:           "delay",
				TrimTrailing:       true,
				FinalNewline:       true,
				NoStickyScroll:     true,
				NoWordComplete:     true,
				NoHoverDef:         true,
				ShowIgnored:        true,
				NoLocalHistory:     true,
				HistoryDays:        90,
				TreeNoFollow:       true,
				TreeNoCompact:      true,
				TreeNoGuides:       true,
				TreeNoStatusColors: true,
				TreeIconsPlain:     true,
				Exclude:            "*.log,dist/",
				ShowOpenEditors:    true,
				Shell:              "/bin/zsh",
				TermFont:           "SF Mono",
				TermSize:           12.5,
				TermTheme:          "Dracula",
				Scrollback:         50,
				TermBlink:          true,
				TermDock:           "right",
				TermDaemon:         true,
				TermOptionAsAlt:    true,
				TermCopyOnSelect:   true,
				TermProfiles: []TermProfile{
					{Name: "fish", Shell: "/opt/homebrew/bin/fish", Args: []string{"-l", "-c", "echo hi"}, Env: []string{"A=1", "B=2"}},
					{Name: "sh", Shell: "/bin/sh"},
				},
				AgentNames:    "claude,codex",
				NoAgentNotify: true,
				PullMode:      "rebase",
				AutoPush:      true,
				ShowWorktrees: true,
				ShowStashes:   true,
				AuthorName:    "Alice",
				AuthorEmail:   "alice@example.com",
				NoInlineBlame: true,
				NoBlameStatus: true,
				WebHosts: []WebHost{
					{Host: "git.corp.local", Kind: "gitlab"},
					{Host: "code.example.org", Kind: "gitea"},
				},
				FormatOnSave: true,
				Formatters:   map[string]string{"Go": "gofmt", "Python": "ruff format -"},
				LintOnSave:   true,
				Linters:      map[string]string{"Go": "go vet", "Python": "ruff check -"},
				LangServers: map[string]LangServer{
					"zls":   {On: true, Cmd: "zls --stdio", Exts: []string{".zig"}, LangID: "zig"},
					"gopls": {On: true, Cmd: "gopls"},
					"empty": {},
				},
				LSPIdle: 30,
				Lang:    "en",
			},
		},
		Added:  []string{"/extra/repo1", "/extra/repo2"},
		Hidden: []string{"/ws/hidden1"},
		Panels: Panels{
			Sidebar:           true,
			RightBar:          true,
			BottomBar:         true,
			SidebarMode:       ModeGit,
			SidebarW:          280.5,
			RightW:            360.25,
			BottomH:           240,
			TermW:             420.75,
			Unified:           true,
			FullDiff:          true,
			DiffTrim:          true,
			HistAll:           true,
			HistBranches:      true,
			HistNoGraph:       true,
			OpenEditorsFolded: true,
		},
		Sessions: map[string]*Session{
			"/ws/beta": nil,
			"/ws/alpha.code-workspace": {
				Added:  []string{"/extra/a"},
				Hidden: []string{"/extra/h"},
				Tabs: []Tab{
					{
						Path:    "/repo/a/main.go",
						Kind:    TabVersion,
						Repo:    "/repo/a",
						Change:  &TabChange{Kind: "commit", Path: "main.go", Orig: "old.go", Code: "R", Sub: "submod", Commit: "abc123", Parent: "def456", Range: true},
						Pinned:  true,
						Preview: true,
						Line:    42,
						Col:     8,
						Top:     15,
						Enc:     "utf-8",
						Lang:    "Go",
						Indent:  "tab",
						TermNum: 3,
						Hex:     true,
						Copy:    2,
					},
					{Path: "/repo/a/README.md"},
				},
				Active: 1,
				Repo:   "/repo/a",
				Open:   []string{"/repo/a", "/repo/b"},
				Dirs: map[string][]string{
					"/repo/b": {"src", "src/sub"},
					"/repo/a": {},
					"/repo/c": nil,
				},
				Git: map[string]string{
					"/repo/b": "open",
					"/repo/a": "closed",
				},
				Groups: map[string][]string{
					"/repo/a": {"stash", "untracked"},
					"/repo/b": {"staged"},
				},
				Terms: map[string]*Terms{
					"/repo/z": nil,
					"/repo/empty": {
						Tabs: []TermTab{},
					},
					"/repo/nil": {
						Tabs: nil,
					},
					"/repo/a": {
						Tabs: []TermTab{
							{
								Name:     "build",
								Dir:      "/repo/a/cmd",
								Sids:     []string{"sid-1", "sid-2"},
								InEditor: true,
								Num:      4,
								Split: &TermSplit{
									Row:   true,
									Ratio: 0.4,
									A: &TermSplit{
										Row:   false,
										Ratio: 0.6,
										A:     &TermSplit{Dir: "/repo/a", Sid: "sid-1", Hist: "1.vt", Profile: "fish"},
										B:     &TermSplit{Dir: "/repo/a/sub", Sid: "sid-2", Hist: "2.vt", Profile: "sh"},
									},
									B: &TermSplit{Dir: "/repo/b", Sid: "sid-3", Hist: "3.vt", Profile: "fish"},
								},
							},
						},
						Active: 1,
					},
				},
				WtOpen: []string{"/repo/a"},
				Layout: &Layout{
					Row:   true,
					Ratio: 0.55,
					A:     &Layout{Tabs: []int{0}, Sel: 0, Focus: false},
					B: &Layout{
						Row:   false,
						Ratio: 0.35,
						A:     &Layout{Tabs: []int{1, 2}, Sel: 1, Focus: true},
						B:     &Layout{Tabs: []int{3}},
					},
				},
				Panels: &Panels{
					Sidebar:           true,
					RightBar:          false,
					BottomBar:         true,
					SidebarMode:       ModeSearch,
					SidebarW:          310,
					RightW:            340,
					BottomH:           210,
					TermW:             400,
					Unified:           true,
					FullDiff:          true,
					DiffTrim:          true,
					HistAll:           true,
					HistBranches:      true,
					HistNoGraph:       true,
					OpenEditorsFolded: true,
				},
			},
		},
		Windows: []string{"/ws/alpha.code-workspace", "", "/ws/beta"},
	}
}

// assertAllStructFieldsPopulated 用反射核对样例覆盖了 State 可达的每一个结构体字段，避免新增字段漏掉编码器。
func assertAllStructFieldsPopulated(t *testing.T, st State) {
	t.Helper()
	covered := map[reflect.Type]map[string]bool{}
	var mark func(v reflect.Value)
	mark = func(v reflect.Value) {
		if !v.IsValid() {
			return
		}
		switch v.Kind() {
		case reflect.Pointer:
			if !v.IsNil() {
				mark(v.Elem())
			}
		case reflect.Slice:
			for i := range v.Len() {
				mark(v.Index(i))
			}
		case reflect.Map:
			iter := v.MapRange()
			for iter.Next() {
				mark(iter.Value())
			}
		case reflect.Struct:
			typ := v.Type()
			m := covered[typ]
			if m == nil {
				m = map[string]bool{}
				covered[typ] = m
			}
			for i := range typ.NumField() {
				f := typ.Field(i)
				fv := v.Field(i)
				if !fv.IsZero() {
					m[f.Name] = true
				}
				mark(fv)
			}
		}
	}
	mark(reflect.ValueOf(st))
	for typ, m := range covered {
		for i := range typ.NumField() {
			f := typ.Field(i)
			if !m[f.Name] {
				t.Errorf("样例未覆盖非零字段 %s.%s", typ.Name(), f.Name)
			}
		}
	}
}

func TestEncodeMatchesStdlib(t *testing.T) {
	full := fullPopulatedState()
	assertAllStructFieldsPopulated(t, full)

	// 覆盖各种控制字符、HTML 字符、Unicode、U+2028/U+2029、DEL(0x7f) 与非法 UTF-8 字节
	tricky := "plain \"quote\" \\slash\\ <html> & > \b\f\n\r\t\x00\x01\x1f\x7f 中文 🚀 \u2028\u2029 \xff\xfe\x80"
	special := Default()
	special.AppVersion = tricky
	special.CloneDir = "\b\f\n\r\t\"\\<>&\x07\x1b"
	special.Settings.Formatters = map[string]string{
		tricky:     tricky,
		"a<b&c>d":  "x\u2028y\u2029z",
		"bad\xffk": "bad\x80v",
		"single":   "ok",
	}
	special.Sessions = map[string]*Session{
		tricky: {
			Active: -1,
			Repo:   tricky,
			Git:    map[string]string{tricky: "open"},
			Layout: &Layout{Ratio: 1e-7, A: &Layout{Ratio: 1e21}, B: &Layout{Ratio: 1e-6}},
			Panels: &Panels{SidebarW: 1e-9, RightW: 1e20, BottomH: math.SmallestNonzeroFloat32, TermW: math.MaxFloat32},
		},
	}

	negZero := Default()
	negZero.SidebarW = float32(math.Copysign(0, -1))
	negZero.Settings.EditorSize = float32(math.Copysign(0, -1))

	cases := []struct {
		name string
		st   State
	}{
		{"Default", Default()},
		{"ZeroNilShared", State{}},
		{"EmptyShared", State{Version: 3, Shared: &Shared{}}},
		{"SingleEntryMaps", State{
			Version: Version,
			Shared: &Shared{
				Settings: Settings{
					Formatters:  map[string]string{"Go": "gofmt"},
					LangServers: map[string]LangServer{"gopls": {On: true}},
				},
			},
			Sessions: map[string]*Session{
				"/ws/one": {
					Dirs:   map[string][]string{"/r": {"a"}},
					Git:    map[string]string{"/r": "open"},
					Groups: map[string][]string{"/r": {"stash"}},
					Terms:  map[string]*Terms{"/r": {Tabs: []TermTab{{Name: "t"}}}},
				},
			},
		}},
		{"FullPopulated", full},
		{"SpecialAndUnicode", special},
		{"NegativeZeroFloats", negZero},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := encodeState(tc.st)
			if err != nil {
				t.Fatalf("encodeState 错误：%v", err)
			}
			want, err := marshalStdlib(tc.st)
			if err != nil {
				t.Fatalf("stdlib MarshalIndent 错误：%v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("encodeState 与标准库输出不一致：\n--- got ---\n%s\n--- want ---\n%s", got, want)
			}
		})
	}
}

func TestEncodeBadFloats(t *testing.T) {
	nan := float32(math.NaN())
	pinf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))

	for _, fv := range []struct {
		label string
		v     float32
	}{
		{"NaN", nan},
		{"+Inf", pinf},
		{"-Inf", ninf},
	} {
		cases := []struct {
			name string
			st   State
		}{
			{"SidebarW", func() State { s := Default(); s.SidebarW = fv.v; return s }()},
			{"RightW", func() State { s := Default(); s.RightW = fv.v; return s }()},
			{"BottomH", func() State { s := Default(); s.BottomH = fv.v; return s }()},
			{"TermW", func() State { s := Default(); s.TermW = fv.v; return s }()},
			{"EditorSize", func() State { s := Default(); s.Settings.EditorSize = fv.v; return s }()},
			{"TermSize", func() State { s := Default(); s.Settings.TermSize = fv.v; return s }()},
			{"SessionPanels", func() State {
				s := Default()
				s.Sessions = map[string]*Session{"/ws": {Panels: &Panels{SidebarW: fv.v}}}
				return s
			}()},
			{"LayoutRatio", func() State {
				s := Default()
				s.Sessions = map[string]*Session{"/ws": {Layout: &Layout{Ratio: fv.v}}}
				return s
			}()},
			{"TermSplitRatio", func() State {
				s := Default()
				s.Sessions = map[string]*Session{"/ws": {Terms: map[string]*Terms{"/r": {Tabs: []TermTab{{Split: &TermSplit{Ratio: fv.v}}}}}}}
				return s
			}()},
		}
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%s/%s", tc.name, fv.label), func(t *testing.T) {
				if _, err := encodeState(tc.st); err == nil {
					t.Errorf("encodeState(%s=%s) 应返回错误", tc.name, fv.label)
				}
				if _, err := marshalStdlib(tc.st); err == nil {
					t.Errorf("stdlib(%s=%s) 应返回错误", tc.name, fv.label)
				}
			})
		}
	}
}

func BenchmarkSaveEncode(b *testing.B) {
	st := fullPopulatedState()
	// 扩充成接近真实多工作区的规模（5 个工作区、多仓库标签与搜索/提交历史）。
	for i := range 4 {
		k := fmt.Sprintf("/ws/project-%d.code-workspace", i)
		st.Sessions[k] = st.Sessions["/ws/alpha.code-workspace"]
	}
	b.Run("EncodeState", func(b *testing.B) {
		b.ReportAllocs()
		var n int
		for b.Loop() {
			data, err := encodeState(st)
			if err != nil {
				b.Fatal(err)
			}
			n += len(data)
		}
		_ = n
	})
	b.Run("StdlibMarshalIndent", func(b *testing.B) {
		b.ReportAllocs()
		var n int
		for b.Loop() {
			data, err := marshalStdlib(st)
			if err != nil {
				b.Fatal(err)
			}
			n += len(data)
		}
		_ = n
	})
}
