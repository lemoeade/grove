package docs

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"

	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/testutil"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// 样本都在这里用 x/text 现编，不放二进制文件。
const (
	zhsText = "配置文件读取失败时，程序会返回错误并记录日志。这个函数负责把用户输入的路径转换成绝对路径，然后检查文件是否存在；如果不存在就创建一个新的空文件。注意：并发调用时需要加锁。"
	zhxText = "王堃和陶喆在镕基路上讨论了一下缓存的问题：读写分离之后命中率提高了不少，但是偶尔还会出现脏读。" // 堃喆镕不在 GB2312 里
	zhtText = "設定檔讀取失敗時，程式會回傳錯誤並記錄日誌。這個函式負責把使用者輸入的路徑轉換成絕對路徑，然後檢查檔案是否存在；如果不存在就建立一個新的空檔案。注意：並行呼叫時需要加鎖。"
	jaText  = "設定ファイルの読み込みに失敗した場合、プログラムはエラーを返してログに記録します。この関数は、ユーザーが入力したパスを絶対パスに変換し、ファイルが存在するかどうかを確認します。"
	koText  = "설정 파일을 읽지 못하면 프로그램은 오류를 반환하고 로그에 기록합니다. 이 함수는 사용자가 입력한 경로를 절대 경로로 바꾼 다음 파일이 있는지 확인합니다."
)

