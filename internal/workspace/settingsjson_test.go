package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/i18n"
)

// 设置的 JSON：全部键都写（零值也写、照结构体的顺序），写出来再解回去一样；严格地解时报的错带行列；
// 导入宽松地读（有 "settings" 取它、整份 state.json 也行，不认识的键和类型不对的跳过）；ChangedKeys 照结构体的顺序。
func TestSettingsJSON(t *testing.T) {
	keys := SettingsKeys()
	if n := reflect.TypeFor[Settings]().NumField(); len(keys) != n || keys[0] != "theme" || !slices.Contains(keys, "zoom") {
		t.Fatalf("SettingsKeys %d 个（结构体 %d 个字段）：%v", len(keys), n, keys)
	}
	empty := string(SettingsJSON(Settings{}))
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(empty), &top); err != nil || len(top) != len(keys) {
		t.Fatalf("零值的 JSON 不全：%v %d 个键\n%s", err, len(top), empty)
	}
	for _, want := range []string{"{\n  \"theme\": \"\",\n", "\n  \"editorSize\": 0,\n", "\n  \"termProfiles\": [],\n", "\n  \"formatters\": {}", "\n  \"languageServers\": {},\n", "\n  \"languageServerIdleMinutes\": 0,\n"} {
		if !strings.Contains(empty, want) {
			t.Errorf("零值的 JSON 里没有 %q", want)
		}
	}
	if !strings.HasSuffix(empty, "}\n") || strings.Index(empty, `"theme"`) > strings.Index(empty, `"editorFont"`) {
		t.Error("零值的 JSON 末尾没换行，或键没照结构体的顺序")
	}

	s := Settings{Theme: "dark", Zoom: 125, EditorSize: 15, Wrap: "all", Shell: "/bin/sh", TermSize: 13.5,
		TermProfiles: []TermProfile{{Name: "login", Shell: "/bin/sh", Args: []string{"-l"}}},
		WebHosts:     []WebHost{{Host: "git.example.com", Kind: "gitlab"}},
		Formatters:   map[string]string{"Go": "gofmt", "Markdown": "-", "TypeScript": "lsp"},
		LangServers:  map[string]LangServer{"gopls": {On: true}, "typescript-language-server": {Cmd: "/opt/bin/tsls --stdio"}}, LSPIdle: 20}
	back, err := ParseSettings(SettingsJSON(s))
	if err != nil {
		t.Fatal(err)
	}
	if ch := ChangedKeys(s, back); len(ch) != 0 {
		t.Fatalf("写出来再解回去变了：%v", ch)
	}
	if ch := ChangedKeys(Settings{}, s); !slices.Equal(ch, []string{"theme", "zoom", "editorSize", "wrap", "shell", "termSize", "termProfiles", "webHosts", "formatters", "languageServers", "languageServerIdleMinutes"}) {
		t.Fatalf("ChangedKeys = %v", ch)
	}
	if ch := ChangedKeys(Settings{Formatters: map[string]string{}}, Settings{}); len(ch) != 0 {
		t.Fatalf("空的表和没有该算一样：%v", ch)
	}

	// 严格地解：不认识的键、类型不对、不是对象、对象后面还有东西、语法错，都带行列（列按字算）
	for _, c := range []struct {
		in        string
		kind, key string
		line, col int
	}{
		{"{\n  \"theme\": \"dark\",\n  \"colour\": 1\n}\n", "unknown", "colour", 3, 3},
		{"{\n  \"editorSize\": \"大\"\n}", "type", "editorSize", 2, 17},
		{"{\"shell\": \"/bin/sh\", \"editorFont\": \"a:b\", \"trimTrailing\": \"是:否\"}", "type", "trimTrailing", 1, 59},
		{"{\"termProfiles\": [{\"name\": \"x\", \"shel\": \"/bin/sh\"}]}", "unknown", "shel", 1, 33},
		{"[1, 2]", "notObject", "", 1, 1},
		{"\n  42", "notObject", "", 2, 3},
		{"{\"theme\": \"dark\"} {}", "trailing", "", 1, 19},
		{"{\n  \"theme\": \"dark\",\n}", "syntax", "", 3, 1},
		{"{\"theme\": \"dark\"", "syntax", "", 1, 17},
	} {
		_, err := ParseSettings([]byte(c.in))
		var e *SettingsError
		if !errors.As(err, &e) || e.Kind != c.kind || e.Key != c.key || e.Line != c.line || e.Col != c.col {
			t.Errorf("ParseSettings(%q) = %#v，要 %s %q 第 %d 行第 %d 列", c.in, err, c.kind, c.key, c.line, c.col)
		}
	}
	_, err = ParseSettings([]byte(`{"editorSize": "大"}`))
	if e := (*SettingsError)(nil); !errors.As(err, &e) || e.Want != "number" || e.Got != "string" {
		t.Errorf("类型不对的 Want / Got：%#v", err)
	}

	// 宽松地读：导出的文件取 "settings"；整份 state.json 也是；不认识的、类型不对的跳过，照文件里的顺序记下
	exported := `{"workbench": "0.18.2", "exported": "2026-11-01T10:00:00+08:00", "settings": {"theme": "light", "colour": 1, "editorSize": "大", "zoom": 150}}`
	got, ignored, err := ReadSettingsFile([]byte(exported))
	if err != nil || got.Theme != "light" || got.Zoom != 150 || got.EditorSize != 0 || !slices.Equal(ignored, []string{"colour", "editorSize"}) {
		t.Fatalf("读导出的文件：%+v 忽略 %v（%v）", got, ignored, err)
	}
	// 老版本导出的 softWrap 开关：开着的成了 wrap "all"，不算忽略
	if got, ignored, err := ReadSettingsFile([]byte(`{"settings": {"softWrap": true, "zoom": 150}}`)); err != nil || got.Wrap != "all" || len(ignored) != 0 {
		t.Fatalf("老版本的 softWrap：%+v 忽略 %v（%v）", got, ignored, err)
	}
	state, _ := json.Marshal(State{Version: 3, Shared: &Shared{RecentWs: []string{"/x"}, Settings: Settings{PullMode: "rebase", TermDock: "right"}}})
	if got, ignored, err = ReadSettingsFile(state); err != nil || got.PullMode != "rebase" || got.TermDock != "right" || len(ignored) != 0 {
		t.Fatalf("读整份 state.json：%+v 忽略 %v（%v）", got, ignored, err)
	}
	if got, _, err = ReadSettingsFile([]byte("\ufeff{\"theme\": \"dark\"}")); err != nil || got.Theme != "dark" {
		t.Fatalf("开头有 BOM：%+v（%v）", got, err)
	}
	if got, ignored, err = ReadSettingsFile([]byte(`{"theme": "dark", "workbench": 1}`)); err != nil || got.Theme != "dark" || !slices.Equal(ignored, []string{"workbench"}) {
		t.Fatalf("没有 settings 键的对象：%+v 忽略 %v（%v）", got, ignored, err)
	}
	if _, _, err = ReadSettingsFile([]byte("不是 JSON")); err == nil {
		t.Fatal("不是 JSON 也读进来了")
	}
}

