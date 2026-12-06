package app

import (
	"time"

	"github.com/lemoeade/grove/internal/render"
)

// Renderer 是这个窗口画 Markdown 预览里 Mermaid 图和公式的渲染器（internal/render）：第一次要时建，
// WebView 等真有东西要画才建，60 秒没活自己销毁。设置里关了时关掉、返回 nil；没有窗口、测试里也没给 RenderOpen 时也是 nil，
// 预览照旧显示代码块和 TeX 原文。
func (md MDMod) Renderer() *render.Renderer {
	if md.a.W.Shared.Settings.NoDiagrams {
		if md.a.W.Rend != nil {
			md.a.W.Rend.Close()
			md.a.W.Rend = nil
		}
		return nil
	}
	if md.a.W.Rend == nil {
		open := md.a.W.RenderOpen
		if open == nil && md.a.W.Win != nil {
			open = render.WebView(md.a.W.Win)
		}
		if open == nil {
			return nil
		}
		up := md.a.W.Update // 后台 goroutine 不碰 App，先取出来
		md.a.W.Rend = render.New(open, func() { up(func() {}) })
	}
	return md.a.W.Rend
}

// TrimIdleRender 若窗口已创建渲染器，则缩减其超过 maxAge 未使用的缓存；不会为此懒创建渲染器。
func (md MDMod) TrimIdleRender(maxAge time.Duration) {
	if r := md.a.W.Rend; r != nil {
		r.TrimIdle(maxAge)
	}
}
