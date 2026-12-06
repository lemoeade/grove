package history

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// clock 是测试的钟：每次 tick 往前走 d。
type clock struct{ t time.Time }

func (c *clock) now() time.Time       { return c.t }
func (c *clock) tick(d time.Duration) { c.t = c.t.Add(d) }
func newStore(t *testing.T) (*Store, *clock) {
	c := &clock{time.Date(2026, 11, 1, 14, 0, 0, 0, time.Local)}
	s := New(filepath.Join(t.TempDir(), "history"))
	s.Now = c.now
	return s, c
}

func whys(x Index) string {
	var b []string
	for _, e := range x.Entries {
		b = append(b, e.Why)
	}
	return strings.Join(b, ",")
}

// TestHistoryRecord：第一次保存前记一条磁盘上的、写完记一条保存；10 s 内再存替换上一条保存，隔久了另记；
// 和最新一条一样不记；别的程序改了磁盘上的，下次保存前先记一条 disk；内容文件是写进去的原始字节。
func TestHistoryRecord(t *testing.T) {
	s, c := newStore(t)
	abs := filepath.Join(t.TempDir(), "a.go")
	os.WriteFile(abs, []byte("v0"), 0o644)

	save := func(body string) {
		t.Helper()
		if _, err := s.BeforeWrite(abs); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(abs, []byte(body), 0o644)
		if _, err := s.Record(abs, []byte(body), WhySave); err != nil {
			t.Fatal(err)
		}
	}
	save("v1")
	if x := s.Load(abs); whys(x) != "disk,save" || x.Path != abs {
		t.Fatalf("第一次保存：%q %q", whys(x), x.Path)
	}
	c.tick(3 * time.Second)
	save("v2")
	x := s.Load(abs)
	if whys(x) != "disk,save" {
		t.Fatalf("10 s 内再存该替换：%q", whys(x))
	}
	if b, _ := s.Content(abs, x.Entries[1]); string(b) != "v2" {
		t.Errorf("替换后的内容 %q", b)
	}
	if n, _ := os.ReadDir(filepath.Join(s.Dir, Key(abs))); len(n) != 3 { // index + 两份内容
		t.Errorf("被替换的内容文件没删：%d 个文件", len(n))
	}
	c.tick(20 * time.Second)
	save("v2") // 一样的不记
	c.tick(20 * time.Second)
	save("v3")
	if x = s.Load(abs); whys(x) != "disk,save,save" {
		t.Fatalf("隔久了另记、一样的不记：%q", whys(x))
	}
	c.tick(20 * time.Second)
	os.WriteFile(abs, []byte("别的程序改的"), 0o644)
	save("v4")
	if x = s.Load(abs); whys(x) != "disk,save,save,disk,save" {
		t.Fatalf("磁盘被改过：%q", whys(x))
	}
	if b, _ := s.Content(abs, x.Entries[3]); string(b) != "别的程序改的" {
		t.Errorf("disk 条的内容 %q", b)
	}
	for i := 1; i < len(x.Entries); i++ {
		if x.Entries[i].T <= x.Entries[i-1].T {
			t.Errorf("T 没有严格递增：%v", x.Entries)
		}
	}

	// 同一毫秒里的 disk 和 save 不撞名
	c2 := filepath.Join(t.TempDir(), "b.txt")
	os.WriteFile(c2, []byte("旧"), 0o644)
	save2 := func() {
		s.BeforeWrite(c2)
		s.Record(c2, []byte("新"), WhySave)
	}
	save2()
	if y := s.Load(c2); whys(y) != "disk,save" || y.Entries[1].T != y.Entries[0].T+1 {
		t.Errorf("同一毫秒：%+v", y.Entries)
	}

	// 新文件（磁盘上还没有）只有 save；太大的不记
	nf := filepath.Join(t.TempDir(), "new.md")
	if _, err := s.BeforeWrite(nf); err != nil {
		t.Fatal(err)
	}
	s.Record(nf, []byte("# 新"), WhySave)
	if y := s.Load(nf); whys(y) != "save" {
		t.Errorf("新文件：%q", whys(y))
	}
	if ok, _ := s.Record(nf, make([]byte, MaxSnapshot+1), WhySave); ok {
		t.Error("大于 MaxSnapshot 的记了")
	}
	if b, n := s.Usage(); n != 3 || b == 0 {
		t.Errorf("Usage %d 字节 %d 个文件", b, n)
	}
}

