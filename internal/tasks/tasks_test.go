package tasks

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func cmds(ts []Task) []string {
	var out []string
	for _, t := range ts {
		out = append(out, t.Cmd)
	}
	return out
}

// package.json 的 scripts 按文件里的顺序；包管理器：packageManager 字段优先，再看锁文件，都没有是 npm；
// 带空格之类的名字加引号；写错了的 package.json 报错、别的照认。
func TestScanPackageJSON(t *testing.T) {
	pkg := `{"name":"x","scripts":{"dev":"vite","build":"vite build","test:unit":"vitest","odd name":"echo"},"devDependencies":{"vite":"5"}}`
	for _, c := range []struct {
		files map[string]string
		pm    string
	}{
		{map[string]string{}, "npm"},
		{map[string]string{"pnpm-lock.yaml": ""}, "pnpm"},
		{map[string]string{"yarn.lock": ""}, "yarn"},
		{map[string]string{"bun.lockb": ""}, "bun"},
		{map[string]string{"bun.lock": ""}, "bun"},
		{map[string]string{"yarn.lock": "", "package.json": strings.Replace(pkg, `"name":"x"`, `"name":"x","packageManager":"pnpm@9.1.0"`, 1)}, "pnpm"},
	} {
		dir := t.TempDir()
		write(t, dir, map[string]string{"package.json": pkg})
		write(t, dir, c.files)
		ts, err := Scan(dir)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{c.pm + " run dev", c.pm + " run build", c.pm + " run test:unit", c.pm + " run 'odd name'"}
		if got := cmds(ts); !slices.Equal(got, want) {
			t.Fatalf("%v：%q，要 %q", c.files, got, want)
		}
		if ts[0].Name != "dev" || ts[0].Source != "package.json" {
			t.Fatalf("%+v", ts[0])
		}
	}

	// L34：- 开头的名字会被包管理器当成自己的选项（npm run -h、--registry=…），不列
	dir := t.TempDir()
	write(t, dir, map[string]string{"package.json": `{"scripts":{"-h":"x","--registry=https://example.invalid":"y","ok":"z"}}`})
	if ts, err := Scan(dir); err != nil || !slices.Equal(cmds(ts), []string{"npm run ok"}) {
		t.Fatalf("- 开头的脚本：%q %v", cmds(ts), err)
	}

	// 含 ESC / C0 / C1 控制字符的名字、非字符串或空字符串脚本值一律拒掉；= 开头的名字加单引号
	dir = t.TempDir()
	write(t, dir, map[string]string{"package.json": `{"scripts":{` +
		`"bad\u001b[31m":"echo x",` +
		`"bel\u0007":"echo x",` +
		`"del\u007f":"echo x",` +
		`"c1\u009b":"echo x",` +
		`"tab\tname":"echo x",` +
		`"empty":"",` +
		`"spaces":"   ",` +
		`"num":123,` +
		`"nil":null,` +
		`"obj":{"a":"b"},` +
		`"arr":["a"],` +
		`"=eq":"echo eq",` +
		`"good":"echo ok"` +
		`}}`})
	if ts, err := Scan(dir); err != nil || !slices.Equal(cmds(ts), []string{"npm run '=eq'", "npm run good"}) {
		t.Fatalf("控制字符 / 非法值过滤：%q %v", cmds(ts), err)
	}

	// 带 BOM 的照认（npm、pnpm、yarn 都认）
	dir = t.TempDir()
	write(t, dir, map[string]string{"package.json": "\ufeff" + pkg})
	if ts, err := Scan(dir); err != nil || len(ts) != 4 {
		t.Fatalf("带 BOM：%q %v", cmds(ts), err)
	}

	dir = t.TempDir()
	write(t, dir, map[string]string{"package.json": `{"scripts": [1]}`, "go.mod": "module x\n"})
	ts, err := Scan(dir)
	if err == nil || len(ts) != 3 {
		t.Fatalf("写错的 package.json：%v，%q", err, cmds(ts))
	}
}

