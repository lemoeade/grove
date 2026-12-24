package gmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"
)

// 还没有图的地方：正在读的转着圈，读不出来的不转、写着为什么，不用把指针停上去；Markdown 的图和 <img> 一个样。
func TestImageNote(t *testing.T) {
	for name, src := range map[string]string{
		"Markdown": `![截图](a.png "标题")` + "\n",
		"HTML":     `<p><img src="a.png" alt="截图" title="标题"></p>` + "\n",
	} {
		var err error
		done := false
		o := &Options{
			Image:      func(string) (wui.ImageSource, float32, float32, error, bool) { return nil, 0, 0, err, done },
			ImageError: func(u string, err error) string { return u + "：" + err.Error() },
		}
		tt := show(t, src, o, testW, 200, false)
		box, ok := tt.AccessByRole(wui.RoleImage, "截图")
		if !ok || !tt.HasText("截图") || box.Description != "标题" {
			t.Fatalf("%s 正在读：%q %+v", name, tt.Texts(), box)
		}
		turns := func() bool { // 转圈的过一会画出来不一样
			was := tt.Image()
			for range 5 {
				tt.Advance(100 * time.Millisecond)
				tt.Frame()
			}
			return !bytes.Equal(was.Pix, tt.Image().Pix)
		}
		if !turns() {
			t.Errorf("%s 正在读的没有转圈", name)
		}

		err, done = errors.New("没有"), true
		o.Refresh()
		tt.Frame()
		tt.Frame()
		if box, _ = tt.AccessByRole(wui.RoleImage, "截图"); !tt.HasText("截图  a.png：没有") || !strings.Contains(box.Description, "a.png：没有") {
			t.Errorf("%s 读不出来没写为什么：%q %+v", name, tt.Texts(), box)
		}
		if turns() {
			t.Errorf("%s 读不出来了还在转", name)
		}

		// 没有地方取图：等不来，也不转
		tt = show(t, src, &Options{}, testW, 200, false)
		tt.Frame()
		if turns() || !tt.HasText("截图") {
			t.Errorf("%s 没有 Image：%q", name, tt.Texts())
		}
	}
}
