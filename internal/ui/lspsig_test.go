package ui

import (
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
)

// 签名卡片下面的文档：参数的和签名的一样最多 edSigDocLines 行（服务器给的参数文档可以有几 KB，之前参数的不限行，
// 卡片比编辑器还高，签名那一行被挤出编辑器）。
func TestSigDocsLines(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("参数的说明，一行一行往下写。\n", 60))
	var size, h float32
	tt := wui.NewTester(func(c *wui.Context) {
		size = c.Theme().FontSize - 1
		box := wui.Column(c.Key("docs")).Width(300).AlignItems(wui.Start).Children(func() {
			sigDocs(c, app.SignatureInfo{ParamDoc: long})
		})
		h = box.Bounds().H // 上一帧量的
	}, 600, 4000)
	tt.Frame()
	tt.Frame()
	if h <= 0 {
		t.Fatal("没画出来")
	}
	// 一行不会高过字号的两倍；60 行全画出来远高于这个
	if most := float32(edSigDocLines) * size * 2; h > most {
		t.Errorf("参数的文档 60 行画了 %v 高，应至多 %d 行（%v）", h, edSigDocLines, most)
	}
}
