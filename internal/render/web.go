package render

import (
	"bytes"
	"compress/gzip"
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/protocol"
)

// assets 是渲染页和它要的脚本（mermaid.js、MathJax 4 和它的 TeX 扩展、字体分片，版本和许可证见
// assets/LICENSES），从 wbrender:// 协议给 web view（不在 Go 这边拼几 MB 的字符串，页面自己按需加载）。
// 脚本压成 .gz 放着（16 MB 压到 5 MB），给的时候解开。
//
//go:embed assets
var assets embed.FS

const (
	scheme  = "wbrender"
	pageURL = scheme + "://localhost/page.html"
)

// Register 注册渲染页的协议 wbrender://。mygo 要在建窗口之前注册（main 里调一次）。
func Register() error {
	sub, err := fs.Sub(assets, "assets")
	if err != nil {
		return err
	}
	return protocol.Handle(scheme, assetHandler(sub))
}

// assetHandler 给 fsys 里的文件：有原样的给原样的，没有就找 <名字>.gz 解开了给。别的（目录、找不到）404。
// 解开的不留：一个页面每个脚本只要一次。
func assetHandler(fsys fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		data, err := readAsset(fsys, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
	})
}

// readAsset 读 fsys 里的 name，没有就读 name.gz 解开。
func readAsset(fsys fs.FS, name string) ([]byte, error) {
	if name == "" || strings.HasSuffix(name, ".gz") {
		return nil, fs.ErrNotExist
	}
	if st, err := fs.Stat(fsys, name); err == nil {
		if st.IsDir() {
			return nil, fs.ErrNotExist
		}
		return fs.ReadFile(fsys, name)
	}
	f, err := fsys.Open(name + ".gz")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(zr)
}

// webBackend 是看不见的 web view：建了不放 ui.WebView 元素，它就只在后台跑页面。
type webBackend struct {
	v *mygo.WebView
}

// webViewOptions 是渲染页的 WebView 选项：按不可信页面隔离（不能调 Go 绑定、收不到广播、默认拒绝权限与弹窗）。
func webViewOptions() mygo.WebViewOptions {
	return mygo.WebViewOptions{
		Transparent: true,
		Page:        mygo.PageOptions{Untrusted: true},
	}
}

// allowNavigate 只放行首次加载本地渲染页，加载完成后一律拦截页面内导航。
func allowNavigate(rawURL string, loaded bool) bool {
	return !loaded && rawURL == pageURL
}

// hardenPage 显式加固渲染页：禁止后续导航、弹窗、下载与任何设备权限。
func hardenPage(p *mygo.Page, loaded *atomic.Bool) {
	p.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if !allowNavigate(e.URL, loaded.Load()) {
			e.PreventDefault()
		}
	})
	p.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions {
		return nil
	})
	p.OnWillDownload(func(e *mygo.DownloadEvent) {
		e.PreventDefault()
	})
	p.SetPermissionHandler(func(mygo.PermissionRequest) bool {
		return false
	})
}

// WebView 是在 win（要是 Content 窗口）里建 web view 的后端，给 New 用。建好、渲染页加载完才返回（在后台 goroutine 里等）。
func WebView(win *mygo.Window) func() (Backend, error) {
	return func() (Backend, error) {
		if win == nil || win.IsDestroyed() {
			return nil, errors.New("no window")
		}
		v, err := win.NewWebView(webViewOptions())
		if err != nil {
			return nil, err
		}
		if err := loadPage(v.Page()); err != nil {
			v.Destroy()
			return nil, err
		}
		return &webBackend{v: v}, nil
	}
}

// loadPage 在 p 里打开渲染页，等它加载完。
func loadPage(p *mygo.Page) error {
	var loaded atomic.Bool
	hardenPage(p, &loaded)
	result := make(chan error, 1)
	done := func(err error) {
		select {
		case result <- err:
		default: // 已经有结果了
		}
	}
	defer p.OnDidFinishLoad(func() {
		loaded.Store(true)
		done(nil)
	})()
	defer p.OnDidFailLoad(func(e *mygo.LoadError) { done(e) })()
	if err := p.LoadURL(pageURL); err != nil {
		return err
	}
	select {
	case err := <-result:
		return err
	case <-time.After(10 * time.Second):
		return errors.New("render page did not load")
	}
}

// finite 是 f 是放得进 float32 的非负数（NaN、Inf、负数、溢出的都不是）。
func finite(f float64) bool { return f >= 0 && f <= math.MaxFloat32 }

// validRequest 拦下不像话的缩放和字号，免得拼出来的 JS 不对。
func validRequest(q Request) error {
	if !finite(float64(q.Scale)) || !finite(float64(q.Size)) {
		return &SourceError{Msg: fmt.Sprintf("invalid render scale %v or size %v", q.Scale, q.Size)}
	}
	return nil
}

// parseRenderOutput 解出 wbRender 返回的结果；宽高要是正数，depth 不能是负的。
func parseRenderOutput(v any) (Output, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return Output{}, errors.New("bad result from the render page")
	}
	w, _ := m["w"].(float64)
	h, _ := m["h"].(float64)
	depth, _ := m["depth"].(float64)
	out := Output{W: float32(w), H: float32(h), Depth: float32(depth)}
	if !finite(w) || !finite(h) || !finite(depth) || out.W == 0 || out.H == 0 {
		return Output{}, fmt.Errorf("invalid picture size from the render page: %v x %v, depth %v", w, h, depth)
	}
	if out.SVG, _ = m["svg"].(string); out.SVG != "" {
		return out, nil
	}
	png, _ := m["png"].(string)
	var err error
	if out.PNG, err = base64.StdEncoding.DecodeString(png); err != nil || len(out.PNG) == 0 {
		return Output{}, fmt.Errorf("bad picture from the render page: %v", err)
	}
	return out, nil
}

// Render 在页面里跑 wbRender（page.js）：公式是 SVG 文本，别的解出 PNG。脚本抛的错是源码的错（SourceError）。
func (b *webBackend) Render(ctx context.Context, q Request, maxPixels int) (Output, error) {
	if err := validRequest(q); err != nil {
		return Output{}, err
	}
	code := fmt.Sprintf("wbRender(%s, %s, %t, %g, %g, %s, %d, %s, %s)", js(q.Kind), js(q.Src), q.Dark, q.Scale, q.Size, js(q.Color),
		maxPixels, js(q.Palette), js(q.Macros))
	v, err := b.v.Page().EvalContext(ctx, code)
	if err != nil {
		var ee *mygo.EvalError
		if errors.As(err, &ee) {
			return Output{}, evalError(ee.Message)
		}
		return Output{}, err
	}
	return parseRenderOutput(v)
}

// evalError 把页面脚本抛的错分开（前缀见 page.js）：grove:page: 是页面坏了（普通错误，后端关掉重建），
// grove:retry: 是这一张没画成、过一会儿再试，别的是源码的错。
func evalError(msg string) error {
	msg = strings.TrimPrefix(msg, "Error: ") // WebKit 给的带 Error: 前缀
	if m, ok := strings.CutPrefix(msg, "grove:page:"); ok {
		return errors.New(m)
	}
	if m, ok := strings.CutPrefix(msg, "grove:retry:"); ok {
		return &SourceError{Msg: m, Retry: true}
	}
	return &SourceError{Msg: msg}
}

func (b *webBackend) Close() {
	if !b.v.IsDestroyed() {
		b.v.Destroy()
	}
}

// js 是 s 的 JavaScript 字符串字面量。
func js(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