// TestHistoryLimits：每个文件最多 MaxEntries 条；超过保留天数的条目清理掉、没条目的目录删掉；
// 总量超了从最早的删起；没被引用的文件清掉；路径没了的列进 Deleted。
func TestHistoryLimits(t *testing.T) {
	s, c := newStore(t)
	abs := filepath.Join(t.TempDir(), "a.txt")
	for i := range MaxEntries + 5 {
		c.tick(time.Minute)
		s.Record(abs, []byte{byte(i)}, WhySave)
	}
	x := s.Load(abs)
	if len(x.Entries) != MaxEntries {
		t.Fatalf("%d 条，最多 %d", len(x.Entries), MaxEntries)
	}
	if b, _ := s.Content(abs, x.Entries[0]); len(b) != 1 || b[0] != 5 {
		t.Errorf("删的不是最早的：%v", b)
	}
	if n, _ := os.ReadDir(filepath.Join(s.Dir, Key(abs))); len(n) != MaxEntries+1 {
		t.Errorf("删掉的条目的内容文件还在：%d 个文件", len(n))
	}

	// 保留天数：old 的全都过期 → 目录删掉；abs 一部分过期
	old := filepath.Join(t.TempDir(), "old.txt")
	s.Record(old, []byte("很久以前"), WhySave)
	os.WriteFile(filepath.Join(s.Dir, Key(abs), "999"), []byte("没人引用"), 0o600)
	c.tick(31 * 24 * time.Hour)
	s.Record(abs, []byte("新的"), WhySave)
	n, err := s.Prune(0)
	if err != nil {
		t.Fatal(err)
	}
	if n != MaxEntries || len(s.Load(abs).Entries) != 1 {
		t.Errorf("过期删了 %d 条，剩 %d", n, len(s.Load(abs).Entries))
	}
	if _, err := os.Stat(filepath.Join(s.Dir, Key(old))); err == nil {
		t.Error("全过期的目录没删")
	}
	if _, err := os.Stat(filepath.Join(s.Dir, Key(abs), "999")); err == nil {
		t.Error("没被引用的文件没删")
	}

	// 总量（Limit 改小成 10 KB）：五个 3 KB 的，超了从最早的删，删到 9 KB
	s.ClearAll()
	s.Limit = 10 << 10
	var paths []string
	for i := range 5 {
		p := filepath.Join(t.TempDir(), "big.bin")
		c.tick(time.Second)
		s.Record(p, []byte(strings.Repeat(string(rune('a'+i)), 3<<10)), WhySave)
		paths = append(paths, p)
	}
	if n, _ := s.Prune(365); n != 2 {
		t.Errorf("超总量删了 %d 条，要 2", n)
	}
	if len(s.Load(paths[0]).Entries) != 0 || len(s.Load(paths[1]).Entries) != 0 || len(s.Load(paths[2]).Entries) != 1 {
		t.Error("超总量删的不是最早的")
	}

	// Deleted：路径没了的才列，最近的在前
	gone1, gone2 := filepath.Join(t.TempDir(), "删了.go"), filepath.Join(t.TempDir(), "也删了.go")
	s.Record(gone1, []byte("1"), WhySave)
	c.tick(time.Second)
	s.Record(gone2, []byte("2"), WhySave)
	keep := filepath.Join(t.TempDir(), "还在.go")
	os.WriteFile(keep, []byte("3"), 0o644)
	s.Record(keep, []byte("3"), WhySave)
	var got []string
	for _, x := range s.Deleted() {
		if x.Path == gone1 || x.Path == gone2 || x.Path == keep {
			got = append(got, filepath.Base(x.Path))
		}
	}
	if strings.Join(got, ",") != "也删了.go,删了.go" {
		t.Errorf("Deleted：%v", got)
	}
	if err := s.ClearAll(); err != nil || len(s.All()) != 0 {
		t.Errorf("ClearAll：%v，还有 %d", err, len(s.All()))
	}
}

// TestHistoryRename：改名把目录搬到新路径的 key 下、Path 改掉、追加改名条（内容是改名前最新的那份）；
// 新路径以前有记录就合起来；再改回去照样；删条目、清掉一个文件。
func TestHistoryRename(t *testing.T) {
	s, c := newStore(t)
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go")
	s.Record(a, []byte("a1"), WhySave)
	c.tick(time.Minute)
	s.Record(a, []byte("a2"), WhySave)
	c.tick(time.Minute)
	if err := s.Rename(a, b); err != nil {
		t.Fatal(err)
	}
	if x := s.Load(a); len(x.Entries) != 0 {
		t.Errorf("旧路径还有 %d 条", len(x.Entries))
	}
	x := s.Load(b)
	if whys(x) != "save,save,rename" || x.Path != b || x.Entries[2].From != a {
		t.Fatalf("改名后：%q %q %+v", whys(x), x.Path, x.Entries)
	}
	if body, _ := s.Content(b, x.Entries[2]); string(body) != "a2" {
		t.Errorf("改名条的内容 %q", body)
	}
	if err := s.Rename(filepath.Join(dir, "没记过.go"), a); err != nil || len(s.Load(a).Entries) != 0 {
		t.Error("没记过的改名不该动")
	}

	// 改到一个以前有记录的路径：合起来，按时间排
	c2 := filepath.Join(dir, "c.go")
	c.tick(time.Minute)
	s.Record(c2, []byte("c1"), WhySave)
	c.tick(time.Minute)
	if err := s.Rename(b, c2); err != nil {
		t.Fatal(err)
	}
	x = s.Load(c2)
	if whys(x) != "save,save,rename,save,rename" {
		t.Fatalf("合起来：%q", whys(x))
	}
	for i, want := range []string{"a1", "a2", "a2", "c1", "a2"} { // 最后那条改名是 b.go 的内容搬过来
		if body, _ := s.Content(c2, x.Entries[i]); string(body) != want {
			t.Errorf("第 %d 条内容 %q，要 %q", i, body, want)
		}
	}
	if len(s.All()) != 1 {
		t.Errorf("合起来以后还有 %d 个目录", len(s.All()))
	}

	// 删条目：c1 没有改名条指着，只删它；删 a2 时指着它的两条改名一起没了
	if err := s.Delete(c2, x.Entries[3].T); err != nil {
		t.Fatal(err)
	}
	x = s.Load(c2)
	if body, _ := s.Content(c2, x.Entries[3]); whys(x) != "save,save,rename,rename" || string(body) != "a2" {
		t.Errorf("删 c1 后：%q %q", whys(x), body)
	}
	s.Delete(c2, x.Entries[1].T)
	if x = s.Load(c2); whys(x) != "save" {
		t.Errorf("删 a2 后：%q", whys(x))
	}
	if err := s.Clear(c2); err != nil || len(s.Load(c2).Entries) != 0 {
		t.Errorf("Clear：%v", err)
	}

	// 目录改名：下面记过的文件各挪一次，旁边同前缀的目录不动
	d1, d2 := filepath.Join(dir, "pkg"), filepath.Join(dir, "lib")
	in1, in2, side := filepath.Join(d1, "x.go"), filepath.Join(d1, "sub", "y.go"), filepath.Join(dir, "pkg2", "z.go")
	for _, p := range []string{in1, in2, side} {
		c.tick(time.Minute)
		s.Record(p, []byte(p), WhySave)
	}
	if n, err := s.Move(d1, d2, true); n != 2 || err != nil {
		t.Errorf("目录改名挪了 %d 个：%v", n, err)
	}
	if x := s.Load(filepath.Join(d2, "sub", "y.go")); whys(x) != "save,rename" || len(s.Load(in2).Entries) != 0 || len(s.Load(side).Entries) != 1 {
		t.Errorf("目录改名后：%q", whys(x))
	}
	if n, _ := s.Move(filepath.Join(dir, "没记过"), d1, false); n != 0 {
		t.Error("没记过的文件改名不该挪")
	}
}

