package ui

import (
	"strings"
	"testing"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/render"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 预览里一条右边线：元数据、折叠块、代码块和字一样宽；图在字的那一栏里居中，比它宽才往右多占。
// 元数据平时只有一行，展开后名字一栏照最长的那个。
func TestMdLayout(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	wide := "graph LR; " + strings.Repeat("A-->B; ", 18) // fakeRender 一个字符画 8 宽，末尾的换行也算
	writeDoc(t, root, "m.md", "---\nid: 7\nlast_reviewed_by: someone\ntags: [a, b]\n---\n\n"+
		"正文一段\n\n<details>\n<summary>细节</summary>\n\n藏着的\n\n</details>\n\n```go\nx := 1\n```\n\n"+
		"```mermaid\ngraph TD; A-->B\n```\n\n```mermaid\n"+wide+"\n```\n\n```mermaid\nbad\n```\n")
	a, tt, wait := newUI(t, ws, "")
	tt.SetSize(1600, 1000)
	uitest.SetRightBar(a, false)
	f := &fakeRender{gate: make(chan struct{}), kinds: map[string]int{}, err: "Expecting " + strings.Repeat("'STADIUMEND', ", 20) + "got '1'"}
	close(f.gate)
	uitest.FakeRenderer(t, a, func() (render.Backend, error) { return f, nil })
	d := a.Ed().OpenFile(uitest.Repos(a)[0], "m.md", true)
	wait("读好", func() bool { return uitest.Ready(d) })
	a.Exec("view.markdownPreview")
	images := func() (out []wui.Rect) {
		for _, x := range tt.AccessAll() {
			if x.Name == i18n.T("Mermaid 图") {
				out = append(out, x.Bounds)
			}
		}
		return out
	}
	wait("画好", func() bool { return len(images()) == 2 && !tt.HasText("渲染中…") })

	at := func(s string) wui.Rect {
		t.Helper()
		r, ok := tt.Find(s)
		if !ok {
			t.Fatalf("没有 %q：%q", s, tt.Texts())
		}
		return r
	}
	left := at("正文一段").X
	edge := left + mdTextW
	card := func(role wui.AccessRole, name string) wui.Rect {
		t.Helper()
		x, ok := tt.AccessByRole(role, name)
		if !ok {
			t.Fatalf("没有 %q", name)
		}
		return x.Bounds
	}
	near := func(a, b float32) bool { return a-b < 1.5 && b-a < 1.5 }
	for name, r := range map[string]wui.Rect{
		"元数据": card(wui.RoleGroup, i18n.T("元数据")),
		"细节":  card(wui.RoleDisclosure, "细节"),
		"代码块": card(wui.RoleGroup, "代码, go"),
	} {
		if !near(r.X, left) || !near(r.X+r.W, edge) {
			t.Errorf("%s 在 %v，应从 %v 到 %v", name, r, left, edge)
		}
	}
	pics := images()
	if small := pics[0]; small.W >= mdTextW || !near(small.X+small.W/2, left+mdTextW/2) {
		t.Errorf("小图在 %v，应居中在 %v", small, left+mdTextW/2)
	}
	if big, w := pics[1], float32(len(wide)+1)*8; !near(big.X, left) || !near(big.W, w) || w <= mdTextW {
		t.Errorf("大图在 %v，应从 %v 起宽 %v", big, left, w)
	}

	if r := at(i18n.Tf("画不出来：%s", f.err)); !near(r.X, left) || r.X+r.W > edge+1.5 {
		t.Errorf("出错那行在 %v，应从 %v 起，到 %v 就换行", r, left, edge)
	}

	mustText(t, tt, "YAML · 3 项")
	if tt.HasText("last_reviewed_by") {
		t.Fatal("元数据没收起")
	}
	mustClick(t, tt, "YAML · 3 项")
	wait("展开元数据", func() bool { return tt.HasText("last_reviewed_by") })
	key, id, value := at("last_reviewed_by"), at("7"), at("someone")
	if gap := value.X - key.X - key.W; !near(id.X, value.X) || gap < 8 || gap > 20 {
		t.Errorf("名字 %v，值在 %v 和 %v：值应对齐，紧跟着最长的名字", key, id, value)
	}
}
