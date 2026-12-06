package app

import (
	"bufio"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// TestImageProxy：网上的图片照代理走（以前用默认 Transport 时 HTTPS_PROXY 有效，换了自己的 Transport 不能丢），
// 代理在 127.0.0.1 上也连得上；但目标本身是本机地址的照拦，不走代理时本机地址也照拦。
func TestImageProxy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var mu sync.Mutex
	var seen []string
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				req, err := http.ReadRequest(bufio.NewReader(c))
				if err != nil {
					return
				}
				mu.Lock()
				seen = append(seen, req.Method+" "+req.Host)
				mu.Unlock()
				c.Write([]byte("HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n"))
			}(c)
		}
	}()
	pu, _ := url.Parse("http://" + ln.Addr().String())
	proxy := func(*http.Request) (*url.URL, error) { return pu, nil }
	client := newImageClient(proxy)

	// 本机解析不出来的主机交给代理：代理收到 CONNECT
	if _, err := fetchImageWith(client, proxy, "https://img.example.invalid/a.png"); err == nil {
		t.Fatal("假代理回 502，应报错")
	}
	mu.Lock()
	got := strings.Join(seen, ",")
	mu.Unlock()
	if got != "CONNECT img.example.invalid:443" {
		t.Fatalf("请求没走代理：%q", got)
	}

	// 目标是本机地址：走代理也拦，代理收不到
	if _, err := fetchImageWith(client, proxy, "https://127.0.0.1/a.png"); err == nil || !strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("本机目标应被拦：%v", err)
	}
	// 不走代理：直连本机（就算正好是代理的端口）照拦
	direct := newImageClient(func(*http.Request) (*url.URL, error) { return nil, nil })
	noProxy := func(*http.Request) (*url.URL, error) { return nil, nil }
	if _, err := fetchImageWith(direct, noProxy, "https://"+ln.Addr().String()+"/a.png"); err == nil || !strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("直连本机应被拦：%v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 {
		t.Fatalf("被拦的请求不该连到代理：%v", seen)
	}
}