// ZoomSteps 从小到大、有 100；Clamp 把 100 和表外太大太小的换回 0（存的 0 是 100），表外但在范围里的（105）留着。
func TestZoomClamp(t *testing.T) {
	if !slices.IsSorted(ZoomSteps) || !slices.Contains(ZoomSteps, 100) || ZoomSteps[0] != 50 || ZoomSteps[len(ZoomSteps)-1] != 300 {
		t.Fatalf("ZoomSteps = %v", ZoomSteps)
	}
	for in, want := range map[int]int{0: 0, 100: 0, 49: 0, 301: 0, -5: 0, 50: 50, 105: 105, 300: 300} {
		s := Settings{Zoom: in}
		if s.Clamp(); s.Zoom != want {
			t.Errorf("Clamp(zoom %d) = %d，要 %d", in, s.Zoom, want)
		}
	}
	if s := (Settings{}); s.ZoomPercent() != 100 {
		t.Fatal("零值的缩放不是 100%")
	}
}

// 浮层不透明度：Clamp 把默认值（80）和 50–100 之外的换回 0（存的 0 是 DefaultFrost），范围里的留着。
func TestFrostClamp(t *testing.T) {
	for in, want := range map[int]int{0: 0, DefaultFrost: 0, 49: 0, 101: 0, -1: 0, 50: 50, 70: 70, 100: 100} {
		s := Settings{Frost: in}
		if s.Clamp(); s.Frost != want {
			t.Errorf("Clamp(frost %d) = %d，要 %d", in, s.Frost, want)
		}
	}
	if s := (Settings{}); s.FrostPercent() != DefaultFrost {
		t.Fatal("零值的浮层不透明度不是 DefaultFrost")
	}
}