// Stamp 和 Scan 按目录里的真名保持大小写一致：Makefile 改成 makefile 时 Stamp 也会跟着变，大写的 PACKAGE.JSON 不算。
func TestStampCaseConsistency(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"Makefile": "all:\n", "PACKAGE.JSON": `{"scripts":{"a":"b"}}`})
	s1 := Stamp(dir)
	if strings.Contains(s1, "package.json") {
		t.Errorf("大写的 PACKAGE.JSON 不该出现在 Stamp 里：%q", s1)
	}
	if !strings.Contains(s1, "Makefile ") || strings.Contains(s1, "makefile ") {
		t.Errorf("Stamp 应只记磁盘上的真名 Makefile：%q", s1)
	}
	// 改名 Makefile -> makefile（两步改名兼容 APFS），即使内容和时间相同 Stamp 也要变
	tmp := filepath.Join(dir, "tmp-mk")
	if err := os.Rename(filepath.Join(dir, "Makefile"), tmp); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(dir, "makefile")); err != nil {
		t.Fatal(err)
	}
	if s2 := Stamp(dir); s2 == s1 || !strings.Contains(s2, "makefile ") {
		t.Errorf("改名后 Stamp 没变：s1=%q s2=%q", s1, s2)
	}
}

// Makefile：行首的目标，跳过 .PHONY、模式规则、带变量的、赋值（= := ::= ?=）、配方行、重复的。
func TestScanMakefile(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"Makefile": strings.Join([]string{
		"CC ?= cc",
		"VERSION := 1.0",
		"OUT ::= bin",
		"FLAGS = -a:b",
		".PHONY: all test",
		"all: build",
		"build:",
		"\tgo build ./...",
		"test: build",
		"\t@echo test: done",
		"%.o: %.c",
		"$(OUT)/x: y",
		"docs/site.html : docs/site.md",
		"lint::",
		"build: more",
		"deploy-prod :",
		"clean distclean: FORCE",
		"a.h b.h &: gen",
	}, "\n")})
	ts, err := Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"make all", "make build", "make test", "make docs/site.html", "make lint", "make deploy-prod", "make clean", "make distclean", "make a.h", "make b.h"}
	if got := cmds(ts); !slices.Equal(got, want) {
		t.Fatalf("%q，要 %q", got, want)
	}
	if ts[0].Source != "Makefile" {
		t.Fatalf("Source %q", ts[0].Source)
	}

	// 磁盘上的真名：小写的 makefile 记成 makefile
	dir = t.TempDir()
	write(t, dir, map[string]string{"makefile": "x:\n"})
	if ts, _ := Scan(dir); len(ts) != 1 || ts[0].Source != "makefile" {
		t.Fatalf("makefile：%+v", ts)
	}
}

// justfile：配方（带参数、依赖的），跳过 := 赋值、set / alias / export、下划线开头的私有配方、注释、配方体。
func TestScanJustfile(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"justfile": strings.Join([]string{
		"set shell := [\"bash\", \"-c\"]",
		"version := \"1\"",
		"alias b := build",
		"export RUST_LOG := \"info\"",
		"# build: not a recipe",
		"default:",
		"  just --list",
		"build target=\"debug\":",
		"  cargo build",
		"test *args: build",
		"_helper:",
		"serve-docs:",
		"@quiet x='1': build",
	}, "\n")})
	ts, err := Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"just default", "just build", "just test", "just serve-docs", "just quiet"}
	if got := cmds(ts); !slices.Equal(got, want) {
		t.Fatalf("%q，要 %q", got, want)
	}
}

// 目标、脚本成千上万的文件（cmake、automake 生成的 Makefile）：认够 Max 个就不往下记。以前全记下来再截成 Max 个，
// 截掉的还被留下那 200 个的底层数组拽着：两万个目标分配 14.8 MB、留着 2.6 MB，1 MB 的文件是 99.5 MB、16.5 MB。
func TestScanStopsAtMax(t *testing.T) {
	var lines, pkg strings.Builder
	pkg.WriteString(`{"scripts":{`)
	for i := range 20000 {
		lines.WriteString("t" + strconv.Itoa(i) + ":\n")
		pkg.WriteString(`"s` + strconv.Itoa(i) + `":"x",`)
	}
	pkg.WriteString(`"last":"x"},"packageManager":"pnpm@9.0.0"}`) // scripts 后面的字段照读
	for _, c := range []struct {
		name, src, first string
		allocs           float64 // 分配次数的上限：0 是不看（JSON 一个个记号读到底，次数跟着文件大小走）
	}{
		{"Makefile", lines.String(), "make t0", 12000}, // 修之前 120,271 次，现在 1,321 次
		{"justfile", lines.String(), "just t0", 12000},
		{"package.json", pkg.String(), "pnpm run s0", 0},
	} {
		dir := t.TempDir()
		write(t, dir, map[string]string{c.name: c.src})
		var ts []Task
		var err error
		allocs := testing.AllocsPerRun(1, func() { ts, err = Scan(dir) })
		if err != nil || len(ts) != Max || ts[0].Cmd != c.first || ts[Max-1].Name != ts[0].Name[:1]+strconv.Itoa(Max-1) {
			t.Fatalf("%s：%d 个任务，第一个 %q，err=%v", c.name, len(ts), ts[0].Cmd, err)
		}
		if cap(ts) > 2*Max {
			t.Errorf("%s：留下的 %d 个任务拽着 %d 个的底层数组", c.name, len(ts), cap(ts))
		}
		if c.allocs > 0 && allocs > c.allocs {
			t.Errorf("%s：扫一遍分配了 %.0f 次，认够 %d 个以后还在往下记", c.name, allocs, Max)
		}
	}
}

