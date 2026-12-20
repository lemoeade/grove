// Package tasks 从仓库根的几个文件里认出能跑的任务：package.json 的 scripts、Makefile / justfile 的目标、
// Cargo.toml / go.mod 的常用命令。只读文件、不跑任何东西；跑是应用把命令送进终端（app/tasks.go）。
package tasks

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/shellrun"
	"github.com/lemoeade/grove/internal/textenc"
)

// Task 是一个能跑的任务。
type Task struct {
	Name   string   // 脚本名、目标名、"build"……（终端标签的名字）
	Cmd    string   // 在仓库根跑的那一行：界面上显示的、记进历史的
	Args   []string // Cmd 的一个个参数：送进终端时按那个终端的 shell 重新加引号（fish 的写法不一样）
	Source string   // 从哪个文件认出来的（相对仓库根）："package.json"、"Makefile"、"justfile"、"Cargo.toml"、"go.mod"
}

// Max 是一个仓库最多认几个任务。
const Max = 200

// maxFile 是认任务时一个文件最多读多少：再大的不是手写的。
const maxFile = 1 << 20

// taskFiles 是认任务要看的文件（Stamp 看它们的修改时间）：锁文件定 package.json 用哪个包管理器。
var taskFiles = []string{
	"package.json", "pnpm-lock.yaml", "yarn.lock", "bun.lockb", "bun.lock",
	"GNUmakefile", "makefile", "Makefile", "justfile", "Justfile", ".justfile",
	"Cargo.toml", "go.mod",
}

// task 是在仓库根跑 args 的一个任务。
func task(source, name string, args ...string) Task {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = shellrun.Quote(a)
	}
	return Task{Name: name, Cmd: strings.Join(quoted, " "), Args: args, Source: source}
}

// dirNames 是 root 里的名字。认文件按目录里的真名：大小写不分的磁盘上 Stat("makefile") 也认得 Makefile。
func dirNames(root string) (map[string]bool, error) {
	d, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	list, _ := d.Readdirnames(-1)
	names := make(map[string]bool, len(list))
	for _, n := range list {
		names[n] = true
	}
	return names, nil
}

// Stamp 是 root 下那几个文件的名字、大小和修改时间连起来：变了才要重扫。
func Stamp(root string) string {
	names, _ := dirNames(root)
	var b strings.Builder
	for _, f := range taskFiles {
		if !names[f] {
			continue
		}
		if realPath, _, err := files.ConfinedPath(root, filepath.Join(root, f)); err == nil {
			if fi, err := os.Lstat(realPath); err == nil && fi.Mode().IsRegular() {
				fmt.Fprintf(&b, "%s %d %d\n", f, fi.Size(), fi.ModTime().UnixNano())
			}
		}
	}
	return b.String()
}

// Scan 认出 root 下的任务：按 package.json、Makefile、justfile、Cargo.toml、go.mod 的顺序，各自按在文件里出现的顺序，
// 最多 Max 个。读不了、写错了的文件跳过，错误连同别的文件认出来的任务一起返回。
func Scan(root string) ([]Task, error) {
	names, err := dirNames(root)
	if err != nil {
		return nil, err
	}
	var out []Task
	var errs []error
	add := func(ts []Task, err error) {
		out = append(out, ts...)
		if err != nil {
			errs = append(errs, err)
		}
	}
	if names["package.json"] {
		add(scanPackageJSON(root, names))
	}
	for _, n := range []string{"GNUmakefile", "makefile", "Makefile"} { // make 自己找的顺序
		if names[n] {
			add(scanLines(root, n, "make", makeTarget))
			break
		}
	}
	for _, n := range []string{"justfile", "Justfile", ".justfile"} {
		if names[n] {
			add(scanLines(root, n, "just", justRecipe))
			break
		}
	}
	if names["Cargo.toml"] {
		for _, c := range []string{"build", "test", "run"} {
			out = append(out, task("Cargo.toml", c, "cargo", c))
		}
	}
	if names["go.mod"] {
		for _, c := range []string{"build", "test", "vet"} {
			out = append(out, task("go.mod", c, "go", c, "./..."))
		}
	}
	if len(out) > Max {
		out = out[:Max]
	}
	return out, errors.Join(errs...)
}

// readSmall 读 root 下的 name（开头的 BOM 去掉：npm、make 都认带 BOM 的）。指到仓库外面的符号链接、不是普通文件的、超过 maxFile 的不读。
func readSmall(root, name string) ([]byte, error) {
	path, _, err := files.ConfinedPath(root, filepath.Join(root, name))
	if err != nil {
		return nil, err
	}
	var buf []byte
	data, _, err := files.ReadRegularInto(path, &buf, maxFile)
	return data[textenc.BOMLen(data):], err
}

