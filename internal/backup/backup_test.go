package backup

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func put(t *testing.T, s *Store, ws, path, text string, at int64) {
	t.Helper()
	if err := s.Put(Copy{Head: Head{Ws: ws, Path: path, At: at, Mtime: 5, Size: 7, Enc: "UTF-8"}, Text: text}, s.Next()); err != nil {
		t.Fatal(err)
	}
}

// 写进去的原样读回来，两个工作区里的同一个文件各是各的；只有自己能读。
func TestRoundTrip(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "backup"))
	put(t, s, "/w1", "/r/a.txt", "一\r\n二\n", 2)
	put(t, s, "/w2", "/r/a.txt", "别的", 1)
	put(t, s, "/w1", "/r/b.txt", "", 1)
	c, ok := s.Get("/w1", "/r/a.txt")
	if !ok || c.Text != "一\r\n二\n" || !c.ModTime().Equal(time.Unix(0, 5)) || c.Size != 7 {
		t.Fatalf("读回来的不对：%v %+v", ok, c)
	}
	if c, ok := s.Get("/w1", "/r/b.txt"); !ok || c.Text != "" {
		t.Fatalf("空的也是一份：%v %q", ok, c.Text)
	}
	if hs := s.List("/w1"); len(hs) != 2 || hs[0].Path != "/r/b.txt" || hs[1].Path != "/r/a.txt" {
		t.Fatalf("List 该按时间：%+v", hs)
	}
	fi, err := os.Stat(filepath.Join(s.Dir, Key("/w1", "/r/a.txt")))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("权限位 %v %v", fi.Mode(), err)
	}
	if !s.Has("/w1", "/r/a.txt") || s.Has("/w3", "/r/a.txt") {
		t.Fatal("Has 不对")
	}
}

// 后台做得有先有后：号旧的写不盖掉新的，也不把删掉的写回来。
func TestOrder(t *testing.T) {
	s := New(t.TempDir())
	old, newer := s.Next(), s.Next()
	c := Copy{Head: Head{Path: "/a"}, Text: "新"}
	if err := s.Put(c, newer); err != nil {
		t.Fatal(err)
	}
	c.Text = "旧"
	_ = s.Put(c, old)
	if got, _ := s.Get("", "/a"); got.Text != "新" {
		t.Fatalf("旧的盖掉了新的：%q", got.Text)
	}
	late := s.Next()
	if err := s.Drop("", "/a", s.Next()); err != nil {
		t.Fatal(err)
	}
	_ = s.Put(c, late)
	if s.Has("", "/a") {
		t.Fatal("删掉的又写回来了")
	}
	if err := s.Drop("", "/a", s.Next()); err != nil {
		t.Fatalf("没有的也能删：%v", err)
	}
}

// 写坏了、被改过、截断了的不当数，也不删。
func TestBroken(t *testing.T) {
	s := New(t.TempDir())
	put(t, s, "", "/a", "abc", 1)
	name := filepath.Join(s.Dir, Key("", "/a"))
	data, _ := os.ReadFile(name)
	for _, bad := range [][]byte{data[:len(data)-1], []byte("{"), nil, append(data[:len(data):len(data)], 'x')} {
		if err := os.WriteFile(name, bad, 0o600); err != nil {
			t.Fatal(err)
		}
		if c, ok := s.Get("", "/a"); ok {
			t.Fatalf("坏的也读出来了：%q", c.Text)
		}
		if _, err := os.Stat(name); err != nil {
			t.Fatal("坏的不该删")
		}
	}
	if New(filepath.Join(t.TempDir(), "none")).List("") != nil {
		t.Fatal("没有目录就是没有")
	}
}