// 语言服务器的设置：Clamp 丢掉空名字、什么都没设的项，命令太长或带换行的换回内置，最多 MaxLangServers 个，
// 空闲分钟数超出 0–MaxLSPIdle 的回到默认；不改原来的表（几个窗口共用）。
func TestLangServerClamp(t *testing.T) {
	long := strings.Repeat("x", MaxLangServerCmd+1)
	in := map[string]LangServer{"": {On: true}, "gopls": {On: true, Cmd: "  gopls -rpc.trace  "}, "empty": {}, "bad": {On: true, Cmd: "a\nb"}, "long": {On: true, Cmd: long}}
	s := Settings{LangServers: in, LSPIdle: 30}
	s.Clamp()
	want := map[string]LangServer{"gopls": {On: true, Cmd: "gopls -rpc.trace"}, "bad": {On: true}, "long": {On: true}}
	if !reflect.DeepEqual(s.LangServers, want) || s.LSPIdle != 30 {
		t.Fatalf("Clamp 后 %+v %d", s.LangServers, s.LSPIdle)
	}
	if len(in) != 5 || in["gopls"].Cmd != "  gopls -rpc.trace  " {
		t.Fatalf("Clamp 改了原来的表：%+v", in)
	}
	for in, want := range map[int]int{-1: 0, 0: 0, 1: 1, MaxLSPIdle: MaxLSPIdle, MaxLSPIdle + 1: 0} {
		s := Settings{LSPIdle: in}
		if s.Clamp(); s.LSPIdle != want {
			t.Errorf("Clamp(LSPIdle %d) = %d，要 %d", in, s.LSPIdle, want)
		}
	}
	many := map[string]LangServer{}
	for i := range MaxLangServers + 10 {
		many[fmt.Sprintf("s%03d", i)] = LangServer{On: true}
	}
	s = Settings{LangServers: many}
	if s.Clamp(); len(s.LangServers) != MaxLangServers {
		t.Fatalf("最多 %d 个，留了 %d 个", MaxLangServers, len(s.LangServers))
	}
	s = Settings{LangServers: map[string]LangServer{"x": {}}}
	if s.Clamp(); s.LangServers != nil {
		t.Fatalf("全是默认的表该是 nil：%+v", s.LangServers)
	}
}

// ClampedKeys：Clamp 会换回默认的手写值（主题不在表里、字号超出范围……）按结构体的顺序列出来；
// 写明的默认值（zoom 100、默认强调色）只是记成零值，不算；几张表里的项不看，也不改 raw 的表。
func TestClampedKeys(t *testing.T) {
	hosts := []WebHost{{Kind: "nope", Host: "x"}, {Kind: WebKinds[0], Host: "y"}}
	raw := Settings{Theme: "solarized", EditorSize: 99, Zoom: 100, Accent: DefaultAccent, Frost: DefaultFrost, Wrap: "all",
		WebHosts: hosts}
	if got := ClampedKeys(raw); !slices.Equal(got, []string{"theme", "editorSize"}) {
		t.Fatalf("ClampedKeys = %q", got)
	}
	if raw.Theme != "solarized" || raw.Zoom != 100 || len(raw.WebHosts) != 2 || hosts[0].Kind != "nope" || hosts[1].Host != "y" {
		t.Fatalf("改了 raw：%+v", raw)
	}
	if got := ClampedKeys(Settings{Zoom: 125, Theme: "dark"}); len(got) != 0 {
		t.Fatalf("没有读不懂的值：%q", got)
	}
}

