package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/uitest"
)

// 大纲：侧栏切到大纲，Markdown 的标题按级嵌套；单击跳到那一行；光标挪到哪个符号它就选中哪个
// （收起来的选最近的展开着的祖先）；不支持的文件、没打开文件的有说明。
func TestOutlinePanel(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	os.WriteFile(filepath.Join(root, "doc.md"), []byte("# 标题\n\n## 第一节\n\n正文\n\n## 第二节\n\n### 小节\n\n结尾\n"), 0o644)
	a, tt, wait := newUI(t, ws, "")
	r := uitest.Repos(a)[0]
	a.Exec("view.outline")
	tt.Frame()
	mustText(t, tt, "没有打开的文件")

	d := a.Ed().OpenFile(r, "doc.md", true)
	wait("大纲", func() bool { return uitest.Buf(d) != nil && tt.HasText("小节") })
	st := outlineOf(d)
	path := func(k string) string { // 符号 k 的路径和它的行号，空为没有
		if i, ok := st.syms.ByKey[k]; ok {
			return fmt.Sprint(st.row(st.syms, k), " ", st.syms.Flat[i].Path)
		}
		return ""
	}
	if last := path(st.syms.Flat[3].Key); len(st.syms.Flat) != 4 || last != "3 标题 › 第二节 › 小节" {
		t.Fatalf("大纲 %d 行，最后 %q", len(st.syms.Flat), last)
	}

	mustClickRow(t, tt, "第二节")
	if p := d.CaretPos(); p.Line != 6 || path(st.sel.Peek()) != "2 标题 › 第二节" {
		t.Fatalf("单击没跳过去：行 %d，选中 %q", p.Line+1, path(st.sel.Peek()))
	}

	// 光标跟随：挪到"小节"下面那段正文里，选中"小节"；收起"第二节"后再挪回来，选中"第二节"
	end := uitest.Buf(d).Len()
	uitest.Select(d, end, end)
	tt.Frame()
	tt.Frame()
	if path(st.sel.Peek()) != "3 标题 › 第二节 › 小节" {
		t.Fatalf("光标在小节里，选中 %q", path(st.sel.Peek()))
	}
	st.open.Delete(st.syms.Flat[2].Key)
	uitest.Select(d, 0, 0)
	tt.Frame()
	uitest.Select(d, end, end)
	tt.Frame()
	tt.Frame()
	if _, shown := tt.Visible("小节"); path(st.sel.Peek()) != "2 标题 › 第二节" || shown { // 按读屏念的名字找：标题栏的面包屑里也写着它

		t.Fatalf("收起后光标在小节里，选中 %q", path(st.sel.Peek()))
	}

	a.Ed().OpenFile(r, "a.txt", true)
	wait("a.txt", func() bool { return tt.HasText("a.txt 没有大纲") })
}
