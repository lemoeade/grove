package ui

import "github.com/lemoeade/grove/internal/app"

// winState 是 ui 自己的每窗口状态，挂在 a.W.View 上（app 不看）：几个窗口在主线程上轮流画，放在包级变量里会被
// 各个窗口改来改去。
type winState struct {
	// sigH 是上次量到的签名卡片高度：卡片上一帧没画（刚开、或被补全列表挤掉）时拿它估放不放得下，
	// 免得按太小的估计画出来、下一帧又放不下收掉，来回闪
	sigH float32
	// startRows 是这一帧起始页上已经画了几行（startRow 数，FocusBind 的值）
	startRows int
}

// winOf 是窗口 a 的 winState，第一次用时建。
func winOf(a *app.App) *winState {
	if s, ok := a.W.View.(*winState); ok {
		return s
	}
	s := &winState{}
	a.W.View = s
	return s
}