// TestReadSettingsFileTreeStatusColorsMigration：ReadSettingsFile 迁移存正面的老键 treeStatusColors 和 inlineBlame。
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
	s, ignored, err = ReadSettingsFile([]byte(`{"settings":{"noBlameStatus":true}}`)) // 0.7.0 发布前的构建关掉状态栏 blame：现在就是默认
	if err != nil || s.BlameStatus || len(ignored) != 0 {
		t.Fatalf("noBlameStatus 该悄悄跳过：%+v ignored=%v err=%v", s, ignored, err)
	}
	_, ignored, err = ReadSettingsFile([]byte(`{"settings":{"treeStatusColors":"nope"}}`))
	if err != nil || !slices.Equal(ignored, []string{"treeStatusColors"}) {
		t.Fatalf("非法类型应记入 ignored：%v %v", ignored, err)
	}
}

// 改没改过、单项恢复（设置窗口那道短竖线、“恢复默认值”）：每一项换成不是默认的值都算改过，写明了默认值不算；恢复一项别的不动。
func TestSettingChanged(t *testing.T) {
	var zero Settings
	if got := CustomizedKeys(&zero); len(got) != 0 {
		t.Fatalf("什么都没改就有 %q", got)
	}
	all := Settings{TermProfiles: []TermProfile{{Name: "fish", Shell: "/bin/fish"}}, WebHosts: []WebHost{{Kind: WebKinds[0], Host: "git.example.com"}},
		LangServers: map[string]LangServer{"gopls": {On: true}}, LSPIdle: 10, Formatters: map[string]string{"Go": "goimports"}, Linters: map[string]string{"Go": "-"}}
	for _, d := range settingsSchema {
		key := d.SettingKey()
		same, other := zero, zero // 写明默认值；别的值
		switch d := d.(type) {
		case ChoiceSetting:
			def := d.Get(&zero)
			d.Set(&same, def)
			vs := slices.DeleteFunc(slices.Clone(d.Values), func(v string) bool { return v == def || v == "" })
			if key == "lang" { // 没选过是应用默认的（测试里是中文），选了中文不算改
				same.Lang, vs = i18n.DefaultLang(), []string{"en"}
			}
			v := "Menlo"
			if len(vs) > 0 {
				v = vs[0]
			}
			d.Set(&other, v)
			d.Set(&all, v)
		case ToggleSetting:
			d.Set(&same, d.Get(&zero))
			d.Set(&other, !d.Get(&zero))
			d.Set(&all, !d.Get(&zero))
		case NumberSetting:
			reflect.ValueOf(&same).Elem().Field(mustField(t, key)).Set(reflect.ValueOf(d.Default).Convert(reflect.TypeOf(same).Field(mustField(t, key)).Type))
			v := d.Min
			if v == d.Default {
				v = d.Max
			}
			d.Set(&other, v)
			d.Set(&all, v)
		case TextSetting:
			d.Set(&other, "x")
			d.Set(&all, "x")
		}
		if SettingChanged(&same, key) {
			t.Errorf("%s 写明了默认值不算改过", key)
		}
		if !SettingChanged(&other, key) || !slices.Equal(CustomizedKeys(&other), []string{key}) {
			t.Errorf("%s 改了：%q", key, CustomizedKeys(&other))
		}
	}
	keys := SettingsKeys()
	if got := CustomizedKeys(&all); !slices.Equal(got, keys) {
		t.Fatalf("全改了是 %q\n要 %q", got, keys)
	}
	for _, k := range keys {
		s := all
		ResetSetting(&s, k)
		want := slices.DeleteFunc(slices.Clone(keys), func(x string) bool { return x == k })
		if got := CustomizedKeys(&s); !slices.Equal(got, want) {
			t.Errorf("恢复 %s 以后：%q", k, got)
		}
		CopySettings(&s, &all, []string{k})
		if !reflect.DeepEqual(s, all) {
			t.Errorf("抄回 %s 以后：%+v", k, s)
		}
	}
	for _, s := range []Settings{{Formatters: map[string]string{}}, {WebHosts: []WebHost{}}} {
		if got := CustomizedKeys(&s); len(got) != 0 {
			t.Errorf("空表不算改过：%q", got)
		}
	}
	if s := all; SettingChanged(&s, "nope") {
		t.Error("不认识的键")
	}
}

func mustField(t *testing.T, key string) int {
	t.Helper()
	i, ok := fieldOf(key)
	if !ok {
		t.Fatalf("没有 %q", key)
	}
	return i
}
