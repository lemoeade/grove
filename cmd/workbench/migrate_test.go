package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestMigrateDirs：改名 Grove 时状态目录和日志目录从 Workbench 搬过来（临时 HOME，不碰真的目录）。
// 只有旧的 → 搬过来、旧的没了；两个都有、两个变量都设了、名字不是 Grove → 都不动；只设 WORKBENCH_STATE /
// WORKBENCH_LOGS → 只搬另一半（那一半这次用正式目录，不搬就永远搬不了）；
// 改名不行 → 拷过去（权限、符号链接照旧，FIFO 这类跳过），旧的留着；拷也不行 → 什么都不变。
func TestMigrateDirs(t *testing.T) {
	t.Setenv("WORKBENCH_STATE", "")
	t.Setenv("WORKBENCH_LOGS", "")
	type dirs struct{ oldState, newState, oldLogs, newLogs string }
	// fresh 换一个临时 HOME，旧的状态目录里放 state.json（0600）、一个子目录、一个符号链接、一个 FIFO，旧日志目录里放 workbench.log
	fresh := func(t *testing.T) dirs {
		home := t.TempDir()
		t.Setenv("HOME", home)
		conf, err := os.UserConfigDir()
		if err != nil || !strings.HasPrefix(conf, home) {
			t.Fatalf("UserConfigDir %q %v 不在临时 HOME 下", conf, err)
		}
		logs := filepath.Join(home, "Library", "Logs")
		d := dirs{filepath.Join(conf, "Workbench"), filepath.Join(conf, "Grove"), filepath.Join(logs, "Workbench"), filepath.Join(logs, "Grove")}
		for _, f := range []struct {
			path, body string
			perm       os.FileMode
		}{
			{filepath.Join(d.oldState, "state.json"), `{"version": 3}`, 0o600},
			{filepath.Join(d.oldState, "history", "a.json"), "甲", 0o644},
			{filepath.Join(d.oldLogs, "workbench.log"), "日志\n", 0o644},
		} {
			os.MkdirAll(filepath.Dir(f.path), 0o755)
			if err := os.WriteFile(f.path, []byte(f.body), f.perm); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink("state.json", filepath.Join(d.oldState, "link")); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(filepath.Join(d.oldState, "fifo"), 0o600); err != nil {
			t.Fatal(err)
		}
		return d
	}
	exists := func(p string) bool { _, err := os.Lstat(p); return err == nil }
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }

	t.Run("只有旧的", func(t *testing.T) {
		d := fresh(t)
		lines := migrateDirs("Grove")
		if len(lines) != 2 || !strings.Contains(lines[0], "状态目录从") || !strings.Contains(lines[1], "日志目录从") {
			t.Fatalf("日志行：%q", lines)
		}
		if exists(d.oldState) || exists(d.oldLogs) || read(filepath.Join(d.newState, "state.json")) != `{"version": 3}` ||
			read(filepath.Join(d.newState, "history", "a.json")) != "甲" || read(filepath.Join(d.newLogs, "workbench.log")) != "日志\n" {
			t.Fatal("没整个搬过来")
		}
		if migrateDirs("Grove") != nil {
			t.Fatal("搬过一次再起又搬了")
		}
	})

	t.Run("不动", func(t *testing.T) {
		for _, c := range []struct {
			name   string
			newDir bool
		}{
			{"两个都有", true},
			{"两个变量都设了", false},
			{"名字不是 Grove", false},
		} {
			d := fresh(t)
			if c.name == "两个变量都设了" {
				t.Setenv("WORKBENCH_STATE", "/tmp/scratch")
				t.Setenv("WORKBENCH_LOGS", "/tmp/scratch")
			}
			if c.newDir {
				os.MkdirAll(d.newState, 0o755)
				os.MkdirAll(d.newLogs, 0o755)
			}
			name := "Grove"
			if c.name == "名字不是 Grove" {
				name = "workbench" // go run 的可执行文件名
			}
			if lines := migrateDirs(name); lines != nil {
				t.Errorf("%s：搬了 %q", c.name, lines)
			}
			if !exists(filepath.Join(d.oldState, "state.json")) || !exists(filepath.Join(d.oldLogs, "workbench.log")) ||
				exists(filepath.Join(d.newState, "state.json")) || (!c.newDir && (exists(d.newState) || exists(d.newLogs))) {
				t.Errorf("%s：目录动了", c.name)
			}
			t.Setenv("WORKBENCH_STATE", "")
			t.Setenv("WORKBENCH_LOGS", "")
		}
	})

	t.Run("只设一个变量", func(t *testing.T) {
		d := fresh(t)
		t.Setenv("WORKBENCH_LOGS", "/tmp/scratch") // 冒烟测崩溃日志：状态还是正式的
		lines := migrateDirs("Grove")
		if len(lines) != 1 || !strings.Contains(lines[0], "状态目录从") || read(filepath.Join(d.newState, "state.json")) != `{"version": 3}` {
			t.Fatalf("只设 WORKBENCH_LOGS：%q", lines)
		}
		if !exists(filepath.Join(d.oldLogs, "workbench.log")) || exists(d.newLogs) {
			t.Error("只设 WORKBENCH_LOGS 也搬了日志目录")
		}
		t.Setenv("WORKBENCH_LOGS", "")

		d = fresh(t)
		t.Setenv("WORKBENCH_STATE", "/tmp/scratch")
		lines = migrateDirs("Grove")
		if len(lines) != 1 || !strings.Contains(lines[0], "日志目录从") || read(filepath.Join(d.newLogs, "workbench.log")) != "日志\n" {
			t.Fatalf("只设 WORKBENCH_STATE：%q", lines)
		}
		if !exists(filepath.Join(d.oldState, "state.json")) || exists(d.newState) {
			t.Error("只设 WORKBENCH_STATE 也搬了状态目录")
		}
		t.Setenv("WORKBENCH_STATE", "")
	})

	t.Run("改名不行就拷", func(t *testing.T) {
		d := fresh(t)
		rename = func(string, string) error { return errors.New("跨卷") }
		defer func() { rename = os.Rename }()
		lines := migrateDirs("Grove")
		if len(lines) != 2 || !strings.Contains(lines[0], "拷到") || !strings.Contains(lines[0], "跨卷") {
			t.Fatalf("日志行：%q", lines)
		}
		if read(filepath.Join(d.newState, "state.json")) != `{"version": 3}` || read(filepath.Join(d.newState, "history", "a.json")) != "甲" ||
			read(filepath.Join(d.newLogs, "workbench.log")) != "日志\n" {
			t.Fatal("没拷全")
		}
		if fi, err := os.Stat(filepath.Join(d.newState, "state.json")); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("state.json 的权限没照旧：%v %v", fi.Mode(), err)
		}
		if l, err := os.Readlink(filepath.Join(d.newState, "link")); err != nil || l != "state.json" {
			t.Errorf("符号链接：%q %v", l, err)
		}
		if exists(filepath.Join(d.newState, "fifo")) || exists(d.newState+".migrating") {
			t.Error("FIFO 拷了，或者临时目录没收")
		}
		if !exists(filepath.Join(d.oldState, "state.json")) || !exists(filepath.Join(d.oldLogs, "workbench.log")) {
			t.Error("旧的该留着")
		}
	})

	t.Run("拷也不行", func(t *testing.T) {
		d := fresh(t)
		rename = func(string, string) error { return errors.New("跨卷") }
		defer func() { rename = os.Rename }()
		locked := filepath.Join(d.oldState, "history", "a.json")
		os.Chmod(locked, 0)
		defer os.Chmod(locked, 0o644)
		lines := migrateDirs("Grove")
		if len(lines) != 2 || !strings.Contains(lines[0], "没搬成") || !strings.Contains(lines[1], "拷到") {
			t.Fatalf("日志行：%q", lines)
		}
		if exists(d.newState) || exists(d.newState+".migrating") || !exists(filepath.Join(d.oldState, "state.json")) {
			t.Error("拷到一半的该删掉、旧的留着")
		}
	})
}