// Cargo.toml / go.mod 各三条固定的；几种都有时按 package.json、Makefile、justfile、Cargo、go 的顺序；封顶 Max。
func TestScanCargoGo(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"Cargo.toml": "[package]\n", "go.mod": "module x\n", "justfile": "fmt:\n", "Makefile": "all:\n", "package.json": `{"scripts":{"dev":"x"}}`})
	ts, err := Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"npm run dev", "make all", "just fmt", "cargo build", "cargo test", "cargo run", "go build ./...", "go test ./...", "go vet ./..."}
	if got := cmds(ts); !slices.Equal(got, want) {
		t.Fatalf("%q，要 %q", got, want)
	}
	if ts[3].Source != "Cargo.toml" || ts[3].Name != "build" || ts[6].Source != "go.mod" {
		t.Fatalf("%+v %+v", ts[3], ts[6])
	}

	var b strings.Builder
	for i := range Max + 50 {
		b.WriteString("t" + strings.Repeat("x", i%3) + string(rune('a'+i%26)) + strconv.Itoa(i) + ":\n")
	}
	dir = t.TempDir()
	write(t, dir, map[string]string{"Makefile": b.String(), "go.mod": "module x\n"})
	start := time.Now()
	if ts, _ := Scan(dir); len(ts) != Max {
		t.Fatalf("封顶：%d", len(ts))
	}
	took := time.Since(start)

	// Stamp：改了文件才变
	start = time.Now()
	s1 := Stamp(dir)
	t.Logf("扫 %d 行的 Makefile %v，Stamp %v", Max+50, took, time.Since(start))
	if s2 := Stamp(dir); s1 != s2 || s1 == "" {
		t.Fatalf("没改 Stamp 也变了：%q %q", s1, s2)
	}
	later := time.Now().Add(time.Minute)
	os.Chtimes(filepath.Join(dir, "go.mod"), later, later)
	if Stamp(dir) == s1 {
		t.Fatal("改了 go.mod Stamp 没变")
	}
}

// Args 是 Cmd 的一个个参数；% 开头的（%self、%1）加引号，不然 fish 当成作业。
func TestTaskArgsAndPercentQuote(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"package.json":   `{"scripts":{"%self":"echo 1","%1":"echo 2","a\\b'c":"echo 3","ok%mid":"echo 4"}}`,
		"pnpm-lock.yaml": "",
		"Makefile":       "build:\n\t@true\n",
		"justfile":       "lint:\n\t@true\n",
		"Cargo.toml":     "[package]\n",
		"go.mod":         "module x\n",
	})
	ts, err := Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	wantCmds := []string{
		"pnpm run '%self'",
		"pnpm run '%1'",
		`pnpm run 'a\b'\''c'`,
		"pnpm run ok%mid",
		"make build",
		"just lint",
		"cargo build",
		"cargo test",
		"cargo run",
		"go build ./...",
		"go test ./...",
		"go vet ./...",
	}
	if got := cmds(ts); !slices.Equal(got, wantCmds) {
		t.Fatalf("Cmds = %q，要 %q", got, wantCmds)
	}
	wantArgs := [][]string{
		{"pnpm", "run", "%self"},
		{"pnpm", "run", "%1"},
		{"pnpm", "run", `a\b'c`},
		{"pnpm", "run", "ok%mid"},
		{"make", "build"},
		{"just", "lint"},
		{"cargo", "build"},
		{"cargo", "test"},
		{"cargo", "run"},
		{"go", "build", "./..."},
		{"go", "test", "./..."},
		{"go", "vet", "./..."},
	}
	for i, want := range wantArgs {
		if !slices.Equal(ts[i].Args, want) {
			t.Errorf("ts[%d].Args = %q，要 %q", i, ts[i].Args, want)
		}
	}
}
