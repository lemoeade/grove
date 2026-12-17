package gmd

import (
	"strings"
	"testing"
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/testutil"
)

// FuzzView 随便什么 Markdown 和 HTML：排、画、改一处、全选复制都不 panic，也不会排很久。
// -fuzz 时要带 -fuzzminimizetime 1x：排字有缓存，覆盖率每次不一样，不带的话时间全花在化简输入上，几十秒跑不了几个。
func FuzzView(f *testing.F) {
	f.Add("# T\n\n- a\n  - [x] b\n\n> [!NOTE]\n> c\n\n| a | b |\n|--|:-:|\n| `c\\|d` | ~~e~~ |\n\n[^1] $x$\n\n[^1]: n\n\n```go\nx\n```\n\n\tcode\n")
	f.Add("<style>.g{display:grid;grid-template-columns:1fr minmax(0,2fr);gap:1em}.a::before{content:\"\\2192\" attr(title)}</style>\n<div class=g><p class=a title=t>x<b>y<i>z</b></i></p><p style=\"grid-column:1/-1;float:left\">w</p></div>\n")
	f.Add("<table border=1><tr><td rowspan=3 colspan=2>a<th>b<tr><td>c</table>\n<details open><summary>s</summary><ul><li>a<ol start=3 type=i><li>b</ol></ul></details>\n")
	f.Add("a <b>b <code>c</code> <sub>d</sub> <kbd>e</b> <a href=\"#x\"><img src=q width=10% height=3em></a><br>f\n\n<picture><source srcset=\"a 1x\"><img src=b></picture>\n")
	f.Add("<div style=\"display:flex;flex-wrap:wrap;justify-content:space-between\"><span style=\"flex:1 0 50%;border:1px solid red;border-radius:9px/3px\">a</span><img src=x style=\"max-width:-1px\"></div>\n")
	f.Add("<pre><code class=\"language-go\">func a() {\n\n}</code></pre><hr><dl><dt>a<dd>b</dl><svg><rect/></svg><input type=checkbox checked>\n")
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 4<<10 {
			return
		}
		start := time.Now()
		sig := wui.NewSignal(src)
		tt := showState(t, newStateFunc(sig, &Options{}, nil), 400, 300, false)
		tt.Image()
		tt.ClickAt(pt(30, 10))
		tt.Command("selectAll")
		tt.Command("copy")
		tt.Key(wui.Cmd|wui.Shift, wui.KeyC)
		sig.Set(strings.Replace(src, "a", "<b>\n\n", 1))
		tt.Frame()
		if el := time.Since(start); el > testutil.Budget(5*time.Second) {
			t.Fatalf("%d 字节用了 %v", len(src), el)
		}
	})
}