// scanPackageJSON 认 package.json 的 scripts（按文件里的顺序）→ "<包管理器> run <名字>"。
func scanPackageJSON(root string, names map[string]bool) ([]Task, error) {
	data, err := readSmall(root, "package.json")
	if err != nil {
		return nil, err
	}
	scripts, pm, err := parsePackageJSON(data)
	if err != nil {
		return nil, fmt.Errorf("package.json: %w", err)
	}
	if pm == "" {
		pm = "npm"
		for _, l := range []struct{ file, pm string }{{"pnpm-lock.yaml", "pnpm"}, {"yarn.lock", "yarn"}, {"bun.lockb", "bun"}, {"bun.lock", "bun"}} {
			if names[l.file] {
				pm = l.pm
				break
			}
		}
	}
	out := make([]Task, 0, len(scripts))
	for _, s := range scripts {
		out = append(out, task("package.json", s, pm, "run", s))
	}
	return out, nil
}

// parsePackageJSON 读出 scripts 的名字（按出现顺序、去重，最多 Max 个）和 packageManager 字段写的包管理器
// （"pnpm@9.1.0" → "pnpm"；不认识的为 ""，按锁文件定）。
func parsePackageJSON(data []byte) (scripts []string, pm string, err error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, "", errors.New("不是一个对象")
	}
	seen := map[string]bool{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, "", err
		}
		key, _ := t.(string)
		switch key {
		case "scripts":
			if t, err := dec.Token(); err != nil || t != json.Delim('{') {
				return nil, "", errors.New("scripts 不是一个对象")
			}
			for dec.More() {
				t, err := dec.Token()
				if err != nil {
					return nil, "", err
				}
				name, _ := t.(string)
				var raw json.RawMessage
				if err := dec.Decode(&raw); err != nil {
					return nil, "", err
				}
				// 脚本值必须是非空字符串（跳过注释数组、对象、数字、空串等）
				var cmd string
				if json.Unmarshal(raw, &cmd) != nil || strings.TrimSpace(cmd) == "" {
					continue
				}
				// 不列的：- 开头的名字（"-h"、"--registry=…"），引号括起来也会被包管理器当成它自己的选项；
				// 有控制字符的，送进终端会被当成控制序列
				if len(scripts) < Max && name != "" && !seen[name] && !strings.ContainsFunc(name, unicode.IsControl) && name[0] != '-' {
					seen[name] = true
					scripts = append(scripts, name)
				}
			}
			if _, err := dec.Token(); err != nil {
				return nil, "", err
			}
		case "packageManager":
			var v string
			if err := dec.Decode(&v); err != nil {
				return nil, "", err
			}
			name, _, _ := strings.Cut(v, "@")
			switch name {
			case "npm", "pnpm", "yarn", "bun":
				pm = name
			}
		default:
			var v json.RawMessage
			if err := dec.Decode(&v); err != nil {
				return nil, "", err
			}
		}
	}
	return scripts, pm, nil
}

var (
	makeRe = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9_./-]*(?:\s+[A-Za-z0-9_][A-Za-z0-9_./-]*)*)\s*&?:([^=]|$)`)
	justRe = regexp.MustCompile(`^@?([a-zA-Z_][\w-]*)(\s+[^:]*)?:`)
)

// makeTarget 是 Makefile 一行定义的目标（行首、不是变量赋值；"clean distclean:" 这样几个一起的用空白分开）；不是为 ""。
// 点开头的（.PHONY 之类）正则本来就不认；含 % / $ 的（模式规则、变量）也不认；::= / :::= 是赋值。
func makeTarget(line string) string {
	m := makeRe.FindStringSubmatch(line)
	if m == nil || strings.HasPrefix(strings.TrimLeft(line[len(m[1]):], " \t:"), "=") {
		return ""
	}
	return m[1]
}

// justRecipe 是 justfile 一行定义的配方（行首、前面可以有 @，不是 := 赋值、set / alias / export 这些带 := 的行）；
// 下划线开头的是 just 约定的私有配方，不列。不是为 ""。
func justRecipe(line string) string {
	m := justRe.FindStringSubmatch(line)
	if m == nil || strings.HasPrefix(line[len(m[0]):], "=") || strings.HasPrefix(m[1], "_") {
		return ""
	}
	return m[1]
}

// scanLines 一行行认目标（name 是磁盘上的文件名；target 给的可以是空白分开的几个），去重 → "<tool> <目标>"。认够 Max 个
// 就不往下看：cmake、automake 生成的 Makefile 有上万个目标，全记下来再截，截掉的那些还被留下的 200 个的底层数组拽着。
func scanLines(root, name, tool string, target func(string) string) ([]Task, error) {
	data, err := readSmall(root, name)
	if err != nil {
		return nil, err
	}
	var out []Task
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), maxFile)
	for sc.Scan() {
		for _, t := range strings.Fields(target(sc.Text())) {
			if !seen[t] {
				seen[t] = true
				out = append(out, task(name, t, tool, t))
			}
		}
		if len(out) >= Max {
			return out[:Max], nil
		}
	}
	return out, sc.Err()
}
