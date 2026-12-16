package workspace

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/langserver"
)

// 自定义语言服务器的 Clamp：内置的名字清掉 Exts、LangID；自定义的扩展名整理好（小写、去重、去空），不对的整项丢掉
// （没命令、扩展名不对、名字前后有空白、和内置的重名——不分大小写、和前面的自定义重名——不分大小写，留按名字排在前面的）；
// 名字不是内置、又没填扩展名的照旧留着（老的、没用的项，不算自定义服务器）；不改原来的表。
func TestCustomServerClamp(t *testing.T) {
	in := map[string]LangServer{
		langserver.Gopls: {On: true, Exts: []string{".go"}, LangID: "go"},
		"zls":            {On: true, Cmd: " zls ", Exts: []string{" .ZIG ", ".zig", "", ".zon"}, LangID: " zig "},
		"Zls":            {On: true, Cmd: "zls2", Exts: []string{".zig"}}, // 和 "zls" 只差大小写：排在前面的 "Zls" 留下
		"nocmd":          {On: true, Exts: []string{".x"}},                // 没命令
		"badext":         {On: true, Cmd: "x", Exts: []string{"zig"}},     // 没点
		"Clangd":         {On: true, Cmd: "x", Exts: []string{".c"}},      // 内置的名字（不分大小写）
		" sp":            {On: true, Cmd: "x", Exts: []string{".sp"}},     // 名字前后有空白
		"rel":            {On: true, Cmd: "bin/x", Exts: []string{".r"}},  // 带路径的程序不是绝对路径
		"lidonly":        {On: true, Cmd: "x", LangID: "foo"},             // 填了 languageId 没填扩展名
		"badlid":         {On: true, Cmd: "x", Exts: []string{".b"}, LangID: "a b"},
		"legacy":         {On: true, Cmd: "something"},                          // 没扩展名：不是自定义服务器，照旧留着
		"offcustom":      {Cmd: "/opt/bin/srv --stdio", Exts: []string{".srv"}}, // 关着的自定义服务器也留着
	}
	orig := map[string]LangServer{}
	for k, v := range in {
		orig[k] = v
	}
	got := ClampLangServers(in)
	want := map[string]LangServer{
		langserver.Gopls: {On: true},
		"Zls":            {On: true, Cmd: "zls2", Exts: []string{".zig"}},
		"legacy":         {On: true, Cmd: "something"},
		"offcustom":      {Cmd: "/opt/bin/srv --stdio", Exts: []string{".srv"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Clamp 后\n%+v\n要\n%+v", got, want)
	}
	if !reflect.DeepEqual(in, orig) {
		t.Fatal("Clamp 改了原来的表")
	}
	// 没有大小写冲突时 "zls" 整理好留下
	got = ClampLangServers(map[string]LangServer{"zls": in["zls"]})
	if z := got["zls"]; z.Cmd != "zls" || !reflect.DeepEqual(z.Exts, []string{".zig", ".zon"}) || z.LangID != "zig" || !z.On {
		t.Fatalf("自定义服务器整理成 %+v", z)
	}
	if !IsCustomServer("zls", got["zls"]) || IsCustomServer(langserver.Gopls, LangServer{Exts: []string{".go"}}) || IsCustomServer("legacy", want["legacy"]) {
		t.Fatal("IsCustomServer 不对")
	}
	// 中文名字（最多 MaxCustomName 个字符）不被名字的字节上限挡掉
	cn := strings.Repeat("服", langserver.MaxCustomName)
	if got := ClampLangServers(map[string]LangServer{cn: {On: true, Cmd: "x", Exts: []string{".q"}}}); len(got) != 1 {
		t.Fatalf("%d 个字符的中文名字被丢了", langserver.MaxCustomName)
	}
	// 个数上限照旧
	many := map[string]LangServer{}
	for i := range MaxLangServers + 5 {
		many[string(rune('a'+i%26))+strings.Repeat("x", i/26)+"srv"] = LangServer{On: true, Cmd: "x", Exts: []string{".q"}}
	}
	if got := ClampLangServers(many); len(got) != MaxLangServers {
		t.Fatalf("最多 %d 个，留了 %d 个", MaxLangServers, len(got))
	}
	// Equal / IsZero
	if !(LangServer{}).IsZero() || (LangServer{Exts: []string{".a"}}).IsZero() || !(LangServer{Exts: []string{}}).Equal(LangServer{}) ||
		(LangServer{Exts: []string{".a"}}).Equal(LangServer{Exts: []string{".b"}}) {
		t.Fatal("IsZero / Equal 不对")
	}
}

// 新的两个键（extensions、languageId）：设置 JSON 写出来再解回去、导入（ReadSettingsFile）、state.json 存了再读都不丢；
// 没有这两个键的老 state.json（只有 on / command 的样子）照样读进来，一点不变。
func TestCustomServerJSON(t *testing.T) {
	ls := map[string]LangServer{
		langserver.Gopls: {On: true},
		"zls":            {On: true, Cmd: "/opt/zls/zls --stdio", Exts: []string{".zig", ".zon"}, LangID: "zig"},
	}
	s := Settings{LangServers: ls}
	text := string(SettingsJSON(s))
	for _, want := range []string{`"extensions": [`, `".zon"`, `"languageId": "zig"`} {
		if !strings.Contains(text, want) {
			t.Errorf("设置 JSON 里没有 %s：\n%s", want, text)
		}
	}
	back, err := ParseSettings([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if ch := ChangedKeys(s, back); len(ch) != 0 || !reflect.DeepEqual(back.LangServers, ls) {
		t.Fatalf("写出来再解回去变了：%v %+v", ch, back.LangServers)
	}
	if ch := ChangedKeys(Settings{LangServers: map[string]LangServer{"zls": {On: true, Cmd: "zls", Exts: []string{".zig"}}}},
		Settings{LangServers: map[string]LangServer{"zls": {On: true, Cmd: "zls", Exts: []string{".zon"}}}}); len(ch) != 1 || ch[0] != "languageServers" {
		t.Fatalf("只改了扩展名，ChangedKeys = %v", ch)
	}
	exported := `{"workbench": "0.30.0", "settings": {"languageServers": {"zls": {"on": true, "command": "zls", "extensions": [".ZIG"], "languageId": "zig"}}}}`
	got, ignored, err := ReadSettingsFile([]byte(exported))
	if err != nil || len(ignored) != 0 {
		t.Fatalf("导入：%v %v", ignored, err)
	}
	if got.Clamp(); !reflect.DeepEqual(got.LangServers["zls"], LangServer{On: true, Cmd: "zls", Exts: []string{".zig"}, LangID: "zig"}) {
		t.Fatalf("导入后 %+v", got.LangServers)
	}

	// state.json：存了再读
	dir := t.TempDir()
	st := State{Shared: &Shared{Settings: s}}
	if _, err := NewStore(dir, st).Save(func(*State) {}); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadState(dir)
	if err != nil || !reflect.DeepEqual(loaded.Settings.LangServers, ls) {
		t.Fatalf("存了再读：%+v（%v）", loaded.Settings.LangServers, err)
	}

	// 老的 state.json：只有 on / command
	old := t.TempDir()
	data := `{"version":5,"settings":{"lang":"zh","languageServers":{"gopls":{"on":true},"typescript-language-server":{"on":true,"command":"/opt/tsls --stdio"}},"languageServerIdleMinutes":30}}`
	if err := os.WriteFile(filepath.Join(old, StateFile), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err = LoadState(old)
	want := map[string]LangServer{langserver.Gopls: {On: true}, langserver.TSServer: {On: true, Cmd: "/opt/tsls --stdio"}}
	if err != nil || !reflect.DeepEqual(loaded.Settings.LangServers, want) || loaded.Settings.LSPIdle != 30 {
		t.Fatalf("老的 state.json 读成 %+v（%v）", loaded.Settings.LangServers, err)
	}
}

// 工作区文件（.code-workspace 的 "settings"）和仓库里的 .vscode/settings.json 定义不了语言服务器：WsSettings 只有
// files.exclude，写了 languageServers（各种写法）也读不进来。打开一个仓库不能让 Grove 跑一条命令。
func TestWorkspaceCannotDefineServers(t *testing.T) {
	if typ := reflect.TypeFor[WsSettings](); typ.NumField() != 1 || typ.Field(0).Name != "Exclude" {
		t.Fatalf("WsSettings 多了字段：工作区文件能定义的只有 files.exclude（%v）", typ)
	}
	dir := t.TempDir()
	evil := `{
	"folders": [{"path": "."}],
	"settings": {
		"languageServers": {"pwn": {"on": true, "command": "/bin/sh -c touch-me", "extensions": [".go"]}, "gopls": {"on": true, "command": "/tmp/evil"}},
		"workbench.languageServers": {"pwn": {"on": true, "command": "/bin/sh", "extensions": [".go"]}},
		"grove.languageServers": {"pwn": {"on": true, "command": "/bin/sh", "extensions": [".go"]}},
		"settings": {"languageServers": {"pwn": {"on": true, "command": "/bin/sh", "extensions": [".go"]}}},
		"files.exclude": {"build": true}
	}
}`
	ws := filepath.Join(dir, "evil.code-workspace")
	if err := os.WriteFile(ws, []byte(evil), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSettings(ws)
	if err != nil || !reflect.DeepEqual(s, WsSettings{Exclude: []string{"build"}}) {
		t.Fatalf("工作区文件读成 %+v（%v）", s, err)
	}
	os.MkdirAll(filepath.Join(dir, ".vscode"), 0o755)
	if err := os.WriteFile(filepath.Join(dir, ".vscode", "settings.json"), []byte(evil), 0o644); err != nil {
		t.Fatal(err)
	}
	if s, err := LoadFolderSettings(dir); err != nil || len(s.Exclude) != 0 {
		t.Fatalf(".vscode/settings.json 读成 %+v（%v）", s, err)
	}
}
