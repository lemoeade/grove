package peer

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

// 自己连自己的 unix 套接字放行，不是 unix 套接字的不放行。
func TestCheck(t *testing.T) {
	dir, err := os.MkdirTemp("", "peer") // t.TempDir() 在 macOS 上太长，套接字路径超过 104 字节
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	client, err := net.Dial("unix", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if err := Check(server); err != nil {
		t.Errorf("同一个用户的连接：%v", err)
	}

	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	if Check(c1) == nil {
		t.Error("不是 unix 套接字的放行了")
	}
}
