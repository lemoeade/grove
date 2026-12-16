package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/lemoeade/grove/internal/i18n"
	"golang.org/x/net/http/httpproxy"
)

// 这个文件取 Markdown 预览里网上的图片：只读 https，不碰本机和链路本地的地址（直连、走代理、重定向都核对），照环境变量走代理。

// isSafeImageIP 报告图片可以连的地址：拦本机回环、链路本地（含云主机的 169.254.169.254 元数据）、多播、未指定和保留段
// （含 IPv4 映射的 IPv6），防 README 里的图片去碰本机上的服务。内网（10/8、172.16/12、192.168/16、fc00::/7）和
// 100.64/10（运营商 NAT、Tailscale）放行：公司 GitLab / Gitea、tailnet 上的图片是正常用法，预览只读图片、不带 Cookie。
func isSafeImageIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	if ip.Is4() {
		b := ip.As4()
		if b[0] == 0 || b[0] >= 240 {
			return false
		}
	}
	return true
}

// checkImageHost 解析 host 并核对全部地址都能连（isSafeImageIP），返回解析出的地址。
func checkImageHost(ctx context.Context, host string) ([]netip.Addr, error) {
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, errors.New(i18n.Tf("%s 解析不出地址", host))
	}
	for _, ip := range ips {
		if !isSafeImageIP(ip) {
			return nil, errors.New(i18n.Tf("不连本机或链路本地地址 %s", ip.Unmap()))
		}
	}
	return ips, nil
}

// imgProxyKey 是图片请求 ctx 里记的这次走的代理地址（host:port）：safeDialContext 连的正是它时不按图片地址的规矩拦
// （代理多半在 127.0.0.1 上），别的连接照拦。
type imgProxyKey struct{}

// checkedProxy 包一层 proxy（平常是 imageProxy：HTTPS_PROXY / ALL_PROXY / NO_PROXY）：
// 走代理时目标由代理去连，这里先在本机解析一次目标主机核对地址；本机解析不出来（只有代理那边解析得了）的交给代理。
func checkedProxy(proxy func(*http.Request) (*url.URL, error)) func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		u, err := proxy(req)
		if err != nil || u == nil {
			return u, err
		}
		host := req.URL.Hostname()
		if ip, perr := netip.ParseAddr(host); perr == nil {
			if !isSafeImageIP(ip) {
				return nil, errors.New(i18n.Tf("不连本机或链路本地地址 %s", ip.Unmap()))
			}
		} else if _, herr := checkImageHost(req.Context(), host); herr != nil {
			var dnsErr *net.DNSError
			if !errors.As(herr, &dnsErr) {
				return nil, herr
			}
		}
		return u, nil
	}
}

// hostPort 是 https 网址 u 连过去的 host:port。
func hostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// proxyAddr 是代理网址连过去的 host:port（没写端口时按协议补默认的）。
func proxyAddr(u *url.URL) string {
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "https":
			port = "443"
		case "socks5", "socks5h":
			port = "1080"
		default:
			port = "80"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// safeDialContext 先解析并核对目标主机的全部 IP，再用解析出的 IP 字面量直连（防 DNS 重绑定）；连代理时直接连。
func safeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: imageTimeout, KeepAlive: 30 * time.Second}
	if p, _ := ctx.Value(imgProxyKey{}).(string); p != "" && p == addr { // 连这次的代理：目标地址已在 checkedProxy 里核对过
		return dialer.DialContext(ctx, network, addr)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := checkImageHost(ctx, host)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for _, ip := range ips {
		conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}
	return nil, lastErr
}

func newImageClient(proxy func(*http.Request) (*url.URL, error)) *http.Client {
	return &http.Client{
		Timeout: imageTimeout,
		Transport: &http.Transport{
			Proxy:               checkedProxy(proxy),
			DialContext:         safeDialContext,
			ForceAttemptHTTP2:   true,
			MaxIdleConns:        10,
			IdleConnTimeout:     30 * time.Second,
			TLSHandshakeTimeout: 10 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New(i18n.T("重定向超过 5 次，停下了"))
			}
			if !strings.EqualFold(req.URL.Scheme, "https") {
				return errInsecure
			}
			// 重定向到代理自己的地址（不走代理直连时）不放过：那次连接会被当成连代理、不核对地址
			if p, _ := req.Context().Value(imgProxyKey{}).(string); p != "" && p == hostPort(req.URL) {
				return errors.New(i18n.Tf("不连本机或链路本地地址 %s", req.URL.Hostname()))
			}
			return nil
		},
	}
}

var imageClient = newImageClient(imageProxy)

// proxyConfig 是按环境变量走的代理：HTTPS_PROXY / NO_PROXY 同 http.ProxyFromEnvironment；没设 HTTPS_PROXY 时用
// ALL_PROXY（Clash / Surge 常这样给 SOCKS 代理，Go 的标准库不认它）。
func proxyConfig(getenv func(string) string) *httpproxy.Config {
	env := func(names ...string) string {
		for _, n := range names {
			if v := getenv(n); v != "" {
				return v
			}
		}
		return ""
	}
	c := &httpproxy.Config{
		HTTPProxy:  env("HTTP_PROXY", "http_proxy"),
		HTTPSProxy: env("HTTPS_PROXY", "https_proxy"),
		NoProxy:    env("NO_PROXY", "no_proxy"),
		CGI:        getenv("REQUEST_METHOD") != "",
	}
	if c.HTTPSProxy == "" {
		c.HTTPSProxy = env("ALL_PROXY", "all_proxy")
	}
	return c
}

// imageProxy 是网图请求走的代理（proxyConfig）：每次现读环境变量，网图很少、读过的进缓存，不值得另留一份。
func imageProxy(req *http.Request) (*url.URL, error) {
	return proxyConfig(os.Getenv).ProxyFunc()(req.URL)
}

// fetchImage 取网上的一张图片：只 GET https，不带 Cookie，最多 imageMaxBytes，禁止重定向到非 https 或连本机、链路本地地址；
// 照环境变量走代理（proxyConfig）。
func fetchImage(u string) ([]byte, error) {
	return fetchImageWith(imageClient, imageProxy, u)
}

// fetchImageWith 是用 client（Transport 的代理照 proxy）取 u 的 fetchImage；走代理时把代理地址记进请求的 ctx。
func fetchImageWith(client *http.Client, proxy func(*http.Request) (*url.URL, error), u string) ([]byte, error) {
	parsed, err := url.Parse(u)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return nil, errInsecure
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Grove")
	req.Header.Set("Accept", "image/*")
	if pu, perr := proxy(req); perr == nil && pu != nil {
		req = req.WithContext(context.WithValue(req.Context(), imgProxyKey{}, proxyAddr(pu)))
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, imageMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > imageMaxBytes {
		return nil, errors.New(i18n.T("图片太大"))
	}
	return data, nil
}
