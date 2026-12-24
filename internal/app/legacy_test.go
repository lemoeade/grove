package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/japanese"

	"github.com/lemoeade/grove/internal/search"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// 老编码能编辑：Shift_JIS 的文件改了按 Shift_JIS 存；加了写不进去的 emoji，⌘S 先问"转成 UTF-8 保存？"
// （不点就不存，文件不动），点了按 UTF-8 写；自动保存遇到这种不问、只提示。替换按原来的编码写回，替换成写不进去的字的不换。
func TestSaveUnencodable(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	line := "設定ファイルの読み込みに失敗した場合、プログラムはエラーを返してログに記録します。"
	ja := testutil.Encode(t, japanese.ShiftJIS, line+"\n")
	p := filepath.Join(root, "ja.txt")
	os.WriteFile(p, ja, 0o644)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	d := a.Ed().OpenFile(a.Ws.Repos[0], "ja.txt", true)
	wait("读好", func() bool { return d.Buf != nil && !d.Loading })
	if d.Enc != textenc.ShiftJIS || !d.Editable() {
		t.Fatalf("读成 %q，能编辑 %v", d.Enc, d.Editable())
	}

	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "新"})
	a.Ed().Save(d)
	if got, _ := os.ReadFile(p); a.Win().Confirming() != nil || d.Modified() || !bytes.Equal(got, testutil.Encode(t, japanese.ShiftJIS, "新"+line+"\n")) {
		t.Fatalf("按 Shift_JIS 存：问 %v，改过 %v，%q", a.Win().Confirming() != nil, d.Modified(), got)
	}

	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "😀"})
	saved, _ := os.ReadFile(p)
	if a.Ed().WriteDoc(d, true) == nil {
		t.Fatal("有写不进去的字还算存上了")
	}
	c := a.Win().Confirming()
	if a.Win().Confirming() == nil || c.Title != "有 1 个字 Shift_JIS 写不了：转成 UTF-8 保存？" || c.Button != "转成 UTF-8" ||
		!strings.Contains(c.Message, "git 里会显示整个文件改了") {
		t.Fatalf("问话 %+v", c)
	}
	if got, _ := os.ReadFile(p); !bytes.Equal(got, saved) || !d.Modified() {
		t.Fatal("没点就存了")
	}
	a.Win().Cancel() // 取消：不存
	a.W.Shared.Settings.AutoSave = "blur"
	a.Prefs().OnBlur()
	if got, _ := os.ReadFile(p); a.Win().Confirming() != nil || !bytes.Equal(got, saved) || a.Ws.saying.Text != "ja.txt 没自动保存：有 1 个字 Shift_JIS 写不了" {
		t.Fatalf("自动保存：问 %v，提示 %q", a.Win().Confirming() != nil, a.Ws.saying.Text)
	}
	a.W.Shared.Settings.AutoSave = ""
	// 问着的时候磁盘上被别的程序改了：点了"转成 UTF-8"要再问要不要覆盖，不覆盖就不写
	a.Ed().Save(d)
	outside := testutil.Encode(t, japanese.ShiftJIS, "外から書き換えた"+line+"\n")
	os.WriteFile(p, outside, 0o644)
	a.Win().Accept()
	if got, _ := os.ReadFile(p); a.Win().Confirming() == nil || a.Win().Confirming().Button != "覆盖" || !bytes.Equal(got, outside) {
		t.Fatalf("问着的时候别处改了：问 %+v，外面改的被盖掉=%v", a.Win().Confirming(), !bytes.Equal(got, outside))
	}
	a.Win().Cancel()
	os.WriteFile(p, saved, 0o644)
	d.KeepMine()
	a.Ed().Save(d)
	a.Win().Accept()
	if got, _ := os.ReadFile(p); string(got) != "😀新"+line+"\n" || d.Enc != textenc.UTF8 || d.Modified() || a.Ws.saying.Text != "已按 UTF-8 保存 ja.txt" {
		t.Fatalf("转成 UTF-8 存：%q %q，提示 %q", got, d.Enc, a.Ws.saying.Text)
	}

	// 替换：没开着的 Shift_JIS 按 Shift_JIS 写回；替换成 emoji 的不换，报出来
	sj := testutil.Encode(t, japanese.ShiftJIS, line+"foo\n")
	q := filepath.Join(root, "sj.txt")
	os.WriteFile(q, sj, 0o644)
	s := &a.Ws.Search.SearchState
	searchFor(t, a, wait, search.Query{Text: "foo"})
	s.Replace = "😀"
	a.Search().ReplaceMatches([]int{matchAt(t, s, "sj.txt", 1, len(line))})
	waitReplace(wait, a)
	if got, _ := os.ReadFile(q); !bytes.Equal(got, sj) {
		t.Error("替换成写不进去的字也换了")
	}
	if a.Win().Alerting() == nil || !strings.Contains(a.Win().AlertShown().Msg, "sj.txt：替换成的文字有 1 个字 Shift_JIS 写不了") {
		t.Errorf("没报：提示 %q，弹框 %q", a.Ws.saying.Text, a.Win().AlertShown().Msg)
	}
	a.Win().Dismiss(a.Win().Alerting())
	s.Replace = "済"
	a.Search().ReplaceMatches([]int{matchAt(t, s, "sj.txt", 1, len(line))})
	waitReplace(wait, a)
	if got, _ := os.ReadFile(q); !bytes.Equal(got, testutil.Encode(t, japanese.ShiftJIS, line+"済\n")) {
		t.Errorf("按 Shift_JIS 写回：%q，提示 %q", got, a.Ws.saying.Text)
	}
}