// TestPruneLetsSavesThrough：Prune 一个目录拿一次锁，不从头拿到尾：清理走到一半（两个目录之间）记一条，不用等它走完。
// 过期删、超总量删都是这样；目录的 Move、All 走遍目录时也一样。
func TestPruneLetsSavesThrough(t *testing.T) {
	s, c := newStore(t)
	s.Limit = 4 << 10
	dir := t.TempDir()
	for i := range 4 {
		c.tick(time.Second)
		s.Record(filepath.Join(dir, strconv.Itoa(i)+".txt"), []byte(strings.Repeat("x", 2<<10)), WhySave)
	}
	saved := filepath.Join(dir, "保存.txt")
	steps := 0
	s.between = func() {
		steps++
		done := make(chan error, 1)
		go func() { // 界面线程上的保存
			c := strconv.Itoa(steps)
			_, err := s.Record(saved, []byte(c), WhySave)
			done <- err
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("清理走着的时候保存等着它")
		}
	}
	n, err := s.Prune(365)
	if err != nil || n == 0 {
		t.Fatalf("Prune 删了 %d 条：%v", n, err)
	}
	if steps < 4 {
		t.Fatalf("走了 %d 步", steps)
	}
	if len(s.Load(saved).Entries) == 0 {
		t.Error("清理期间记的那条没了")
	}
	steps = 0
	s.All()
	s.Move(dir, filepath.Join(t.TempDir(), "挪走"), true)
	if steps == 0 {
		t.Error("All / Move 走遍目录时没让保存进来")
	}
}

// TestDue：记进来的内容过了总量上限的八分之一才说该清理，说过一次从头数。
func TestDue(t *testing.T) {
	s, c := newStore(t)
	s.Limit = 8 << 10
	abs := filepath.Join(t.TempDir(), "a.txt")
	s.Record(abs, []byte(strings.Repeat("a", 512)), WhySave)
	if s.Due() {
		t.Fatal("才记了 512 字节就说该清理")
	}
	c.tick(time.Minute)
	s.Record(abs, []byte(strings.Repeat("b", 600)), WhySave)
	if !s.Due() {
		t.Fatal("记了 1.1 KB（上限 8 KB）该清理了")
	}
	if s.Due() {
		t.Error("说过一次没从头数")
	}
}

// TestContentPathPruned：条目读出来以后被清理掉了，ContentPath 说不存在，不给一个打不开的路径。
func TestContentPathPruned(t *testing.T) {
	s, c := newStore(t)
	abs := filepath.Join(t.TempDir(), "a.txt")
	s.Record(abs, []byte("早先"), WhySave)
	e, _ := s.Load(abs).Latest()
	c.tick(40 * 24 * time.Hour)
	s.Record(abs, []byte("现在"), WhySave)
	if n, _ := s.Prune(30); n != 1 {
		t.Fatalf("清理了 %d 条", n)
	}
	if p, err := s.ContentPath(abs, e); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("清理掉的那条：%q %v", p, err)
	}
	if _, err := s.Content(abs, e); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Content：%v", err)
	}
}

// TestMoverOrder：排上的挪动按排的顺序做，后排的先跑起来也等前面的：a/ 改成 b/、b/x 改成 b/y，最后在 b/y 下。
func TestMoverOrder(t *testing.T) {
	s, _ := newStore(t)
	root := t.TempDir()
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	s.Record(filepath.Join(a, "x.go"), []byte("x"), WhySave)
	first := s.Mover(a, b, true)
	second := s.Mover(filepath.Join(b, "x.go"), filepath.Join(b, "y.go"), false)
	done := make(chan int, 1)
	go func() {
		n, _ := second()
		done <- n
	}()
	select {
	case <-done:
		t.Fatal("后排的没等前面的就挪了")
	case <-time.After(50 * time.Millisecond):
	}
	if n, err := first(); n != 1 || err != nil {
		t.Fatalf("第一次挪了 %d 个：%v", n, err)
	}
	if n := <-done; n != 1 {
		t.Fatalf("第二次挪了 %d 个", n)
	}
	if x := s.Load(filepath.Join(b, "y.go")); len(x.Entries) != 3 || x.Path != filepath.Join(b, "y.go") {
		t.Errorf("b/y.go：%+v", x)
	}
}

