package lsp

import (
	"encoding/json"
	"testing"
)

func TestGlob(t *testing.T) {
	cases := []struct {
		pat  string
		yes  []string
		no   []string
		fail bool
	}{
		{pat: "**/*.{mod,work}", yes: []string{"go.mod", "a/go.work", "a/b/c/x.mod"}, no: []string{"go.sum", "a/go.mod.bak", "mod"}},
		{pat: "**/*.{go,mod,sum,work}", yes: []string{"main.go", "a/b/x_test.go", "go.sum"}, no: []string{"main.gox", "a/b/README.md"}},
		{pat: "/abs/**/*.go", yes: []string{"/abs/x.go", "/abs/a/b/x.go"}, no: []string{"/other/x.go", "abs/x.go"}},
		{pat: "*.go", yes: []string{"x.go"}, no: []string{"a/x.go"}},
		{pat: "src/**", yes: []string{"src/a", "src/a/b.ts"}, no: []string{"lib/a"}},
		{pat: "**", yes: []string{"a", "a/b/c"}},
		{pat: "a/**/b", yes: []string{"a/b", "a/x/b", "a/x/y/b"}, no: []string{"a/xb"}},
		{pat: "?.ts", yes: []string{"a.ts"}, no: []string{"ab.ts", "/.ts"}},
		{pat: "[!a]*.js", yes: []string{"b.js", "zz.js"}, no: []string{"a.js", "/x.js"}},
		{pat: "[a-c].txt", yes: []string{"b.txt"}, no: []string{"d.txt"}},
		{pat: "**/{src,lib/{x,y}}/*.ts", yes: []string{"src/a.ts", "p/lib/x/a.ts", "lib/y/b.ts"}, no: []string{"lib/z/a.ts", "lib/a.ts"}},
		{pat: "a+b(1).go", yes: []string{"a+b(1).go"}, no: []string{"aab1.go"}},
		{pat: `[]\[^]x`, yes: []string{"]x", `\x`, "[x", "^x"}, no: []string{"ax", "x"}}, // 开头的 ] 是字符；\ 在里面不转义
		{pat: "[abc", yes: []string{"[abc"}},
		// 文件名里可以有换行和任何别的字节：* 、? 、** 都要认
		{pat: "**/*.go", yes: []string{"a\nb/x.go", "a/b\r\nc.go", "中文/a b.go", "a\xff/x.go"}},
		{pat: "src/**", yes: []string{"src/a\nb"}},
		{pat: "?.ts", yes: []string{"\n.ts", "é.ts"}},
		{pat: "a.b$^|.go", yes: []string{"a.b$^|.go"}, no: []string{"axb$^|.go"}},
		{pat: "\\*\\é.go", yes: []string{"*é.go"}, no: []string{"aé.go"}},
		{pat: "[é-ü].txt", yes: []string{"ö.txt"}, no: []string{"o.txt"}},
		{pat: "a[\n]b", yes: []string{"a\nb"}},
		{pat: "a\nb/**", yes: []string{"a\nb/c"}},
		{pat: "**/node_modules/**", yes: []string{"node_modules/x", "a/node_modules/b/c.js"}, no: []string{"a/node_modulesx/b"}},
	}
	for _, c := range cases {
		re, err := Glob(c.pat)
		if err != nil {
			t.Fatalf("%s：%v", c.pat, err)
		}
		for _, s := range c.yes {
			if !re.MatchString(s) {
				t.Errorf("%s 应该匹配 %s（%s）", c.pat, s, re)
			}
		}
		for _, s := range c.no {
			if re.MatchString(s) {
				t.Errorf("%s 不该匹配 %s（%s）", c.pat, s, re)
			}
		}
	}
}

func TestParseWatchers(t *testing.T) {
	// gopls 0.21 声明了 relativePatternSupport 时的注册
	opts := json.RawMessage(`{"watchers":[{"globPattern":"**/*.{mod,work}","kind":7},
		{"globPattern":{"baseUri":"file:///ws/repo","pattern":"**/*.{go,mod,sum,work}"},"kind":7},
		{"globPattern":{"baseUri":{"uri":"file:///ws/other","name":"other"},"pattern":"*.ts"}},
		{"globPattern":"**/*.c","kind":4},
		{"globPattern":{"baseUri":"http://x/y","pattern":"*"}},
		{"globPattern":42}]}`)
	ws, bad := parseWatchers(opts)
	if len(ws) != 4 || len(bad) != 2 {
		t.Fatalf("%d 个，坏 %v", len(ws), bad)
	}
	if ws[1].base != "/ws/repo" || ws[2].base != "/ws/other" || ws[2].kind != 7 || ws[3].kind != 4 {
		t.Fatalf("%+v", ws)
	}
	cases := []struct {
		w    int
		path string
		root string
		t    FileChangeType
		want bool
	}{
		{0, "/ws/repo/go.mod", "/ws/repo", FileChanged, true},
		{0, "/ws/repo/sub/go.work", "", FileCreated, true}, // 绝对路径本身就能配上 **/
		{1, "/ws/repo/a/b.go", "/ws/repo", FileCreated, true},
		{1, "/ws/repo/a/b.go", "", FileDeleted, true}, // RelativePattern 不看 root
		{1, "/ws/repo2/a.go", "/ws/repo2", FileCreated, false},
		{1, "/ws/repo/a.txt", "/ws/repo", FileCreated, false},
		{2, "/ws/other/x.ts", "", FileChanged, true},
		{2, "/ws/other/sub/x.ts", "", FileChanged, false},
		{3, "/ws/repo/x.c", "/ws/repo", FileDeleted, true},
		{3, "/ws/repo/x.c", "/ws/repo", FileChanged, false}, // kind 4 只要删除
		{3, "/ws/repo/x.c", "/ws/repo", FileCreated, false},
	}
	for _, c := range cases {
		if got := ws[c.w].matches(c.path, c.root, c.t); got != c.want {
			t.Errorf("%s 对 %s（%d）= %v", ws[c.w].pattern, c.path, c.t, got)
		}
	}
	// 只按相对 root 才配得上的字符串 glob
	w, _ := parseWatchers(json.RawMessage(`{"watchers":[{"globPattern":"src/*.ts"}]}`))
	if !w[0].matches("/ws/repo/src/a.ts", "/ws/repo", FileChanged) || w[0].matches("/ws/repo/lib/a.ts", "/ws/repo", FileChanged) {
		t.Fatal("相对 root 的 glob")
	}
	if ws, bad := parseWatchers(json.RawMessage(`null`)); ws != nil || bad != nil {
		t.Fatal(ws, bad)
	}
	if _, bad := parseWatchers(json.RawMessage(`[1]`)); len(bad) != 1 {
		t.Fatal(bad)
	}
}
