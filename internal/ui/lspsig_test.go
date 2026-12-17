package ui

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app/langclient"
)

// 签名卡片下面的文档：参数的和签名的一样最多 edSigDocLines 行（服务器给的参数文档可以有几 KB，之前参数的不限行，
// 卡片比编辑器还高，签名那一行被挤出编辑器）。
func TestSigDocsLines(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("参数的说明，一行一行往下写。\n", 60))
	var size float32
	var box wui.Element
	tt := newTester(t, func() {
		c := wui.Current()
		size = c.Theme().FontSize - 1
		box = wui.Column().Style(s.Width(300), s.Align(s.Start)).Children(func() {
			sigDocs(langclient.SignatureInfo{ParamDoc: long})
		})
	}, 600, 4000)
	tt.Frame()
	h := box.Bounds().H
	if h <= 0 {
		t.Fatal("没画出来")
	}
	// 一行不会高过字号的两倍；60 行全画出来远高于这个
	if most := float32(edSigDocLines) * size * 2; h > most {
		t.Errorf("参数的文档 60 行画了 %v 高，应至多 %d 行（%v）", h, edSigDocLines, most)
	}
}
