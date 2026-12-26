package editorconfig

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGlob(t *testing.T) {
	for _, c := range []struct {
		pat string
		yes []string
		no  []string
	}{
		{"*", []string{"a", "a.go", "d/a.go", ".x"}, nil},
		{"*.go", []string{"a.go", "d/e/a.go"}, []string{"a.goo", "go", "a.go/x"}},
		{"*.{js,ts}", []string{"a.js", "d/a.ts"}, []string{"a.jsx", "a.{js,ts}"}},
		{"*.{js,{ts,mts}x}", []string{"a.js", "a.tsx", "a.mtsx"}, []string{"a.ts"}},
		{"{package.json,.travis.yml}", []string{"package.json", "d/.travis.yml"}, []string{"xpackage.json"}},
		{"Makefile", []string{"Makefile", "d/Makefile"}, []string{"Makefile.in", "aMakefile"}},
		{"/Makefile", []string{"Makefile"}, []string{"d/Makefile"}},
		{"lib/**.js", []string{"lib/a.js", "lib/d/a.js"}, []string{"a.js", "x/lib/a.js"}},
		{"lib/*.js", []string{"lib/a.js"}, []string{"lib/d/a.js"}},
		{"a/**/b", []string{"a/b", "a/x/b", "a/x/y/b"}, []string{"ab", "a/xb"}},
		{"file?.txt", []string{"file1.txt"}, []string{"file.txt", "file/.txt"}},
		{"[ab].txt", []string{"a.txt"}, []string{"c.txt"}},
		{"[!ab].txt", []string{"c.txt"}, []string{"a.txt"}},
		{"[a-c^].txt", []string{"b.txt", "^.txt"}, []string{"d.txt"}},
		{"[ab.txt", []string{"[ab.txt"}, []string{"a.txt"}},
		{"v{1..12}.md", []string{"v1.md", "v12.md"}, []string{"v0.md", "v13.md", "va.md"}},
		{"{v{-2..2},x}.md", []string{"v-1.md", "x.md"}, []string{"v3.md"}},
		{"{one}.txt", []string{"{one}.txt"}, []string{"one.txt"}},
		{"{a.txt", []string{"{a.txt"}, []string{"a.txt"}},
		{`\*.txt`, []string{"*.txt"}, []string{"a.txt"}},
		{"文档/*.{md,文}", []string{"文档/a.md", "文档/a.文"}, []string{"文档/a.txt"}},
		{"a+b(c).txt", []string{"a+b(c).txt"}, []string{"aab(c).txt"}},
		{"", nil, []string{"", "a"}},
	} {
		g := glob(c.pat)
		for _, s := range c.yes {
			if !g(s) {
				t.Errorf("[%s] 该匹配 %q", c.pat, s)
			}
		}
		for _, s := range c.no {
			if g(s) {
				t.Errorf("[%s] 不该匹配 %q", c.pat, s)
			}
		}
	}
}

func TestRules(t *testing.T) {
	top := t.TempDir()
	write := func(rel, s string) {
		t.Helper()
		p := filepath.Join(top, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(Name, "root = true\n[*]\nindent_style = tab\nend_of_line = crlf\n")
	write("p/"+Name, "\uFEFF; 注释\r\nROOT = True\r\nindent_size = 9\r\n\r\n[*]\r\nIndent_Style = Space\r\nindent_size=4 # 四格\r\nend_of_line = lf\r\n"+
		"trim_trailing_whitespace = true\r\ninsert_final_newline = true\r\n不认识的\r\n[*.md]\r\ntrim_trailing_whitespace = false\r\n"+
		"[Makefile]\r\nindent_style = tab\r\nindent_size = tab\r\ntab_width = 8\r\n[big]\r\nindent_size = 400\r\ntab_width = 0\r\nend_of_line = cr\r\n")
	write("p/web/"+Name, "root = false\n[*.js]\nindent_size = 2\n[*.min.js]\nindent_style = unset\nindent_size = unset\ninsert_final_newline = unset\n")
	base := Rules{Style: "space", Size: 4, Tab: 4, EOL: "\n", Trim: On, Newline: On}
	with := func(f func(*Rules)) Rules { r := base; f(&r); return r }
	r := &Reader{}
	for rel, want := range map[string]Rules{
		"p/a.go":          base,
		"p/d/e/新的.go":     base,
		"p/README.md":     with(func(r *Rules) { r.Trim = Off }),
		"p/Makefile":      with(func(r *Rules) { r.Style, r.Size, r.Tab = "tab", 8, 8 }),
		"p/big":           with(func(r *Rules) { r.Size, r.Tab, r.EOL = 0, 0, "" }),
		"p/web/a.js":      with(func(r *Rules) { r.Size, r.Tab = 2, 2 }),
		"p/web/a.min.js":  with(func(r *Rules) { r.Style, r.Size, r.Tab, r.Newline = "", 0, 0, Unset }),
		"p/web/README.md": with(func(r *Rules) { r.Trim = Off }),
		"外面.txt":          {Style: "tab", EOL: "\r\n"},
	} {
		if got := r.For(filepath.Join(top, rel)); got != want {
			t.Errorf("%s: %+v，要 %+v", rel, got, want)
		}
	}
	if !Unset.Or(true) || Unset.Or(false) || !On.Or(false) || Off.Or(true) {
		t.Error("Or 不对")
	}
}
