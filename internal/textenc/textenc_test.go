package textenc

import (
	"bytes"
	"encoding/json"
	"maps"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/encoding/unicode"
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

func decodeWith(t testing.TB, e encoding.Encoding, b []byte) string {
	t.Helper()
	s, err := e.NewDecoder().Bytes(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(s)
}

func gb(t testing.TB, s string) []byte { return encodeWith(t, simplifiedchinese.GB18030, s) }

func TestDecode(t *testing.T) {
	lone := append(gb(t, "中文"), 0x80, '\n') // 单独的 0x80 读成 €，编回去是 A2 E3
	for _, c := range []struct {
		name     string
		data     []byte
		text     string
		enc      Encoding
		editable bool
	}{
		{"UTF-8", []byte("中文\n"), "中文\n", UTF8, true},
		{"空文件", nil, "", UTF8, true},
		{"UTF-8 BOM", append([]byte{0xEF, 0xBB, 0xBF}, "a\n"...), "a\n", UTF8BOM, true},
		{"UTF-16 LE", []byte{0xFF, 0xFE, 'h', 0, 'i', 0}, "hi", UTF16LE, true},
		{"UTF-16 BE", []byte{0xFE, 0xFF, 0, 'h', 0, 'i'}, "hi", UTF16BE, true},
		{"UTF-16 LE 代理对", []byte{0xFF, 0xFE, 0x3D, 0xD8, 0x00, 0xDE}, "😀", UTF16LE, true},
		// M49：不完整的 UTF-16（多一个字节、单独的代理项）只读，存回去会丢字节
		{"UTF-16 LE 多一个字节", []byte{0xFF, 0xFE, 'h', 0, 'i'}, "h\uFFFD", UTF16LE, false},
		{"UTF-16 BE 单独的高代理项", []byte{0xFE, 0xFF, 0, 'h', 0xD8, 0x3D, 0, 'i'}, "h\uFFFDi", UTF16BE, false},
		{"UTF-16 LE 单独的低代理项", []byte{0xFF, 0xFE, 0x00, 0xDE, 'i', 0}, "\uFFFDi", UTF16LE, false},
		{"FF FE 开头的二进制", []byte{0xFF, 0xFE, 1, 0, 0x00, 0xDE, 2}, "", Binary, false},
		{"GB18030", gb(t, "你好，世界\n"), "你好，世界\n", GB18030, true},
		{"GB18030 单独的 0x80", lone, "中文€\n", GB18030, false},
		{"Big5", encodeWith(t, traditionalchinese.Big5, zhtText+"\n"), zhtText + "\n", Big5, true}, // 老编码都能编辑
		{"二进制", []byte{1, 0, 2}, "", Binary, false},
		{"认不出", []byte{0x80, 0x80, 0xFF}, "\x80\x80\xFF", Unknown, false},
	} {
		text, enc, editable := Decode(c.data)
		if text != c.text || enc != c.enc || editable != c.editable {
			t.Errorf("%s：%q %q %v，应为 %q %q %v", c.name, text, enc, editable, c.text, c.enc, c.editable)
		}
	}
	for _, e := range []Encoding{"", UTF8, UTF8BOM, UTF16LE, UTF16BE, GB18030, Big5, ShiftJIS, EUCKR, EUCJP, Windows1252, ISO88591} {
		if !e.Writable() || Encode("x", e) == nil {
			t.Errorf("%q 应能写回", e)
		}
	}
	for _, e := range []Encoding{UTF16LENoBOM, UTF16BENoBOM, Unknown, Binary} {
		if e.Writable() || Encode("x", e) != nil {
			t.Errorf("%q 应只读、不编码", e)
		}
	}
	if Encoding("").Label() != "UTF-8" || UTF16LENoBOM.Label() != "UTF-16 LE（无 BOM）" {
		t.Errorf("写法：%q %q", Encoding("").Label(), UTF16LENoBOM.Label())
	}
	if UTF8BOM.Family() != UTF8 || UTF16BENoBOM.Family() != UTF16BE || Unknown.Family() != "" || Big5.Family() != Big5 {
		t.Error("Family 不对")
	}
}

// 不是 UTF-8 的中日韩文字：长的按假名、谚文（和常用音节）、第二字节挑；短的（非 ASCII 少于 8 个）按 GB18030、Big5…取第一个解得通的。
func TestDetectCJK(t *testing.T) {
	code := func(s string) string { return "package x\n\n// " + s + "\nfunc f() {}\n" }
	for _, c := range []struct {
		name string
		data []byte
		text string
		enc  Encoding
	}{
		{"简体", gb(t, zhsText), zhsText, GB18030},
		{"简体（GBK 扩展字）", gb(t, zhxText), zhxText, GB18030},
		{"简体代码", gb(t, code(zhsText)), code(zhsText), GB18030},
		{"繁体", encodeWith(t, traditionalchinese.Big5, zhtText), zhtText, Big5},
		{"繁体代码", encodeWith(t, traditionalchinese.Big5, code(zhtText)), code(zhtText), Big5},
		{"GBK 里的繁体", gb(t, zhtText), zhtText, GB18030},
		{"日文", encodeWith(t, japanese.ShiftJIS, jaText), jaText, ShiftJIS},
		{"韩文", encodeWith(t, korean.EUCKR, koText), koText, EUCKR},
		{"短的", gb(t, "// 中文\n"), "// 中文\n", GB18030},
		// 短的 Big5 也先按 GB18030（A4A4 在 GB18030 里是假名），会认错，手动换
		{"短的 Big5", encodeWith(t, traditionalchinese.Big5, "中文"), decodeWith(t, simplifiedchinese.GB18030, encodeWith(t, traditionalchinese.Big5, "中文")), GB18030},
	} {
		text, enc, _ := Decode(c.data)
		if enc != c.enc || text != c.text {
			t.Errorf("%s：认成 %q %q，应为 %q", c.name, enc, text, c.enc)
		}
	}
}

// uiStrings 是本项目的中文界面字符串：en.json 的键（代码里的中文原文），排好序，一条一行。
func uiStrings(t *testing.T) []string {
	raw, err := os.ReadFile("../i18n/en.json")
	if err != nil {
		t.Fatal(err)
	}
	var en map[string]string
	if err := json.Unmarshal(raw, &en); err != nil {
		t.Fatal(err)
	}
	return slices.Sorted(maps.Keys(en))
}

// 本项目的中文界面字符串按 GB18030 编，切成 1、3、10、40 行一段，都要认成 GB18030：GB2312 的一级字多半落在 EUC-KR 的谚文区，
// 短的一段能有 100% 的"谚文"（koCommon 那条防的就是这个）。
func TestDetectCorpus(t *testing.T) {
	lines := uiStrings(t)
	for _, size := range []int{1, 3, 10, 40} {
		var n, wrong int
		for i := 0; i+size <= len(lines); i += size {
			chunk := strings.Join(lines[i:i+size], "\n")
			data := gb(t, chunk)
			if utf8.Valid(data) {
				continue
			}
			n++
			if text, enc, _ := Decode(data); enc != GB18030 || text != chunk {
				if wrong++; wrong <= 3 {
					t.Errorf("%d 行一段：%q 认成 %q", size, chunk, enc)
				}
			}
		}
		if n < 30 && size < 40 || wrong > 0 {
			t.Errorf("%d 行一段：%d 段错了 %d 段", size, n, wrong)
		}
	}
}

// 超过 64 KB 的只拿前 64 KB 挑（切在 ASCII 后面，不切开字）；挑定的后面解不通，试下一个，都不行是未知。
func TestDetectSample(t *testing.T) {
	long := strings.Repeat(zhsText, 1+cjkSample/len(gb(t, zhsText))) // 没有换行，64 KB 那里正好在字中间也没关系
	data := gb(t, long+"\n")
	if len(data) <= cjkSample {
		t.Fatalf("样本只有 %d 字节", len(data))
	}
	if text, enc, editable := Decode(data); enc != GB18030 || text != long+"\n" || !editable {
		t.Errorf("长的：%q 能编辑 %v", enc, editable)
	}
	if text, enc, _ := Decode(append(data, 0xFF)); enc != Unknown || text != string(data)+"\xFF" {
		t.Errorf("后面坏了：认成 %q", enc)
	}
}

// 没有 BOM 的 UTF-16：ASCII 多的一边全是 NUL；只读。二进制（PNG 头、可执行文件、随机字节、小整数数组）不能认成它。
func TestDetectUTF16NoBOM(t *testing.T) {
	src := "package x\n\n// 读配置文件\nfunc f() int { return 1 }\n"
	for _, c := range []struct {
		order unicode.Endianness
		enc   Encoding
	}{{unicode.LittleEndian, UTF16LENoBOM}, {unicode.BigEndian, UTF16BENoBOM}} {
		data := encodeWith(t, unicode.UTF16(c.order, unicode.IgnoreBOM), src)
		if text, enc, editable := Decode(data); enc != c.enc || text != src || editable {
			t.Errorf("%s：认成 %q 能编辑 %v，%q", c.enc, enc, editable, text)
		}
	}
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n', 0, 0, 0, 0x0D, 'I', 'H', 'D', 'R', 0, 0, 1, 0, 0, 0, 1, 0, 8, 6, 0, 0, 0}
	exe, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	rnd := make([]byte, 64<<10)
	r := rand.New(rand.NewPCG(1, 2))
	for i := range rnd {
		rnd[i] = byte(r.Uint32())
	}
	var ints []byte
	for i := range 2000 {
		ints = append(ints, byte(i%7), 0) // 0–6 的 uint16 小端
	}
	for name, data := range map[string][]byte{"PNG": png, "可执行文件": exe[:min(len(exe), 64<<10)], "随机": rnd, "小整数": ints} {
		if _, enc, _ := Decode(data); enc != Binary {
			t.Errorf("%s 认成了 %q", name, enc)
		}
	}
}

// 量：6 MB 的 GB18030 从读到能编辑，以前（只解码）和现在（前 64 KB 四种都试 + 解码 + 编回去比一遍）各多久。
// WORKBENCH_MEASURE=1 才跑。
func TestMeasureGB18030(t *testing.T) {
	if os.Getenv("WORKBENCH_MEASURE") == "" {
		t.Skip("WORKBENCH_MEASURE=1 才量")
	}
	unit := "\t// " + zhsText + "\n\tif err := load(path); err != nil {\n\t\treturn err\n\t}\n"
	data := gb(t, strings.Repeat(unit, 6<<20/len(gb(t, unit))+1))
	old := func() {
		if !utf8.Valid(data) {
			s, err := simplifiedchinese.GB18030.NewDecoder().Bytes(data)
			_ = err == nil && !bytes.ContainsRune(s, utf8.RuneError) && len(string(s)) > 0
		}
	}
	nw := func() {
		if r := DecodeWith(data, "", false, true); r.Enc != GB18030 || !r.Editable {
			t.Fatalf("认成 %q 能编辑 %v", r.Enc, r.Editable)
		}
	}
	median := func(f func()) time.Duration {
		var ds []time.Duration
		for range 7 {
			t0 := time.Now()
			f()
			ds = append(ds, time.Since(t0))
		}
		slices.Sort(ds)
		return ds[len(ds)/2]
	}
	o, n := median(old), median(nw)
	t.Logf("%.1f MB GB18030：以前 %v，现在 %v，多了 %v", float64(len(data))/(1<<20), o, n, n-o)
}

// kanaMost、hangulMost 是上限：每个双字节都解一遍，解得通的是一个非 ASCII 的字，全角假名只在 81–83 开头的里、谚文只在 hangulPair 里。
func TestKanaHangulMost(t *testing.T) {
	one := func(enc Encoding, b ...byte) (rune, bool) {
		out, err := enc.codec().NewDecoder().Bytes(b)
		if err != nil || bytes.ContainsRune(out, utf8.RuneError) {
			return 0, false
		}
		r, size := utf8.DecodeRune(out)
		if size != len(out) {
			t.Fatalf("%s % X 解出 %q", enc, b, out)
		}
		return r, true
	}
	for c0 := 0x80; c0 <= 0xff; c0++ {
		if r, ok := one(ShiftJIS, byte(c0)); ok && (r < 0x80 || isKana(r)) {
			t.Errorf("Shift-JIS %X → %U", c0, r)
		}
		for c1 := 0x40; c1 <= 0xff; c1++ {
			if c0 >= 0x81 && c0 < 0xa0 || c0 >= 0xe0 && c0 < 0xfd {
				if r, ok := one(ShiftJIS, byte(c0), byte(c1)); ok && (r < 0x80 || isKana(r) && c0 > 0x83) {
					t.Errorf("Shift-JIS %X%X → %U", c0, c1, r)
				}
			}
			if r, ok := one(EUCKR, byte(c0), byte(c1)); ok && (r < 0x80 || isHangul(r) && !hangulPair(byte(c0), byte(c1))) {
				t.Errorf("EUC-KR %X%X → %U", c0, c1, r)
			}
		}
	}
}

// 跳过挑不上的和每种都解一遍挑出来的一样：界面字符串、几种样本随便切开拼起来、随机字节、超过样本长度的。
func TestPickSkip(t *testing.T) {
	var cases [][]byte
	lines := uiStrings(t)
	for _, size := range []int{1, 3, 10, 40} {
		for i := 0; i+size <= len(lines); i += size {
			cases = append(cases, gb(t, strings.Join(lines[i:i+size], "\n")))
		}
	}
	pieces := [][]byte{gb(t, zhsText), gb(t, zhxText), gb(t, zhtText), gb(t, jaText), gb(t, koText),
		encodeWith(t, traditionalchinese.Big5, zhtText), encodeWith(t, japanese.ShiftJIS, jaText), encodeWith(t, korean.EUCKR, koText),
		encodeWith(t, japanese.ShiftJIS, "ｾｯﾃｲ ﾌｧｲﾙ")}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 5000 {
		var b []byte
		for range 1 + rng.IntN(4) {
			p := pieces[rng.IntN(len(pieces))]
			i := rng.IntN(len(p))
			b = append(append(b, p[i:i+rng.IntN(len(p)-i+1)]...), " \n"[rng.IntN(2)])
		}
		cases = append(cases, b)
	}
	for range 2000 {
		b := make([]byte, 1+rng.IntN(64))
		for i := range b {
			b[i] = byte(0x80 + rng.IntN(0x80))
			if rng.IntN(4) == 0 {
				b[i] = byte(rng.IntN(0x80))
			}
		}
		cases = append(cases, b)
	}
	long := bytes.Repeat(gb(t, zhsText+"\n"), 1+cjkSample/len(gb(t, zhsText)))
	for _, tail := range [][]byte{{0x80}, {0xff}, pieces[5], pieces[6], pieces[7]} {
		cases = append(cases, append(slices.Clip(long), tail...))
	}
	for _, p := range pieces[5:8] {
		cases = append(cases, append(bytes.Repeat(p, 1+cjkSample/len(p)), 0x80))
	}
	for _, c := range cases {
		text, enc := pickFrom(c, true)
		if want, wenc := pickFrom(c, false); enc != wenc || text != want {
			t.Fatalf("% X：跳过的认成 %q，每种都解认成 %q", c, enc, wenc)
		}
	}
}

// 原样的 UTF-8 借用读到的字节（owned）；Decode 不拿走调用方的字节，得拷一份。
func TestDecodeBorrows(t *testing.T) {
	data := []byte("package x\n")
	r := DecodeWith(data, "", true, true)
	if text := r.Text; r.Enc != UTF8 || text != "package x\n" || unsafe.StringData(text) != &data[0] {
		t.Error("UTF-8 的文字应直接借用读到的字节")
	}
	if text, _, _ := Decode(data); unsafe.StringData(text) == &data[0] {
		t.Error("Decode 不该借用调用方的字节")
	}
}

// UTF-32 LE（FF FE 00 00）不能误认成 UTF-16 LE；损坏的 UTF-8 BOM 不能标成可编辑的干净 UTF-8；
// 超过 64 KB 且前 64 KB 里没有 < 0x30 字节的纯 CJK 也能正确认出。
func TestDecodeEdgeCases(t *testing.T) {
	// UTF-32 LE: BOM FF FE 00 00 + "hi"
	utf32LE := []byte{0xFF, 0xFE, 0x00, 0x00, 'h', 0, 0, 0, 'i', 0, 0, 0}
	if _, enc, editable := Decode(utf32LE); enc != Binary || editable {
		t.Errorf("UTF-32 LE 认成 %q editable=%v，应为 Binary false", enc, editable)
	}

	// 带 BOM 的 UTF-16 里有 DOS 的 EOF（\x1a）、BEL 等控制字符也还是可编辑的 UTF-16（只有 NUL 才说明是 UTF-32）
	for _, body := range []string{"hello world\r\n\x1a", "a\x07b\r\n"} {
		le := []byte{0xFF, 0xFE}
		be := []byte{0xFE, 0xFF}
		for _, r := range body {
			le = append(le, byte(r), 0)
			be = append(be, 0, byte(r))
		}
		for _, c := range []struct {
			data []byte
			enc  Encoding
		}{{le, UTF16LE}, {be, UTF16BE}} {
			if text, enc, editable := Decode(c.data); enc != c.enc || !editable || text != body {
				t.Errorf("%q：认成 %q editable=%v text=%q，要 %q 可编辑", body, enc, editable, text, c.enc)
			}
		}
	}

	// 损坏的 UTF-8 BOM：带 BOM 但正文有非法 UTF-8 字节，必须只读且 Broken=true
	badBOM := []byte{0xEF, 0xBB, 0xBF, 'o', 'k', 0xFF, '\n'}
	r := DecodeWith(badBOM, "", false, true)
	if r.Enc != UTF8BOM || !r.Broken || r.Editable {
		t.Errorf("损坏的 UTF-8 BOM：%+v，应为 UTF8BOM Broken=true Editable=false", r)
	}

	// 超过 64 KB 且全文件没有任何 < 0x30 字节（含奇数偏移切在双字节中间）
	pureCJK := "甲" + strings.Repeat("中文汉字测试编码识别", cjkSample/10)
	// 前面加 1 字节 'A' (0x41 >= 0x30) 让每个双字节字都从奇数偏移开始，使 65536 截断点恰好落在字符中间
	gbData := gb(t, "A"+pureCJK)
	if len(gbData) <= cjkSample {
		t.Fatalf("样本长度不够：%d", len(gbData))
	}
	for i := range cjkSample {
		if gbData[i] < 0x30 {
			t.Fatalf("样本第 %d 字节 %#x < 0x30，未覆盖无切点路径", i, gbData[i])
		}
	}
	if text, enc, editable := Decode(gbData); enc != GB18030 || !editable || text != "A"+pureCJK {
		t.Errorf("无 <0x30 切点的长 GB18030：enc=%q editable=%v len=%d", enc, editable, len(text))
	}
}

func FuzzTextEnc(f *testing.F) {
	f.Add([]byte(""))
	f.Add([]byte("hello\n中文\n"))
	f.Add([]byte{0xEF, 0xBB, 0xBF, 'a', '\n'})
	f.Add([]byte{0xEF, 0xBB, 0xBF, 0xFF, 0xFE})
	f.Add([]byte{0xFF, 0xFE, 0x00, 0x00, 'a', 0, 0, 0})
	f.Add([]byte{0xFF, 0xFE, 'h', 0, 'i', 0})
	f.Add([]byte{0xFE, 0xFF, 0, 'h', 0, 'i'})
	f.Add([]byte{0xD6, 0xD0, 0xCE, 0xC4, '\n'})
	f.Fuzz(func(t *testing.T, data []byte) {
		r := DecodeWith(data, "", false, true)
		_, _ = Sniff(data)
		if r.Editable {
			enc := Encode(r.Text, r.Enc)
			if !bytes.Equal(enc, data) {
				t.Fatalf("Editable=true (%q) 但往返编码不一致：%d vs %d 字节", r.Enc, len(enc), len(data))
			}
		}
	})
}

func TestIsBinary(t *testing.T) {
	if IsBinary([]byte("中文\n")) || !IsBinary([]byte{'a', 0, 'b'}) {
		t.Error("IsBinary 判断错")
	}
	// 只看前 8000 字节：后面的 NUL 不算
	late := append(bytes.Repeat([]byte("a"), 8000), 0)
	if IsBinary(late) || !IsBinary(late[1:]) {
		t.Error("IsBinary 该只看前 8000 字节")
	}
}
