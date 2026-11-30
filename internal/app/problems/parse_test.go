package problems

import (
	"slices"
	"strings"
	"testing"

	"github.com/lemoeade/grove/internal/text"
)

// 检查：ParseProblems 认各家工具的输出行（go vet、tsc、eslint 两种、ruff、shellcheck、cargo），路径统一成仓库内的。
func TestParseProblems(t *testing.T) {
	const root = "/r"
	out := strings.Join([]string{
		"# example.com/shop",
		"./cart.go:12:2: fmt.Printf format %d has arg x of wrong type string",
		"vet: pay/pay.go:3:9: undefined: Total",
		"a.go:5: missing return",
		"src/app.ts(3,7): error TS2322: Type 'string' is not assignable to type 'number'.",
		"/r/src/x.js:4:7: 'a' is defined but never used. [Error/no-unused-vars]",
		"/r/src/x.js:9:1: Missing semicolon. [Warning/semi]",
		"b.py:1:8: F401 [*] `os` imported but unused",
		"s.sh:3:6: warning: Double quote to prevent globbing and word splitting. [SC2086]",
		"s.sh:1:1: note: Not following: ./lib.sh was not specified as input. [SC1091]",
		"src/main.rs:2:9: error[E0425]: cannot find value `x` in this scope",
		"src/main.rs:5:5: warning: unused variable: `y`",
		"a.go:7:2: hint: maybe simpler\r",
		"/elsewhere/x.go:1:1: outside",
		"../up.go:1:1: outside too",
		"Found 2 errors in 1 file.",
		"",
		"/r/src/y.js",
		"  1:10  error    'foo' is defined but never used  no-unused-vars",
		"  2:1   warning  Unexpected console statement     no-console",
		"",
		"✖ 2 problems (1 error, 1 warning)",
	}, "\n")
	E, W, I, H := text.SeverityError, text.SeverityWarning, text.SeverityInfo, text.SeverityHint
	want := []Problem{
		{Rel: "cart.go", Line: 12, Col: 2, Sev: E, Msg: "fmt.Printf format %d has arg x of wrong type string"},
		{Rel: "pay/pay.go", Line: 3, Col: 9, Sev: E, Msg: "undefined: Total"},
		{Rel: "a.go", Line: 5, Sev: E, Msg: "missing return"},
		{Rel: "src/app.ts", Line: 3, Col: 7, Sev: E, Msg: "Type 'string' is not assignable to type 'number'. (TS2322)"},
		{Rel: "src/x.js", Line: 4, Col: 7, Sev: E, Msg: "'a' is defined but never used. (no-unused-vars)"},
		{Rel: "src/x.js", Line: 9, Col: 1, Sev: W, Msg: "Missing semicolon. (semi)"},
		{Rel: "b.py", Line: 1, Col: 8, Sev: E, Msg: "F401 [*] `os` imported but unused"},
		{Rel: "s.sh", Line: 3, Col: 6, Sev: W, Msg: "Double quote to prevent globbing and word splitting. [SC2086]"},
		{Rel: "s.sh", Line: 1, Col: 1, Sev: I, Msg: "Not following: ./lib.sh was not specified as input. [SC1091]"},
		{Rel: "src/main.rs", Line: 2, Col: 9, Sev: E, Msg: "cannot find value `x` in this scope (E0425)"},
		{Rel: "src/main.rs", Line: 5, Col: 5, Sev: W, Msg: "unused variable: `y`"},
		{Rel: "a.go", Line: 7, Col: 2, Sev: H, Msg: "maybe simpler"},
		{Rel: "src/y.js", Line: 1, Col: 10, Sev: E, Msg: "'foo' is defined but never used (no-unused-vars)"},
		{Rel: "src/y.js", Line: 2, Col: 1, Sev: W, Msg: "Unexpected console statement (no-console)"},
	}
	for i := range want {
		want[i].Root = root
	}
	got := ParseProblems(out, root)
	if !slices.Equal(got, want) {
		for i := range max(len(got), len(want)) {
			var g, w Problem
			if i < len(got) {
				g = got[i]
			}
			if i < len(want) {
				w = want[i]
			}
			if g != w {
				t.Errorf("第 %d 条：\n得到 %+v\n应是 %+v", i, g, w)
			}
		}
	}
}

// ruff 0.17.6 的 `ruff check --output-format concise <绝对路径>` 原样的输出（在仓库根跑，路径是相对仓库根的；
// 语法错是 invalid-syntax 开头；末尾的汇总行不是问题）。
func TestParseProblemsRuff(t *testing.T) {
	const root = "/r"
	out := "pkg/b.py:1:8: F401 [*] `os` imported but unused\n" +
		"pkg/b.py:2:16: F821 Undefined name `undefined_name`\n" +
		"pkg/bad.py:1:7: invalid-syntax: Expected a parameter or the end of the parameter list\n" +
		"Found 3 errors.\n" +
		"[*] 1 fixable with the `--fix` option.\n"
	E := text.SeverityError
	want := []Problem{
		{Root: root, Rel: "pkg/b.py", Line: 1, Col: 8, Sev: E, Msg: "F401 [*] `os` imported but unused"},
		{Root: root, Rel: "pkg/b.py", Line: 2, Col: 16, Sev: E, Msg: "F821 Undefined name `undefined_name`"},
		{Root: root, Rel: "pkg/bad.py", Line: 1, Col: 7, Sev: E, Msg: "invalid-syntax: Expected a parameter or the end of the parameter list"},
	}
	if got := ParseProblems(out, root); !slices.Equal(got, want) {
		t.Fatalf("得到 %+v", got)
	}
}