// TestHistoryHardening 覆盖关键数据安全与性能修复：
// 同路径 Rename 不删自己目录、48 位键碰撞保护、时钟回拨不覆写旧保存、Prune 不因瞬时 EACCES 删历史且无过期不重写 index、
// Prune.drop 按目录分组重写、BeforeWrite 跳过符号链接、并发 Content / Prune 无竞争。
func TestHistoryHardening(t *testing.T) {
	// 1. Rename(a, a)（od == nd）：不能把自己目录删光，原地追加 rename 记录并保留所有快照
	t.Run("RenameSameDir", func(t *testing.T) {
		s, c := newStore(t)
		p := filepath.Join(t.TempDir(), "same.go")
		s.Record(p, []byte("v1"), WhySave)
		c.tick(time.Minute)
		s.Record(p, []byte("v2"), WhySave)
		c.tick(time.Minute)
		if err := s.Rename(p, p); err != nil {
			t.Fatal(err)
		}
		x := s.Load(p)
		if whys(x) != "save,save,rename" || x.Path != p {
			t.Fatalf("同路径改名后：%q %q", whys(x), x.Path)
		}
		if b, err := s.Content(p, x.Entries[0]); err != nil || string(b) != "v1" {
			t.Errorf("v1 丢了：%q %v", b, err)
		}
		if b, err := s.Content(p, x.Entries[2]); err != nil || string(b) != "v2" {
			t.Errorf("rename 条内容丢了：%q %v", b, err)
		}
	})

	// 2. 48 位哈希碰撞保护：目录里 index.json 的 Path 是别的文件时，不能读、覆盖、清空或合并进去
	t.Run("KeyCollisionGuard", func(t *testing.T) {
		s, _ := newStore(t)
		victim := filepath.Join(t.TempDir(), "victim.go")
		other := filepath.Join(t.TempDir(), "other.go")
		dir := filepath.Join(s.Dir, Key(victim))
		os.MkdirAll(dir, 0o700)
		idx := Index{Path: "/some/completely/different/file.go", Entries: []Entry{{T: 1000, Size: 2, SHA: Sum([]byte("ok")), Why: WhySave}}}
		b, _ := json.Marshal(idx)
		os.WriteFile(filepath.Join(dir, indexName), b, 0o600)
		os.WriteFile(filepath.Join(dir, "1000"), []byte("ok"), 0o600)

		if x := s.Load(victim); len(x.Entries) != 0 || x.Path != victim {
			t.Errorf("碰撞时 Load 泄露了别的文件条目：%+v", x)
		}
		if _, err := s.Record(victim, []byte("new"), WhySave); !errors.Is(err, ErrKeyCollision) {
			t.Errorf("碰撞时 Record 应返回 ErrKeyCollision：%v", err)
		}
		if _, err := s.Content(victim, idx.Entries[0]); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("碰撞时 Content 应拒绝：%v", err)
		}
		if err := s.Clear(victim); !errors.Is(err, ErrKeyCollision) {
			t.Errorf("碰撞时 Clear 应拒绝：%v", err)
		}
		if err := s.Delete(victim, 1000); !errors.Is(err, ErrKeyCollision) {
			t.Errorf("碰撞时 Delete 应拒绝：%v", err)
		}
		// 确认原目录完好无损
		if _, err := os.Stat(filepath.Join(dir, "1000")); err != nil {
			t.Errorf("碰撞操作破坏了原文件快照：%v", err)
		}
		// Rename 到碰撞目标也应拒绝
		s.Record(other, []byte("o1"), WhySave)
		if err := s.Rename(other, victim); !errors.Is(err, ErrKeyCollision) {
			t.Errorf("Rename 到碰撞目标应返回 ErrKeyCollision：%v", err)
		}
	})

	// 3. 时钟回拨：不能把前一条保存当成 MergeWindow 内而覆写
	t.Run("BackwardClockJump", func(t *testing.T) {
		s, c := newStore(t)
		p := filepath.Join(t.TempDir(), "clock.go")
		s.Record(p, []byte("v1"), WhySave)
		c.tick(-5 * time.Second) // 时钟回拨 5 秒
		s.Record(p, []byte("v2"), WhySave)
		x := s.Load(p)
		if len(x.Entries) != 2 || x.Entries[1].T <= x.Entries[0].T {
			t.Fatalf("时钟回拨覆写了旧保存或时间戳未递增：%+v", x.Entries)
		}
		if b, _ := s.Content(p, x.Entries[0]); string(b) != "v1" {
			t.Errorf("旧保存内容被破坏：%q", b)
		}
	})

	// 4. Prune：不因瞬时 EACCES 删目录；损坏 JSON 会清；未过期目录不重写 index.json；超总量时同一目录批量删一次写回
	t.Run("PruneSafetyAndPerf", func(t *testing.T) {
		s, c := newStore(t)
		dir := t.TempDir()
		p1 := filepath.Join(dir, "keep.go")
		s.Record(p1, []byte("keep-body"), WhySave)
		idxPath := filepath.Join(s.Dir, Key(p1), indexName)
		oldTime := time.Now().Add(-time.Hour).Truncate(time.Second)
		os.Chtimes(idxPath, oldTime, oldTime)

		// 损坏 JSON 的目录应被清理
		badDir := filepath.Join(s.Dir, "deadbeef0000")
		os.MkdirAll(badDir, 0o700)
		os.WriteFile(filepath.Join(badDir, indexName), []byte("{corrupt"), 0o600)

		// EACCES 目录绝不能被删（非 root 运行时生效）
		p2 := filepath.Join(dir, "eacces.go")
		s.Record(p2, []byte("secret"), WhySave)
		idx2 := filepath.Join(s.Dir, Key(p2), indexName)
		if os.Geteuid() != 0 {
			if err := os.Chmod(idx2, 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(idx2, 0o600) })
		}

		if _, err := s.Prune(30); err != nil {
			t.Fatal(err)
		}
		// 没过期的 p1 不该被重写 index.json
		if fi, err := os.Stat(idxPath); err != nil || !fi.ModTime().Equal(oldTime) {
			t.Errorf("未过期目录被无故重写了 index.json：got=%v want=%v err=%v", fi.ModTime(), oldTime, err)
		}
		// 损坏 JSON 目录已清
		if _, err := os.Stat(badDir); !os.IsNotExist(err) {
			t.Error("损坏 JSON 目录未清理")
		}
		// EACCES 目录完好保留
		if os.Geteuid() != 0 {
			_ = os.Chmod(idx2, 0o600)
			if x := s.Load(p2); len(x.Entries) != 1 {
				t.Errorf("瞬时 EACCES 导致历史被删：%+v", x)
			}
		}

		// 同一文件多条超总量：drop 按目录分组删掉最早的几条
		s.ClearAll()
		s.Limit = 5 << 10
		multi := filepath.Join(dir, "multi.bin")
		for i := range 5 {
			c.tick(time.Minute)
			s.Record(multi, []byte(strings.Repeat(string(rune('a'+i)), 2<<10)), WhySave)
		}
		if n, err := s.Prune(365); err != nil || n != 3 {
			t.Fatalf("同目录批量 drop：删了 %d 条 (%v)，应删 3 条", n, err)
		}
		if x := s.Load(multi); len(x.Entries) != 2 {
			t.Errorf("同目录批量 drop 后剩 %d 条，应剩 2 条", len(x.Entries))
		}
	})

	// 5. BeforeWrite 跳过符号链接
	t.Run("BeforeWriteSkipsSymlink", func(t *testing.T) {
		s, _ := newStore(t)
		dir := t.TempDir()
		real := filepath.Join(dir, "real.txt")
		link := filepath.Join(dir, "link.txt")
		os.WriteFile(real, []byte("hello"), 0o644)
		if err := os.Symlink(real, link); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.BeforeWrite(link); err != nil || ok {
			t.Errorf("BeforeWrite 不该记录符号链接：ok=%v err=%v", ok, err)
		}
	})

	// 6. 并发 Content / Record / Prune 无数据竞争
	t.Run("ConcurrentContentAndPrune", func(t *testing.T) {
		s, _ := newStore(t)
		s.Now = time.Now
		s.Limit = 2 << 10
		p := filepath.Join(t.TempDir(), "race.txt")
		s.Record(p, []byte("init"), WhySave)
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			for i := range 30 {
				_, _ = s.Record(p, []byte(strings.Repeat("x", 100+i)), WhySave)
			}
		}()
		go func() {
			defer wg.Done()
			for range 30 {
				x := s.Load(p)
				for _, e := range x.Entries {
					_, _ = s.Content(p, e)
				}
			}
		}()
		go func() {
			defer wg.Done()
			for range 15 {
				_, _ = s.Prune(30)
			}
		}()
		wg.Wait()
	})
}

