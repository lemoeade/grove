package lsp

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// 第 4 期对着真服务器的测试（rust-analyzer、typescript-language-server、ty）共用的小工具。

// realWrite 在 root 下写文件（名字可以带子目录）。
func realWrite(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// realSnap 是 root 下的所有东西：文件是内容，目录是 "<dir>"，符号链接是 "-> 目标"（不跟进去）。
// 和 realTree 不同，空目录（target/、.cache/）也看得出来。
func realSnap(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case p == root:
		case d.Type()&os.ModeSymlink != 0:
			l, err := os.Readlink(p)
			out[p] = "-> " + l
			return err
		case d.IsDir():
			out[p] = "<dir>"
		default:
			b, err := os.ReadFile(p)
			out[p] = string(b)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// realSame 核对每个根和测试开始时的 realSnap 一样：服务器没往仓库里写、删、改任何东西。
func realSame(t *testing.T, before map[string]map[string]string) {
	t.Helper()
	for root, was := range before {
		now := realSnap(t, root)
		for p, v := range now {
			if w, ok := was[p]; !ok {
				t.Errorf("仓库里多了 %s", p)
			} else if w != v {
				t.Errorf("%s 被改了", p)
			}
		}
		for p := range was {
			if _, ok := now[p]; !ok {
				t.Errorf("%s 不见了", p)
			}
		}
	}
}

// realMarkerScript 写一个可执行的 sh 脚本：被执行时在 markers/name 里记一行 "$0 参数"，然后跑 then
// （空时 exit 1）。用来看服务器（或它跑的工具）执行了仓库里、PATH 上的哪些程序。
func realMarkerScript(t *testing.T, path, markers, name string, then ...string) {
	t.Helper()
	tail := "exit 1"
	if len(then) > 0 {
		tail = strings.Join(then, "\n")
	}
	sh := "#!/bin/sh\nmkdir -p '" + markers + "'\necho \"$0 $*\" >> '" + filepath.Join(markers, name) + "'\n" + tail + "\n"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}
}

// realMarkers 是 markers 里有哪些标记（排好序；目录不在时为 nil）。
func realMarkers(t *testing.T, markers string) []string {
	t.Helper()
	ents, err := os.ReadDir(markers)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	slices.Sort(out)
	return out
}

// realDrop 是去掉了这些变量的环境。
func realDrop(env []string, keys ...string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains(keys, k)
	})
}

// realGetenv 是 env 里 key 的值。
func realGetenv(env []string, key string) string {
	for _, kv := range slices.Backward(env) {
		if k, v, _ := strings.Cut(kv, "="); k == key {
			return v
		}
	}
	return ""
}