func encodeWith(t testing.TB, e encoding.Encoding, s string) []byte {
	t.Helper()
	b, err := e.NewEncoder().Bytes([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func gb(t testing.TB, s string) []byte { return encodeWith(t, simplifiedchinese.GB18030, s) }

// 读进来、改一个字、按原来的编码写回：BOM、UTF-16 的端序、GB18030 都在。
func TestEncodeRoundTrip(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	for _, c := range []struct {
		name string
		data []byte
		enc  textenc.Encoding
	}{
		{"bom.txt", append([]byte{0xEF, 0xBB, 0xBF}, "x\n"...), textenc.UTF8BOM},
		{"le.txt", []byte{0xFF, 0xFE, 'x', 0, '\n', 0}, textenc.UTF16LE},
		{"be.txt", []byte{0xFE, 0xFF, 0, 'x', 0, '\n'}, textenc.UTF16BE},
		{"crlf.txt", []byte("x\r\n"), textenc.UTF8},
		{"gb.txt", gb(t, "中文\n"), textenc.GB18030},
	} {
		os.WriteFile(filepath.Join(root, c.name), c.data, 0o644)
		d := NewFile(root, c.name)
		open(t, d)
		if d.Enc != c.enc || !d.Editable() {
			t.Errorf("%s：读成 %q，能编辑 %v", c.name, d.Enc, d.Editable())
			continue
		}
		if err := d.Write(); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(d.Abs); !bytes.Equal(got, c.data) {
			t.Errorf("%s：原样写回成了 % x，应为 % x", c.name, got, c.data)
		}
		if got := textenc.Encode("y\n", c.enc); c.enc != textenc.UTF8 && c.enc != textenc.GB18030 {
			text, enc, _ := textenc.Decode(got)
			if text != "y\n" || enc != c.enc {
				t.Errorf("%s：Encode 再 Decode 成了 %q %q", c.name, text, enc)
			}
		}
	}
	if textenc.Encode("x", textenc.Unknown) != nil || textenc.Encode("x", textenc.UTF16LENoBOM) != nil {
		t.Error("只读的编码不该编码")
	}
}

// GB18030 能编辑：改了存回还是 GB18030，和整份重新编一遍逐字节一样；BOM（留在文字里）、CRLF、GBK 扩展字都在；
// 混着换行的也能编辑。
func TestGB18030Edit(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	txt := "\uFEFF" + strings.ReplaceAll(zhxText+"\n第二行 ascii\n", "\n", "\r\n")
	os.WriteFile(filepath.Join(root, "gb.txt"), gb(t, txt), 0o644)
	d := NewFile(root, "gb.txt")
	open(t, d)
	if d.Enc != textenc.GB18030 || !d.Editable() || d.ReadOnly() || d.Lossy || !strings.HasPrefix(d.Buf.String(), "\uFEFF王堃") {
		t.Fatalf("GB18030：%q 能编辑 %v，%q", d.Enc, d.Editable(), d.Buf.String())
	}
	d.Buf.Edit(text.Edit{Start: len("\uFEFF"), End: len("\uFEFF"), Text: "改："})
	if err := d.Write(); err != nil {
		t.Fatal(err)
	}
	want := gb(t, strings.Replace(txt, "王", "改：王", 1))
	if got, _ := os.ReadFile(d.Abs); !bytes.Equal(got, want) || !bytes.HasPrefix(got, []byte{0x84, 0x31, 0x95, 0x33}) {
		t.Errorf("存回成了 % x…", got[:min(len(got), 16)])
	}
	open(t, d)
	if d.Enc != textenc.GB18030 || !d.Editable() || d.Modified() {
		t.Errorf("再读：%q 能编辑 %v", d.Enc, d.Editable())
	}

	os.WriteFile(filepath.Join(root, "mixed.txt"), gb(t, "一\r\n二\n三\r\n"), 0o644)
	m := NewFile(root, "mixed.txt")
	open(t, m)
	if m.Enc != textenc.GB18030 || !m.Editable() || m.Lossy {
		t.Errorf("混着换行的：%q 能编辑 %v", m.Enc, m.Editable())
	}
}

// 编不回原样的 GB18030（单独的 0x80）只读，上面说明；转成 UTF-8 能转（按读出来的 €），之后能编辑。
// 认不出的不能转。写的时候编不了的一个字节都不碰。
func TestConvertUTF8(t *testing.T) {
	root, _ := testutil.TempRepo(t)
	data := append(gb(t, "中文\r\n第二行"), 0x80, '\r', '\n')
	os.WriteFile(filepath.Join(root, "gb.txt"), data, 0o644)
	d := NewFile(root, "gb.txt")
	open(t, d)
	if d.Enc != textenc.GB18030 || !d.Lossy || d.Editable() || !d.ReadOnly() || !d.Convertible() || d.Buf.String() != "中文\n第二行€\n" {
		t.Fatalf("GB18030：%q lossy %v 能编辑 %v，%q", d.Enc, d.Lossy, d.Editable(), d.Buf.String())
	}
	if err := d.Write(); err == nil {
		t.Error("编不回原样的 GB18030 文件不该能保存")
	}
	if got, _ := os.ReadFile(d.Abs); !bytes.Equal(got, data) {
		t.Error("没保存成也把文件改了")
	}
	if err := d.ConvertUTF8(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(d.Abs); string(got) != "中文\r\n第二行€\r\n" {
		t.Errorf("转完盘上是 %q", got)
	}
	if d.Enc != textenc.UTF8 || d.Lossy || !d.Editable() || d.ReadOnly() || d.Modified() {
		t.Errorf("转完：%q 能编辑 %v 改过 %v", d.Enc, d.Editable(), d.Modified())
	}
	open(t, d) // 再读一遍：认成 UTF-8
	if d.Enc != textenc.UTF8 {
		t.Errorf("再读成了 %q", d.Enc)
	}

	os.WriteFile(filepath.Join(root, "bad.txt"), []byte{0x80, 0x80, 0xFF}, 0o644)
	bad := NewFile(root, "bad.txt")
	open(t, bad)
	if bad.Enc != textenc.Unknown || bad.Editable() || bad.Convertible() || bad.ConvertUTF8() == nil {
		t.Errorf("认不出的：%q 能编辑 %v", bad.Enc, bad.Editable())
	}
	if got, _ := os.ReadFile(bad.Abs); !bytes.Equal(got, []byte{0x80, 0x80, 0xFF}) {
		t.Error("认不出的文件被改了")
	}

	// 保存前再防一手：编码编不了（这里硬塞一个只读的编码）就报错，文件不动
	os.WriteFile(filepath.Join(root, "u.txt"), []byte("x\n"), 0o644)
	u := NewFile(root, "u.txt")
	open(t, u)
	if err := u.write(textenc.UTF16LENoBOM); err == nil || !strings.Contains(err.Error(), "不能按 UTF-16 LE（无 BOM） 保存") {
		t.Errorf("按没有 BOM 的 UTF-16 写：%v", err)
	}
	if got, _ := os.ReadFile(u.Abs); string(got) != "x\n" {
		t.Errorf("编不了还是写了：%q", got)
	}
}

// 手动换编码：按选的解（UTF-8 / UTF-16 带不带 BOM 按文件自己的），解不通的照样打开、只读、标 Broken；"" 回到自动认。
// Big5 能编辑，也能转成 UTF-8。
func TestReadFileAs(t *testing.T) {
	r := testutil.NewRepo(t, "enc")
	big5 := encodeWith(t, traditionalchinese.Big5, zhtText+"\n")
	write := func(name string, data []byte) string {
		p := filepath.Join(r.Root, name)
		os.WriteFile(p, data, 0o644)
		return p
	}
	tw := write("tw.txt", big5)
	write("le.txt", []byte{0xFF, 0xFE, 'h', 0, 'i', 0})
	write("bare.txt", []byte{'h', 0, 'i', 0})
	write("bin.dat", []byte{1, 0, 2, 0x80})
	write("gb.txt", gb(t, "中文\n"))
	r.Commit("几种编码")

	for _, c := range []struct {
		name   string
		as     textenc.Encoding
		enc    textenc.Encoding
		broken bool
		text   string
	}{
		{"tw.txt", "", textenc.Big5, false, zhtText + "\n"},
		{"tw.txt", textenc.GB18030, textenc.GB18030, true, ""},
		{"tw.txt", textenc.UTF8, textenc.UTF8, true, string(big5)},
		{"le.txt", textenc.UTF16LE, textenc.UTF16LE, false, "hi"},
		{"le.txt", textenc.UTF16BE, textenc.UTF16BENoBOM, false, ""}, // FF FE 不是 BE 的 BOM：按没有 BOM 的 BE 解
		{"bare.txt", textenc.UTF16LE, textenc.UTF16LENoBOM, false, "hi"},
		{"bin.dat", textenc.ShiftJIS, textenc.Binary, false, ""},
		{"gb.txt", textenc.ShiftJIS, textenc.ShiftJIS, false, "ﾖﾐﾎﾄ\n"}, // 解得通的照样是乱码：D6 D0 CE C4 是四个半角片假名
	} {
		l := withBase(ReadFileText(filepath.Join(r.Root, c.name), r.Root, c.name, true, c.as))
		if l.Enc != c.enc || l.Broken != c.broken || c.text != "" && l.Text != c.text {
			t.Errorf("%s 按 %q：%q broken %v %q", c.name, c.as, l.Enc, l.Broken, l.Text)
		}
		if l.Editable && (c.broken || !c.enc.Writable()) {
			t.Errorf("%s 按 %q 不该能编辑", c.name, c.as)
		}
	}

	d := NewFile(r.Root, "tw.txt")
	open(t, d)
	if d.Enc != textenc.Big5 || !d.Editable() || !d.Convertible() { // Big5 能编辑，也能转成 UTF-8
		t.Fatalf("Big5：%q 能编辑 %v", d.Enc, d.Editable())
	}
	if d.Base == nil || d.Base.String() != d.Buf.String() {
		t.Error("HEAD 版本没按 Big5 解")
	}
	if err := d.ConvertUTF8(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(tw); string(got) != zhtText+"\n" || !d.Editable() {
		t.Errorf("转完：%q", got)
	}
}

// HEAD 版本按文件的编码解（短的自己认会认成别的）；按它解不通的自动认。
func TestBaseBuffer(t *testing.T) {
	short := encodeWith(t, traditionalchinese.Big5, "中文\n")
	if got := BaseBuffer(bytes.Clone(short), "").String(); got == "中文\n" {
		t.Fatal("这个样本自己认就认对了，测不出来")
	}
	if got := BaseBuffer(bytes.Clone(short), textenc.Big5).String(); got != "中文\n" {
		t.Errorf("按 Big5：%q", got)
	}
	if got := BaseBuffer([]byte("ascii 和中文\n"), textenc.ShiftJIS).String(); got != "ascii 和中文\n" {
		t.Errorf("按 Shift-JIS 解不通的应自动认：%q", got)
	}
	if got := BaseBuffer([]byte{1, 0, 2}, textenc.GB18030).String(); got != "\x01\x00\x02" {
		t.Errorf("二进制：%q", got)
	}
}

// 大文件（超过 8 MB）的 GB18030 不比对（照旧只读），手动换编码也只读。
func TestBigGB18030(t *testing.T) {
	unit := "// 一行中文注释\nfunc f() {}\n"
	data := gb(t, strings.Repeat(unit, MaxEditBytes/len(gb(t, unit))+1))
	var l Loaded
	l.decode(bytes.Clone(data), true, "")
	if !l.Big || l.Enc != textenc.GB18030 || l.Editable || l.Lossy || l.Buf == nil {
		t.Errorf("大的 GB18030：big %v %q 能编辑 %v lossy %v", l.Big, l.Enc, l.Editable, l.Lossy)
	}
	l = Loaded{}
	l.decode(bytes.Clone(data), true, textenc.Big5)
	if !l.Big || l.Enc != textenc.Big5 || l.Editable {
		t.Errorf("大文件按 Big5：%q 能编辑 %v", l.Enc, l.Editable)
	}
}

// Diff 标签两边和文件标签一样解码：GB18030 的文件不是一片替换字符，UTF-8 的 BOM 不显示成第一行的字；
// Raw 留着原样的字节（暂存几行时按它出补丁）；内容没变再读一遍不换模型。
func TestDiffDecodes(t *testing.T) {
	old, nw := gb(t, "第一行\n第二行\n"), gb(t, "第一行\n改过的第二行\n")
	d := NewDiff(t.TempDir(), git.Change{Kind: git.Unstaged, Code: 'M', Path: "a.txt"})
	dc := git.DiffContent{OldName: "a.txt", NewName: "a.txt", Old: old, New: nw}
	d.ApplyDiff(d.Start(), dc, nil, false)
	if d.DiffModel == nil {
		t.Fatalf("没有 diff：%q", d.Info)
	}
	if o, n := d.DiffModel.Old.String(), d.DiffModel.New.String(); o != "第一行\n第二行\n" || n != "第一行\n改过的第二行\n" {
		t.Errorf("GB18030 的 diff 两边 = %q / %q", o, n)
	}
	if !bytes.Equal(d.Raw[0], old) || !bytes.Equal(d.Raw[1], nw) {
		t.Error("Raw 要留着原样的字节")
	}
	if add, del := d.DiffModel.Stats(); add != 1 || del != 1 {
		t.Errorf("统计 +%d −%d，要 +1 −1", add, del)
	}
	same := d.DiffModel
	d.ApplyDiff(d.Start(), dc, nil, false)
	if d.DiffModel != same {
		t.Error("内容没变再读一遍换了模型（滚动位置、展开状态会丢）")
	}

	bom := append([]byte{0xEF, 0xBB, 0xBF}, "a\nb\n"...)
	d = NewDiff(t.TempDir(), git.Change{Kind: git.Unstaged, Code: 'M', Path: "b.txt"})
	d.ApplyDiff(d.Start(), git.DiffContent{OldName: "b.txt", NewName: "b.txt", Old: bom, New: append(bom, "c\n"...)}, nil, false)
	if d.DiffModel == nil || d.DiffModel.Old.String() != "a\nb\n" || d.DiffModel.New.String() != "a\nb\nc\n" {
		t.Errorf("带 BOM 的 diff：%+v", d.DiffModel)
	}

	// M48：CRLF 的文件缓冲区里是 \n，解出来的字还带 \r：再读一遍也要认出没变，不换模型（选中的行不丢）
	d = NewDiff(t.TempDir(), git.Change{Kind: git.Unstaged, Code: 'M', Path: "c.txt"})
	crlf := git.DiffContent{OldName: "c.txt", NewName: "c.txt", Old: []byte("a\r\nb\r\n"), New: []byte("a\r\nc\r\n")}
	d.ApplyDiff(d.Start(), crlf, nil, false)
	if d.DiffModel == nil {
		t.Fatalf("没有 diff：%q", d.Info)
	}
	same = d.DiffModel
	d.ApplyDiff(d.Start(), crlf, nil, false)
	if d.DiffModel != same {
		t.Error("CRLF 的文件内容没变再读一遍换了模型")
	}
	d.ApplyDiff(d.Start(), git.DiffContent{OldName: "c.txt", NewName: "c.txt", Old: crlf.Old, New: []byte("a\r\nd\r\n")}, nil, false)
	if d.DiffModel == same || !strings.Contains(d.DiffModel.New.String(), "d") {
		t.Error("CRLF 的文件内容变了要换模型")
	}
}