// TestIndexCodecEquivalence 验证无反射 marshalIndex / unmarshalIndex 与 encoding/json 完全等价：
// 包括 Unicode、引号、反斜杠、控制字符、HTML 字符、非法 UTF-8、极值整数、超 MaxEntries 条目、非标准 JSON 及损坏 JSON。
func TestIndexCodecEquivalence(t *testing.T) {
	// 构造含所有控制字符（0x00..0x1f）及 DEL（0x7f）的路径
	var ctrl strings.Builder
	ctrl.WriteString("/tmp/")
	for b := byte(0); b < 0x20; b++ {
		ctrl.WriteByte(b)
	}
	ctrl.WriteString(`"quote"\backslash<tag>&amp;`)
	ctrl.WriteByte(0x7f)
	ctrl.WriteString("\u2028\u2029中文🚀.go")

	many := make([]Entry, MaxEntries+15)
	for i := range many {
		many[i] = Entry{
			T:    1762000000000 + int64(i)*1000,
			Size: int64(i * 17),
			SHA:  strconv.FormatInt(int64(i+1000000), 16),
			Why:  WhySave,
		}
		if i%10 == 0 {
			many[i].Why = WhyRename
			many[i].From = `C:\Users\dev\old_` + strconv.Itoa(i) + ".go"
		}
	}

	cases := []struct {
		name string
		idx  Index
	}{
		{"Zero", Index{}},
		{"EmptyEntriesSlice", Index{Path: "/a/b.go", Entries: []Entry{}}},
		{"Normal50", makeBenchIndex50()},
		{"ControlAndUnicode", Index{
			Path: ctrl.String(),
			Entries: []Entry{
				{T: 0, Size: 0, SHA: "", Why: ""},
				{T: 1, Size: 42, SHA: "0123456789abcdef", Why: WhyDisk},
				{T: 2, Size: 42, SHA: "0123456789abcdef", Why: WhyRestore},
				{T: 3, Size: 42, SHA: "0123456789abcdef", Why: WhyRefactor},
				{T: 4, Size: 42, SHA: "0123456789abcdef", Why: WhyRename, From: ctrl.String()},
				{T: 5, Size: 42, SHA: `a"b\c`, Why: "custom"},
			},
		}},
		{"WindowsPath", Index{
			Path: `C:\Users\Alice\Code\proj\main.go`,
			Entries: []Entry{
				{T: 1762000000123, Size: 1024, SHA: "deadbeef00112233", Why: WhySave},
				{T: 1762000000456, Size: 1024, SHA: "deadbeef00112233", Why: WhyRename, From: `C:\Users\Alice\Code\proj\old.go`},
			},
		}},
		{"InvalidUTF8", Index{
			Path: "/tmp/bad\xff\xfeutf8.go",
			Entries: []Entry{
				{T: 100, Size: 5, SHA: "abc", Why: WhySave, From: "/old/\x80\x81"},
			},
		}},
		{"ExtremeInts", Index{
			Path: "/extreme.go",
			Entries: []Entry{
				{T: math.MinInt64, Size: -1, SHA: "a", Why: WhySave},
				{T: 0, Size: 0, SHA: "b", Why: WhyDisk},
				{T: math.MaxInt64, Size: math.MaxInt64, SHA: "c", Why: WhyRestore},
			},
		}},
		{"OverMaxEntries", Index{Path: "/many.go", Entries: many}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantBytes, err := json.Marshal(tc.idx)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			gotBytes := marshalIndex(tc.idx)
			if !bytes.Equal(gotBytes, wantBytes) {
				t.Fatalf("marshalIndex 与 json.Marshal 不一致:\ngot:  %s\nwant: %s", gotBytes, wantBytes)
			}
			var wantIdx Index
			if err := json.Unmarshal(wantBytes, &wantIdx); err != nil {
				t.Fatalf("json.Unmarshal: %v", err)
			}
			gotIdx, err := unmarshalIndex(gotBytes)
			if err != nil {
				t.Fatalf("unmarshalIndex: %v", err)
			}
			if !reflect.DeepEqual(gotIdx, wantIdx) {
				t.Fatalf("unmarshalIndex 与 json.Unmarshal 不一致:\ngot:  %+v\nwant: %+v", gotIdx, wantIdx)
			}
		})
	}

	// 非标准但合法的 JSON：必须透明回退并得到与 encoding/json 完全一致的结果
	nonCanonical := []string{
		`{ "path" : "/pretty/a.go" , "entries" : [ { "t" : 10 , "size" : 2 , "sha" : "aa" , "why" : "save" } ] }` + "\n",
		`{"entries":[{"why":"disk","sha":"bb","size":3,"t":20,"extra":123}],"path":"/reordered.go","future":true}`,
		`{"path":"\u4e2d\u6587.go","entries":[{"t":30,"size":4,"sha":"cc","why":"rename","from":"\u65e7.go"}]}`,
		`{"path":"/neg.go","entries":[{"t":-5,"size":0,"sha":"dd","why":"save"}]}`,
	}
	for i, raw := range nonCanonical {
		var want Index
		if err := json.Unmarshal([]byte(raw), &want); err != nil {
			t.Fatalf("case %d json.Unmarshal: %v", i, err)
		}
		got, err := unmarshalIndex([]byte(raw))
		if err != nil {
			t.Fatalf("case %d unmarshalIndex: %v", i, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("case %d mismatch:\ngot:  %+v\nwant: %+v", i, got, want)
		}
	}

	// 损坏 / 截断 / 类型错误的 JSON：必须报错且 isCorruptOrMissing 为真
	corrupt := []string{
		``,
		`{`,
		`{"path":"/a.go"`,
		`{"path":"/a.go","entries":[`,
		`{"path":"/a.go","entries":[{"t":01,"size":1,"sha":"a","why":"save"}]}`,
		`{"path":"/a.go","entries":[{"t":"bad","size":1,"sha":"a","why":"save"}]}`,
		`{"path":"/a.go","entries":[{"t":1e3,"size":1,"sha":"a","why":"save"}]}`,
		`{"path":"/a.go","entries":[]}trailing`,
		"{\"path\":\"/a\x00b\",\"entries\":[]}",
		`{"path":"/a.go","entries":[{"t":1,"size":1,"sha":"a","why":"save",}]}`,
	}
	for i, raw := range corrupt {
		_, err := unmarshalIndex([]byte(raw))
		if err == nil {
			t.Errorf("corrupt %d (%q) 应报错", i, raw)
			continue
		}
		if !isCorruptOrMissing(err) {
			t.Errorf("corrupt %d (%q) 错误 %T(%v) 不满足 isCorruptOrMissing", i, raw, err, err)
		}
	}
}

