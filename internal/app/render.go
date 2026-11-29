package app

import "github.com/lemoeade/grove/internal/render"

// Renderer 是这个窗口画 Markdown 预览里 Mermaid 图和公式的渲染器（internal/render）：第一次要时建，
// WebView 等真有东西要画才建，60 秒没活自己销毁。设置里关了时关掉、返回 nil；没有窗口、测试里也没给 RenderOpen 时也是 nil，
// 预览照旧显示代码块和 TeX 原文。
func (a *App) Renderer() *render.Renderer {
	if a.W.Shared.Settings.NoDiagrams {
		if a.W.Rend != nil {
			a.W.Rend.Close()
			a.W.Rend = nil
		}
		return nil
	}
	if a.W.Rend == nil {
		open := a.W.RenderOpen
		if open == nil && a.W.Win != nil {
			open = render.WebView(a.W.Win)
		}
		if open == nil {
			return nil
		}
		up := a.W.Update // 后台 goroutine 不碰 App，先取出来
		a.W.Rend = render.New(open, func() { up(func() {}) })
	}
	return a.W.Rend
}
