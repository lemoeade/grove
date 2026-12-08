package workspace

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestNaNInfClampedAndRefusesToWipeState：NaN / Inf 不能绕过 Clamp；即使未经 Clamp 直接传给 SaveState / Store.Save，
// 编码失败也必须返回错误并保留磁盘上原有的 state.json，绝不覆写成 "\n"。
func TestNaNInfClampedAndRefusesToWipeState(t *testing.T) {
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

	// Clamp 必须清除所有 NaN / Inf 字段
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

// TestLoadStateNullAndNonObjectQuarantined：内容是 "null"、数组、数字或空白的 state.json 必须当损坏文件隔离，
// 不能静默重置成默认值。
func TestLoadStateNullAndNonObjectQuarantined(t *testing.T) {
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

// TestClampRemapsActiveAndLayoutIndices：移除非法 Tab 时，Active 与 Layout 叶子节点的下标按新表重映射，不会错位。
func TestClampRemapsActiveAndLayoutIndices(t *testing.T) {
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

// TestReadSettingsFileTreeStatusColorsMigration：ReadSettingsFile 与 LoadState 一样迁移老键 treeStatusColors。
func TestReadSettingsFileTreeStatusColorsMigration(t *testing.T) {
	s, ignored, err := ReadSettingsFile([]byte(`{"settings":{"treeStatusColors":false,"theme":"dark"}}`))
	if err != nil || !s.TreeNoStatusColors || s.Theme != "dark" || len(ignored) != 0 {
		t.Fatalf("false 迁移失败：%+v ignored=%v err=%v", s, ignored, err)
	}
	s, ignored, err = ReadSettingsFile([]byte(`{"settings":{"treeStatusColors":true}}`))
	if err != nil || s.TreeNoStatusColors || len(ignored) != 0 {
		t.Fatalf("true 迁移失败：%+v ignored=%v err=%v", s, ignored, err)
	}
	s, ignored, err = ReadSettingsFile([]byte(`{"settings":{"treeStatusColors":false,"treeNoStatusColors":false}}`))
	if err != nil || s.TreeNoStatusColors || len(ignored) != 0 {
		t.Fatalf("已有新键时不应被老键覆盖：%+v ignored=%v err=%v", s, ignored, err)
	}
	s, ignored, err = ReadSettingsFile([]byte(`{"settings":{"inlineBlame":true}}`)) // 行内 blame 的老键一样
	if err != nil || s.NoInlineBlame || len(ignored) != 0 {
		t.Fatalf("inlineBlame 迁移失败：%+v ignored=%v err=%v", s, ignored, err)
	}
	_, ignored, err = ReadSettingsFile([]byte(`{"settings":{"treeStatusColors":"nope"}}`))
	if err != nil || !slices.Equal(ignored, []string{"treeStatusColors"}) {
		t.Fatalf("非法类型应记入 ignored：%v %v", ignored, err)
	}
}

// TestSettingsEditClamping：SetLang / SetHistoryDays / SetScrollback / SetWebHostKind 各自整理非法输入。
func TestSettingsEditClamping(t *testing.T) {
	var s Settings
	s.SetLang("zh")
	if s.Lang != "zh" {
		t.Fatalf("SetLang(zh) = %q", s.Lang)
	}
	s.SetLang("fr")
	if s.Lang != "" {
		t.Fatalf("SetLang(fr) = %q，要空", s.Lang)
	}

	s.SetHistoryDays(90)
	if s.HistoryDays != 90 {
		t.Fatalf("SetHistoryDays(90) = %d", s.HistoryDays)
	}
	s.SetHistoryDays(DefaultHistoryDays)
	if s.HistoryDays != 0 {
		t.Fatalf("SetHistoryDays(default) = %d，要 0", s.HistoryDays)
	}
	s.SetHistoryDays(13)
	if s.HistoryDays != 0 {
		t.Fatalf("SetHistoryDays(13) = %d，要 0", s.HistoryDays)
	}

	s.SetScrollback(200)
	if s.Scrollback != 200 {
		t.Fatalf("SetScrollback(200) = %d", s.Scrollback)
	}
	s.SetScrollback(-1)
	if s.Scrollback != 0 {
		t.Fatalf("SetScrollback(-1) = %d，要 0", s.Scrollback)
	}
	s.SetScrollback(5000)
	if s.Scrollback != 0 {
		t.Fatalf("SetScrollback(5000) = %d，要 0", s.Scrollback)
	}

	s.AddWebHost("git.internal", "gitlab")
	s.SetWebHostKind(0, "unknown")
	if s.WebHosts[0].Kind != "gitlab" {
		t.Fatalf("非法 kind 不应覆盖：%q", s.WebHosts[0].Kind)
	}
	s.SetWebHostKind(0, "gitea")
	if s.WebHosts[0].Kind != "gitea" {
		t.Fatalf("合法 kind 未生效：%q", s.WebHosts[0].Kind)
	}
}

// TestProfileSigMatchesProfiles：ProfileSig 产出与遍历 Profiles() 写名字完全一致。
func TestProfileSigMatchesProfiles(t *testing.T) {
	s := Settings{
		TermProfiles: []TermProfile{
			{Name: "  fish ", Shell: "/opt/homebrew/bin/fish", Args: []string{"-l"}, Env: []string{"A=1"}},
			{Name: "", Shell: "/bin/sh"},          // 名字空：跳过
			{Name: "noshell", Shell: "   "},       // 命令空：跳过
			{Name: "fish", Shell: "/bin/sh"},      // 重名：跳过
			{Name: "bad\nname", Shell: "/bin/sh"}, // 换行：跳过
			{Name: "bash", Shell: "/bin/bash", Args: []string{"-i"}},
		},
	}
	var want strings.Builder
	for _, p := range s.Profiles() {
		want.WriteString(p.Name)
		want.WriteByte(';')
	}
	var got strings.Builder
	s.ProfileSig(&got)
	if got.String() != want.String() || got.String() != "fish;bash;" {
		t.Fatalf("ProfileSig = %q, want %q", got.String(), want.String())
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