func TestReadIndexPathAndParsePosInt64(t *testing.T) {
	pathCases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{`{"path":"/a/b.go","entries":[]}`, "/a/b.go", true},
		{`{"path":"/Users/中文/a \"b\".go","entries":null}`, `/Users/中文/a "b".go`, true},
		{`{"path":"C:\\Users\\dev\\a.go","entries":[]}`, `C:\Users\dev\a.go`, true},
		{`{"entries":[],"path":"/reordered.go"}`, "/reordered.go", true},
		{"  {\n  \"path\": \"/pretty.go\",\n  \"entries\": []\n}\n", "/pretty.go", true},
		{`{"path":"\u4e2d\u6587.go","entries":[]}`, "中文.go", true},
		{`{"path":"","entries":[]}`, "", false},
		{`{"entries":[]}`, "", false},
		{`{"path":"/truncated`, "", false},
		{`{corrupt`, "", false},
	}
	for _, tc := range pathCases {
		got, ok := readIndexPath([]byte(tc.raw))
		if ok != tc.ok || got != tc.want {
			t.Errorf("readIndexPath(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}

	intCases := []struct {
		s    string
		want int64
		ok   bool
	}{
		{"0", 0, true},
		{"1", 1, true},
		{"1762000000000", 1762000000000, true},
		{strconv.FormatInt(math.MaxInt64, 10), math.MaxInt64, true},
		{"", 0, false},
		{"00", 0, false},
		{"0123", 0, false},
		{"+1", 0, false},
		{"-1", 0, false},
		{"123a", 0, false},
		{"index.json", 0, false},
		{"9223372036854775808", 0, false},
		{"99999999999999999999", 0, false},
	}
	for _, tc := range intCases {
		got, ok := parsePosInt64(tc.s)
		if ok != tc.ok || got != tc.want {
			t.Errorf("parsePosInt64(%q) = (%d, %v), want (%d, %v)", tc.s, got, ok, tc.want, tc.ok)
		}
	}
}

func TestRecordEntriesAndPermissions(t *testing.T) {
	s, c := newStore(t)
	abs := filepath.Join(t.TempDir(), "entry.go")

	// 1. 首次写入返回完整条目列表且 ok=true
	es, ok, err := s.RecordEntries(abs, []byte("v1"), WhySave)
	if err != nil || !ok || len(es) != 1 || es[0].Why != WhySave {
		t.Fatalf("首次 RecordEntries: es=%+v ok=%v err=%v", es, ok, err)
	}
	if !reflect.DeepEqual(es, s.Load(abs).Entries) {
		t.Errorf("首次返回条目与 Load 不一致")
	}

	// 验证 writeAtomic 去掉冗余 Chmod 后在 Unix 上仍是 0600 权限
	if runtime.GOOS != "windows" {
		dir := filepath.Join(s.Dir, Key(abs))
		for _, name := range []string{indexName, strconv.FormatInt(es[0].T, 10)} {
			fi, err := os.Stat(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if perm := fi.Mode().Perm(); perm != 0o600 {
				t.Errorf("%s 权限 = %#o, want 0600", name, perm)
			}
		}
	}

	// 2. 内容相同：ok=false，但仍返回当前条目列表（无需调用方再 Load）
	c.tick(2 * time.Second)
	es2, ok, err := s.RecordEntries(abs, []byte("v1"), WhySave)
	if err != nil || ok || !reflect.DeepEqual(es2, es) {
		t.Fatalf("重复内容 RecordEntries: es=%+v ok=%v err=%v", es2, ok, err)
	}

	// 3. MergeWindow 内替换：返回合并后的条目列表（距第 1 条共 4 秒 < 10 秒）
	c.tick(2 * time.Second)
	es3, ok, err := s.RecordEntries(abs, []byte("v2"), WhySave)
	if err != nil || !ok || len(es3) != 1 || es3[0].SHA != Sum([]byte("v2")) {
		t.Fatalf("合并保存 RecordEntries: es=%+v ok=%v err=%v", es3, ok, err)
	}
	if !reflect.DeepEqual(es3, s.Load(abs).Entries) {
		t.Errorf("合并后返回条目与 Load 不一致")
	}

	// 4. 隔久了追加：返回 2 条
	c.tick(time.Minute)
	es4, ok, err := s.RecordEntries(abs, []byte("v3"), WhySave)
	if err != nil || !ok || len(es4) != 2 {
		t.Fatalf("追加保存 RecordEntries: es=%+v ok=%v err=%v", es4, ok, err)
	}

	// 5. 超过 MaxSnapshot：返回 (nil, false, nil)
	esBig, ok, err := s.RecordEntries(abs, make([]byte, MaxSnapshot+1), WhySave)
	if err != nil || ok || esBig != nil {
		t.Fatalf("超大文件 RecordEntries: es=%+v ok=%v err=%v", esBig, ok, err)
	}

	// 6. 碰撞目录：返回 (nil, false, ErrKeyCollision)
	victim := filepath.Join(t.TempDir(), "col.go")
	vdir := filepath.Join(s.Dir, Key(victim))
	os.MkdirAll(vdir, 0o700)
	os.WriteFile(filepath.Join(vdir, indexName), marshalIndex(Index{
		Path:    "/someone/else.go",
		Entries: []Entry{{T: 1, Size: 1, SHA: "aa", Why: WhySave}},
	}), 0o600)
	esCol, ok, err := s.RecordEntries(victim, []byte("x"), WhySave)
	if !errors.Is(err, ErrKeyCollision) || ok || esCol != nil {
		t.Fatalf("碰撞 RecordEntries: es=%+v ok=%v err=%v", esCol, ok, err)
	}
}

func TestDeletedAndMoveEdgeCases(t *testing.T) {
	s, c := newStore(t)
	root := t.TempDir()

	// 1. 超过 512 字节的长路径（触发 readDirPath 续读分支）
	longSub := filepath.Join(root, strings.Repeat("d/", 260))
	longMissing := filepath.Join(longSub, "missing_long.go")
	s.Record(longMissing, []byte("long"), WhySave)

	// 2. 非标准格式（键重排 + 缩进）的已删文件 index.json
	c.tick(time.Second)
	prettyMissing := filepath.Join(root, "pretty_missing.go")
	prettyDir := filepath.Join(s.Dir, Key(prettyMissing))
	os.MkdirAll(prettyDir, 0o700)
	prettyRaw := "{\n  \"entries\": [{\"t\": " + strconv.FormatInt(c.now().UnixMilli(), 10) + ", \"size\": 2, \"sha\": \"11\", \"why\": \"save\"}],\n  \"path\": " + strconv.Quote(prettyMissing) + "\n}\n"
	os.WriteFile(filepath.Join(prettyDir, indexName), []byte(prettyRaw), 0o600)

	// 3. 空条目与损坏 JSON（虽指向不存在路径，绝不能进 Deleted）
	emptyDir := filepath.Join(s.Dir, "000000000001")
	os.MkdirAll(emptyDir, 0o700)
	os.WriteFile(filepath.Join(emptyDir, indexName), []byte(`{"path":"`+filepath.Join(root, "empty.go")+`","entries":[]}`), 0o600)
	corruptDir := filepath.Join(s.Dir, "000000000002")
	os.MkdirAll(corruptDir, 0o700)
	os.WriteFile(filepath.Join(corruptDir, indexName), []byte(`{"path":"`+filepath.Join(root, "bad.go")+`","entries":[broken`), 0o600)

	// 4. 磁盘上存在的普通文件，以及悬空符号链接（Lstat 成功，不算已删）
	exist := filepath.Join(root, "exist.go")
	os.WriteFile(exist, []byte("ok"), 0o644)
	s.Record(exist, []byte("ok"), WhySave)
	brokenLink := filepath.Join(root, "broken.link")
	if err := os.Symlink(filepath.Join(root, "no_target"), brokenLink); err == nil {
		c.tick(time.Second)
		s.Record(brokenLink, []byte("lnk"), WhySave)
	}

	got := s.Deleted()
	if len(got) != 2 || got[0].Path != prettyMissing || got[1].Path != longMissing {
		t.Fatalf("Deleted 结果不对: got=%+v", got)
	}

	// 5. Move(dir=true) 跳过空条目/损坏 JSON，正确挪动非标准格式 index.json 下的文件
	dirOld := filepath.Join(root, "moved_old")
	dirNew := filepath.Join(root, "moved_new")
	fPretty := filepath.Join(dirOld, "a.go")
	fpDir := filepath.Join(s.Dir, Key(fPretty))
	os.MkdirAll(fpDir, 0o700)
	t0 := c.now().UnixMilli()
	os.WriteFile(filepath.Join(fpDir, strconv.FormatInt(t0, 10)), []byte("body"), 0o600)
	os.WriteFile(filepath.Join(fpDir, indexName), []byte("{\n  \"entries\": [{\"t\": "+strconv.FormatInt(t0, 10)+", \"size\": 4, \"sha\": \""+Sum([]byte("body"))+"\", \"why\": \"save\"}],\n  \"path\": "+strconv.Quote(fPretty)+"\n}"), 0o600)
	// 同前缀但空条目的不计入挪动
	emptyInDir := filepath.Join(s.Dir, "000000000003")
	os.MkdirAll(emptyInDir, 0o700)
	os.WriteFile(filepath.Join(emptyInDir, indexName), []byte(`{"path":`+strconv.Quote(filepath.Join(dirOld, "empty.go"))+`,"entries":[]}`), 0o600)

	if n, err := s.Move(dirOld, dirNew, true); n != 1 || err != nil {
		t.Fatalf("Move(dir=true): n=%d err=%v", n, err)
	}
	if x := s.Load(filepath.Join(dirNew, "a.go")); whys(x) != "save,rename" {
		t.Errorf("Move(dir=true) 后新路径条目: %q", whys(x))
	}

	// 6. Rename 合并同毫秒时间戳冲突（批量验证 O(E) 去重）
	r1, r2 := filepath.Join(root, "r1.go"), filepath.Join(root, "r2.go")
	s2, c2 := newStore(t)
	base := c2.now()
	for i := range 10 {
		c2.t = base.Add(time.Duration(i) * time.Minute)
		s2.Record(r1, []byte("r1-"+strconv.Itoa(i)), WhySave)
		s2.Record(r2, []byte("r2-"+strconv.Itoa(i)), WhySave)
	}
	c2.t = base.Add(20 * time.Minute)
	if n, err := s2.Move(r1, r2, false); n != 1 || err != nil {
		t.Fatalf("Move(dir=false) 合并冲突: n=%d err=%v", n, err)
	}
	merged := s2.Load(r2)
	if len(merged.Entries) != 21 {
		t.Fatalf("合并后应有 21 条，实际 %d", len(merged.Entries))
	}
	for i := 1; i < len(merged.Entries); i++ {
		if merged.Entries[i].T <= merged.Entries[i-1].T {
			t.Fatalf("合并后时间戳未严格递增: %+v", merged.Entries)
		}
	}
	for i, e := range merged.Entries {
		if _, err := s2.Content(r2, e); err != nil {
			t.Errorf("合并后第 %d 条内容丢失: %v", i, err)
		}
	}

	// 7. Prune 清理非规范数字文件名（如 "0123"）而保留合法快照
	s3, _ := newStore(t)
	p := filepath.Join(root, "orphan.go")
	s3.Record(p, []byte("ok"), WhySave)
	e0 := s3.Load(p).Entries[0]
	pdir := filepath.Join(s3.Dir, Key(p))
	os.WriteFile(filepath.Join(pdir, "0"+strconv.FormatInt(e0.T, 10)), []byte("leading-zero"), 0o600)
	os.WriteFile(filepath.Join(pdir, "index.json.123.tmp"), []byte("tmp"), 0o600)
	if _, err := s3.Prune(30); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(pdir, "0"+strconv.FormatInt(e0.T, 10))); !os.IsNotExist(err) {
		t.Error("前导零孤儿文件未清理")
	}
	if _, err := os.Stat(filepath.Join(pdir, "index.json.123.tmp")); !os.IsNotExist(err) {
		t.Error("临时文件未清理")
	}
	if b, err := s3.Content(p, e0); err != nil || string(b) != "ok" {
		t.Errorf("合法快照被误删: %q %v", b, err)
	}
}

// Rename 出错时两边的历史都还在：目标 index 一时读不出来（EACCES）不删目标的历史；
// 合并途中某个内容文件挪不过去，old 一条不少、new 里不留没人引用的文件。
func TestRenameKeepsHistoryOnError(t *testing.T) {
	t.Run("TargetIndexUnreadable", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root 读得了 0000 的文件")
		}
		s, c := newStore(t)
		dir := t.TempDir()
		a, b := filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go")
		s.Record(a, []byte("a1"), WhySave)
		c.tick(time.Minute)
		s.Record(b, []byte("b1"), WhySave)
		idx := filepath.Join(s.Dir, Key(b), indexName)
		if err := os.Chmod(idx, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(idx, 0o600) })
		if err := s.Rename(a, b); err == nil {
			t.Error("目标 index 读不出来时 Rename 该报错")
		}
		os.Chmod(idx, 0o600)
		if x := s.Load(b); len(x.Entries) != 1 {
			t.Fatalf("目标的历史被删了：%+v", x)
		}
		if body, err := s.Content(b, s.Load(b).Entries[0]); err != nil || string(body) != "b1" {
			t.Errorf("目标的内容 %q %v", body, err)
		}
		if x := s.Load(a); len(x.Entries) != 1 {
			t.Errorf("old 的历史该原样留着：%+v", x)
		}
	})

	t.Run("MergeFailsMidway", func(t *testing.T) {
		s, c := newStore(t)
		dir := t.TempDir()
		a, b := filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go")
		for _, body := range []string{"a1", "a2", "a3"} {
			s.Record(a, []byte(body), WhySave)
			c.tick(time.Minute)
		}
		s.Record(b, []byte("b1"), WhySave)
		c.tick(time.Minute)
		xa := s.Load(a)
		// 第三份内容文件不见了：合并挪到它时失败
		os.Remove(filepath.Join(s.Dir, Key(a), strconv.FormatInt(xa.Entries[2].T, 10)))
		if err := s.Rename(a, b); err == nil {
			t.Fatal("内容文件不见了，合并该报错")
		}
		for i, want := range []string{"a1", "a2"} {
			if body, err := s.Content(a, s.Load(a).Entries[i]); err != nil || string(body) != want {
				t.Errorf("old 第 %d 条取不到了：%q %v", i, body, err)
			}
		}
		ents, _ := os.ReadDir(filepath.Join(s.Dir, Key(b)))
		if len(ents) != 2 { // index.json + b1
			var names []string
			for _, e := range ents {
				names = append(names, e.Name())
			}
			t.Errorf("new 的目录里留下了没人引用的文件：%v", names)
		}
	})
}