// "转成 UTF-8…"写的是缓冲区里那份：文件在磁盘上被别的程序改过（冲突条亮着）时和保存一样先红色确认，
// 取消就不写（外面改的还在），点"覆盖"才转。
func TestConvertUTF8AsksOverwrite(t *testing.T) {
	root, ws := testutil.TempRepo(t)
	line := "設定ファイルの読み込みに失敗した場合、プログラムはエラーを返してログに記録します。"
	p := filepath.Join(root, "ja.txt")
	os.WriteFile(p, testutil.Encode(t, japanese.ShiftJIS, line+"\n"), 0o644)
	a, wait := newTestApp(t, ws)
	t.Cleanup(a.Close)
	r := a.Ws.Repos[0]
	d := a.Ed().OpenFile(r, "ja.txt", true)
	wait("读好", func() bool { return d.Buf != nil && !d.Loading })
	if !d.Convertible() {
		t.Fatalf("读成 %q，要能转成 UTF-8", d.Enc)
	}
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "新"}) // 改了没存：外面再改就是冲突
	outside := testutil.Encode(t, japanese.ShiftJIS, "外から書き換えた内容です。"+line+"\n")
	os.WriteFile(p, outside, 0o644)
	later := d.Mtime.Add(time.Second)
	os.Chtimes(p, later, later)
	a.Repos().RefreshRepo(r, WhyWatchFiles)
	wait("冲突条亮起", func() bool { return d.Conflict })

	a.Ed().ConvertUTF8(d)
	if c := a.Win().Confirming(); c == nil || c.Button != "转换" {
		t.Fatalf("先问转不转：%+v", c)
	}
	a.Win().Accept()
	c := a.Win().Confirming()
	if got, _ := os.ReadFile(p); c == nil || !c.Danger || c.Button != "覆盖" || !bytes.Equal(got, outside) {
		t.Fatalf("磁盘上被改过：要再问要不要覆盖、先不写（问话 %+v，磁盘变了=%v）", c, !bytes.Equal(got, outside))
	}
	a.Win().Cancel()
	if got, _ := os.ReadFile(p); !bytes.Equal(got, outside) || d.Enc != textenc.ShiftJIS || !d.Conflict {
		t.Fatalf("取消后：磁盘变了=%v，编码 %q，冲突条 %v", !bytes.Equal(got, outside), d.Enc, d.Conflict)
	}

	a.Ed().ConvertUTF8(d)
	a.Win().Accept()
	a.Win().Accept()
	if got, _ := os.ReadFile(p); string(got) != "新"+line+"\n" || d.Enc != textenc.UTF8 || d.Conflict {
		t.Fatalf("点了覆盖：磁盘 %q，编码 %q，冲突条 %v", got, d.Enc, d.Conflict)
	}
}
