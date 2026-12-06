package tasks

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lemoeade/grove/internal/files"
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
	if got := quote("a\x1b[2Jb"); got != "a[2Jb" && strings.ContainsRune(got, '\x1b') {
		t.Errorf("quote 未剥掉 ESC：%q", got)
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
	}, "\n")})
	ts, err := Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"make all", "make build", "make test", "make docs/site.html", "make lint", "make deploy-prod"}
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
	}, "\n")})
	ts, err := Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"just default", "just build", "just test", "just serve-docs"}
	if got := cmds(ts); !slices.Equal(got, want) {
		t.Fatalf("%q，要 %q", got, want)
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

// Task.Args 为所有来源填充原始 argv；前导 '%'（如 %self、%1）在 quote 中必须加引号以防 fish 作业展开。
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

// readSmall / Scan 拒绝指向仓库外的符号链接，并对 FIFO 命名管道非阻塞跳过、不卡死。
func TestReadSmallRejectsOutsideSymlinkAndFIFO(t *testing.T) {
	outer := t.TempDir()
	outsideFile := filepath.Join(outer, "secret.json")
	if err := os.WriteFile(outsideFile, []byte(`{"scripts":{"leaked":"echo secret"}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	// 1. 指向仓库外的符号链接 package.json 必须被拒绝
	if err := os.Symlink(outsideFile, filepath.Join(root, "package.json")); err != nil {
		t.Fatal(err)
	}
	// 2. FIFO 伪装成 Makefile 必须立刻跳过，绝不阻塞
	if err := syscall.Mkfifo(filepath.Join(root, "Makefile"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 3. 正常的 go.mod 仍照常认出
	write(t, root, map[string]string{"go.mod": "module ok\n"})

	// 仓库内的合法符号链接（指向仓库内普通文件）应正常读取
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, sub, map[string]string{"real.just": "check:\n\t@true\n"})
	if err := os.Symlink(filepath.Join("sub", "real.just"), filepath.Join(root, "justfile")); err != nil {
		t.Fatal(err)
	}

	type res struct {
		ts  []Task
		err error
	}
	done := make(chan res, 1)
	go func() {
		ts, err := Scan(root)
		done <- res{ts, err}
	}()
	var r res
	select {
	case r = <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Scan 在 FIFO 上卡住了")
	}
	if !errors.Is(r.err, files.ErrOutsideRoot) {
		t.Errorf("指向仓库外的符号链接应报 ErrOutsideRoot，得：%v", r.err)
	}
	if got := cmds(r.ts); !slices.Equal(got, []string{"just check", "go build ./...", "go test ./...", "go vet ./..."}) {
		t.Errorf("Scan 结果 = %q（不应包含外链或 FIFO）", got)
	}
	// Stamp 也不应受指向仓库外的符号链接或 FIFO 影响
	if st := Stamp(root); strings.Contains(st, "package.json") || strings.Contains(st, "Makefile") {
		t.Errorf("Stamp 不应记录外链或 FIFO：%q", st)
	}
}
