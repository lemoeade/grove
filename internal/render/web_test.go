package render

import (
	"bytes"
	"compress/gzip"
	"io/fs"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
)

func gz(t *testing.T, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	w.Write([]byte(s))
	w.Close()
	return b.Bytes()
}

// 协议的处理：原样的给原样的，.js 没有就解开 .js.gz 给（类型按 .js 算）；.gz 本身、目录、没有的、跑出根的都 404。
func TestAssetHandler(t *testing.T) {
	fsys := fstest.MapFS{
		"page.html":         {Data: []byte("<!doctype html><p>hi")},
		"lib/a.js.gz":       {Data: gz(t, "window.a = 1")},
		"lib/b.js":          {Data: []byte("window.b = 2")},
		"lib/b.js.gz":       {Data: gz(t, "stale")},
		"lib/sub/c.js.gz":   {Data: gz(t, "window.c = 3")},
		"lib/broken.js.gz":  {Data: []byte("not gzip")},
		"lib/sub/README.md": {Data: []byte("x")},
	}
	h := assetHandler(fsys)
	get := func(p string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "wbrender://app"+p, nil))
		return w
	}
	for _, tc := range []struct{ path, body, ctype string }{
		{"/page.html", "<!doctype html><p>hi", "text/html"},
		{"/lib/a.js", "window.a = 1", "javascript"},
		{"/lib/b.js", "window.b = 2", "javascript"}, // 原样的优先
		{"/lib/sub/c.js", "window.c = 3", "javascript"},
		{"/lib/../lib/a.js", "window.a = 1", "javascript"},
	} {
		w := get(tc.path)
		if w.Code != 200 || w.Body.String() != tc.body || !strings.Contains(w.Header().Get("Content-Type"), tc.ctype) {
			t.Errorf("%s：%d %q %q", tc.path, w.Code, w.Body.String(), w.Header().Get("Content-Type"))
		}
	}
	for _, p := range []string{"/lib/a.js.gz", "/lib", "/lib/", "/nope.js", "/lib/broken.js", "/../page.html/x", "/"} {
		if w := get(p); w.Code != 404 {
			t.Errorf("%s 该 404，是 %d", p, w.Code)
		}
	}
}

// 仓库里的渲染页要的脚本都在（压成 .gz 的也算），压着的都解得开；不引网上的东西，脚本抽离到 page.js 不写内联脚本。
func TestAssetsPresent(t *testing.T) {
	sub, err := fs.Sub(assets, "assets")
	if err != nil {
		t.Fatal(err)
	}
	page, err := fs.ReadFile(sub, "page.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), `<script src="page.js"></script>`) {
		t.Error("page.html 应通过外部 <script src=\"page.js\"></script> 加载脚本")
	}
	for _, m := range regexp.MustCompile(`(?is)<script\b[^>]*>(.*?)</script>`).FindAllSubmatch(page, -1) {
		if strings.TrimSpace(string(m[1])) != "" {
			t.Errorf("page.html 不应再包含内联 <script> 代码：%q", m[1])
		}
	}
	pageJS, err := fs.ReadFile(sub, "page.js")
	if err != nil {
		t.Fatalf("缺少 assets/page.js：%v", err)
	}
	for _, m := range regexp.MustCompile(`load\("([^"]+)"\)`).FindAllStringSubmatch(string(pageJS), -1) {
		if _, err := readAsset(sub, m[1]); err != nil {
			t.Errorf("page.js 要的 %s 没有：%v", m[1], err)
		}
	}
	if regexp.MustCompile(`(?i)(src|href)\s*=\s*["']?https?:`).Match(page) ||
		regexp.MustCompile(`(?i)(src|href)\s*=\s*["']?https?:`).Match(pageJS) {
		t.Error("page.html / page.js 引了网上的东西")
	}
	n := 0
	fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".gz") {
			return err
		}
		n++
		if _, err := readAsset(sub, strings.TrimSuffix(p, ".gz")); err != nil {
			t.Errorf("%s 解不开：%v", p, err)
		}
		return nil
	})
	if n < 40 {
		t.Errorf("只有 %d 个压着的脚本", n)
	}
	for _, p := range []string{"mathjax/input/tex/extensions/mhchem.js", "mathjax/fonts/mathjax-mhchem-font-extension/svg.js",
		"mathjax/fonts/mathjax-newcm-font/svg/dynamic/arrows.js"} {
		if _, err := readAsset(sub, p); err != nil {
			t.Errorf("少了 %s：%v", p, err)
		}
	}
}

// 渲染页有 CSP，并且在脚本之前：默认什么都不许，script-src 不含 'unsafe-inline'，图片只许 data: / blob:，不许连网。
func TestPageCSP(t *testing.T) {
	page, err := fs.ReadFile(assets, "assets/page.html")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`<meta http-equiv="Content-Security-Policy" content="([^"]+)">`).FindSubmatchIndex(page)
	if m == nil {
		t.Fatal("page.html 没有 CSP")
	}
	if s := bytes.Index(page, []byte("<script")); s >= 0 && s < m[0] {
		t.Error("CSP 要在第一个 <script> 之前")
	}
	dirs := map[string]string{}
	for _, d := range strings.Split(string(page[m[2]:m[3]]), ";") {
		if f := strings.Fields(d); len(f) > 0 {
			dirs[f[0]] = strings.Join(f[1:], " ")
		}
	}
	want := map[string]string{
		"default-src": "'none'",
		"script-src":  "'self' wbrender:",
		"img-src":     "data: blob:",
		"connect-src": "'none'",
	}
	for k, v := range want {
		if dirs[k] != v {
			t.Errorf("%s 是 %q，要 %q", k, dirs[k], v)
		}
	}
	if strings.Contains(dirs["script-src"], "unsafe-inline") {
		t.Errorf("script-src 不得含 unsafe-inline：%q", dirs["script-src"])
	}
	for k, v := range dirs {
		if strings.Contains(v, "http") || strings.Contains(v, "*") || strings.Contains(v, "unsafe-eval") {
			t.Errorf("%s 放得太宽：%q", k, v)
		}
	}
}

