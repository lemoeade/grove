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
	if _, err := fetchImageWith(client, "https://img.example.invalid/a.png"); err == nil {
		t.Fatal("假代理回 502，应报错")
	}
	mu.Lock()
	got := strings.Join(seen, ",")
	mu.Unlock()
	if got != "CONNECT img.example.invalid:443" {
		t.Fatalf("请求没走代理：%q", got)
	}

	// 目标是本机地址：走代理也拦，代理收不到
	if _, err := fetchImageWith(client, "https://127.0.0.1/a.png"); err == nil || !strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("本机目标应被拦：%v", err)
	}
	// 不走代理：直连本机（就算正好是代理的端口）照拦
	direct := newImageClient(func(*http.Request) (*url.URL, error) { return nil, nil })
	if _, err := fetchImageWith(direct, "https://"+ln.Addr().String()+"/a.png"); err == nil || !strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("直连本机应被拦：%v", err)
	}
	mu.Lock()
	if len(seen) != 1 {
		t.Fatalf("被拦的请求不该连到代理：%v", seen)
	}
	mu.Unlock()

	// 头一跳不走代理（NO_PROXY 里的）、重定向到要走代理的：第二跳照样连得上代理；反过来重定向到代理自己的地址的照拦
	some := func(r *http.Request) (*url.URL, error) {
		if strings.HasSuffix(r.URL.Host, ".invalid") {
			return pu, nil
		}
		return nil, nil
	}
	to := "https://img2.example.invalid/a.png"
	client = newImageClient(some)
	real := client.Transport
	client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if !strings.HasPrefix(r.URL.Host, "first.") {
			return real.RoundTrip(r)
		}
		if _, err := real.(*http.Transport).Proxy(r); err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {to}}, Body: http.NoBody, Request: r}, nil
	})
	if _, err := fetchImageWith(client, "https://first.corp/a.png"); err == nil || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("重定向以后连不上代理：%v", err)
	}
	for _, to = range []string{"https://" + ln.Addr().String() + "/", "https://１２７.0.0.1:" + pu.Port() + "/"} {
		if _, err := fetchImageWith(client, "https://first.invalid/a.png"); err == nil || !strings.Contains(err.Error(), "127.0.0.1") {
			t.Errorf("重定向到代理自己的地址 %s 应被拦：%v", to, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[1] != "CONNECT img2.example.invalid:443" {
		t.Errorf("代理收到 %v", seen)
	}
}

// roundTrip 是写成函数的 http.RoundTripper。
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// proxyConfig：没设 HTTPS_PROXY 时用 ALL_PROXY（SOCKS 也行），NO_PROXY 照样排除；HTTPS_PROXY 设了以它为准。
func TestImageProxyEnv(t *testing.T) {
	target, _ := url.Parse("https://img.example.com/a.png")
	near, _ := url.Parse("https://intra.corp/a.png")
	cases := []struct {
		env        map[string]string
		want, near string
	}{
		{map[string]string{"ALL_PROXY": "socks5://127.0.0.1:7890"}, "socks5://127.0.0.1:7890", "socks5://127.0.0.1:7890"},
		{map[string]string{"all_proxy": "socks5h://127.0.0.1:7890", "NO_PROXY": "corp"}, "socks5h://127.0.0.1:7890", ""},
		{map[string]string{"HTTPS_PROXY": "http://127.0.0.1:8080", "ALL_PROXY": "socks5://127.0.0.1:7890"}, "http://127.0.0.1:8080", "http://127.0.0.1:8080"},
		{map[string]string{}, "", ""},
	}
	for _, c := range cases {
		f := proxyConfig(func(k string) string { return c.env[k] }).ProxyFunc()
		for _, tc := range []struct {
			u    *url.URL
			want string
		}{{target, c.want}, {near, c.near}} {
			got, err := f(tc.u)
			s := ""
			if got != nil {
				s = got.String()
			}
			if err != nil || s != tc.want {
				t.Errorf("%v：%s 走 %q（%v），要 %q", c.env, tc.u.Host, s, err, tc.want)
			}
		}
	}
}