// WebView 隔离选项、导航白名单、Mermaid secure 列表与 MathJax 危险扩展禁用、画布尺寸夹紧检查。
func TestPageHardening(t *testing.T) {
	opts := webViewOptions()
	if !opts.Page.Untrusted {
		t.Error("WebView 渲染页必须开启 Page.Untrusted")
	}
	if !allowNavigate(pageURL, false) {
		t.Error("首次加载本地渲染页应放行")
	}
	if allowNavigate(pageURL, true) {
		t.Error("首次加载完成后再次导航应拦截")
	}
	for _, u := range []string{"https://example.com", "http://127.0.0.1/", "javascript:alert(1)", "file:///etc/passwd", "wbrender://localhost/other.html"} {
		if allowNavigate(u, false) || allowNavigate(u, true) {
			t.Errorf("危险导航 %q 应被拦截", u)
		}
	}

	pageJS, err := fs.ReadFile(assets, "assets/page.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(pageJS)
	for _, needle := range []string{
		`"htmlLabels"`, `"themeCSS"`,
		`packages: { "[-]": ["require"] }`,
		`html: false`, `action: false`, `require: false`, `setoptions: false`, `texhtml: false`,
		`Number.isFinite(w) && Number.isFinite(h)`,
		`maxDim = 8192`,
		`cv.width = 0`, `cv.height = 0`,
	} {
		if !strings.Contains(js, needle) {
			t.Errorf("page.js 缺少安全加固项 %q", needle)
		}
	}
}

// countingFS 统计 Open 次数，验证 assetHandler 的内存缓存避免重复解压 .gz。
type countingFS struct {
	fs.FS
	opens atomic.Int64
}

func (c *countingFS) Open(name string) (fs.File, error) {
	c.opens.Add(1)
	return c.FS.Open(name)
}

func TestAssetHandlerCache(t *testing.T) {
	base := fstest.MapFS{"big.js.gz": {Data: gz(t, "console.log('ok')")}}
	cfs := &countingFS{FS: base}
	h := assetHandler(cfs)
	h.retain()
	defer h.release()
	for range 5 {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "wbrender://localhost/big.js", nil))
		if w.Code != 200 || w.Body.String() != "console.log('ok')" {
			t.Fatalf("code=%d body=%q", w.Code, w.Body.String())
		}
	}
	// 第一次会先 Stat("big.js") 一次再 Open("big.js.gz") 一次；后续 4 次命中缓存不应再 Open
	if got := cfs.opens.Load(); got > 2 {
		t.Errorf("重复解压了 %d 次，应缓存命中", got)
	}
}

// 校验 web.go 对请求参数与返回结果的有限性/正数检查。
func TestValidateRequestAndOutput(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))
	for _, q := range []Request{
		{Scale: nan}, {Scale: inf}, {Scale: ninf}, {Scale: -1},
		{Scale: 2, Size: nan}, {Scale: 2, Size: inf}, {Scale: 2, Size: -5},
	} {
		if err := validRequest(q); err == nil {
			t.Errorf("非法请求 %+v 应报错", q)
		}
	}
	if err := validRequest(Request{Scale: 2, Size: 14}); err != nil {
		t.Errorf("合法请求报错：%v", err)
	}
	if err := validRequest(Request{Scale: 0, Size: 0}); err != nil {
		t.Errorf("零缩放/字号应允许：%v", err)
	}

	validSVG := "<svg/>"
	for _, bad := range []any{
		nil,
		"not a map",
		map[string]any{"w": math.NaN(), "h": 10.0, "svg": validSVG},
		map[string]any{"w": 10.0, "h": math.Inf(1), "svg": validSVG},
		map[string]any{"w": 0.0, "h": 10.0, "svg": validSVG},
		map[string]any{"w": -5.0, "h": 10.0, "svg": validSVG},
		map[string]any{"w": 1e39, "h": 10.0, "svg": validSVG}, // float32 溢出成 +Inf
		map[string]any{"w": 10.0, "h": 10.0, "depth": math.NaN(), "svg": validSVG},
		map[string]any{"w": 10.0, "h": 10.0, "depth": -1.0, "svg": validSVG},
		map[string]any{"w": 10.0, "h": 10.0, "png": "!!!notbase64!!!"},
	} {
		if _, err := parseRenderOutput(bad); err == nil {
			t.Errorf("非法返回 %#v 应报错", bad)
		}
	}
	out, err := parseRenderOutput(map[string]any{"w": 20.0, "h": 10.0, "depth": 2.0, "svg": validSVG})
	if err != nil || out.W != 20 || out.H != 10 || out.Depth != 2 || out.SVG != validSVG {
		t.Errorf("合法 SVG 解析错误：%+v %v", out, err)
	}
}
