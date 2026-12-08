package docs

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lemoeade/grove/internal/files"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/highlight"
	"github.com/lemoeade/grove/internal/i18n"
	"github.com/lemoeade/grove/internal/text"
	"github.com/lemoeade/grove/internal/textenc"
)

// ReadCompare 在后台读比较标签的两边（右边 right 为 "" 时用 clip）：超过 git.MaxDiffBytes 的 TooLarge、有 NUL 的 Binary，
// 文字按编辑器认的编码解成 UTF-8。语言按两边的文件名认（剪贴板跟左边）。
func ReadCompare(left, right string, clip []byte) (git.DiffContent, error) {
	dc := git.DiffContent{OldName: left, NewName: right}
	read := func(p string) ([]byte, error) {
		fp, fi, err := files.OpenRegular(p)
		if err != nil {
			if errors.Is(err, files.ErrNotRegular) {
				if st, serr := os.Stat(p); serr == nil && st.IsDir() {
					return nil, fmt.Errorf(i18n.T("%s 是目录"), p)
				}
			}
			return nil, err
		}
		defer fp.Close()
		if fi.Size() > git.MaxDiffBytes {
			dc.TooLarge = true
			return nil, nil
		}
		b, err := io.ReadAll(io.LimitReader(fp, git.MaxDiffBytes+1))
		if err != nil {
			return nil, err
		}
		if len(b) > git.MaxDiffBytes {
			dc.TooLarge = true
			return nil, nil
		}
		return b, nil
	}
	old, err := read(left)
	if err != nil {
		return dc, err
	}
	nw := clip
	if right == "" {
		dc.NewName = left
		dc.TooLarge = dc.TooLarge || len(clip) > git.MaxDiffBytes
	} else if nw, err = read(right); err != nil {
		return dc, err
	}
	if dc.TooLarge {
		return dc, nil
	}
	if git.IsBinary(old) || git.IsBinary(nw) {
		dc.Binary = true
		return dc, nil
	}
	o, _ := textenc.Sniff(old)
	n, _ := textenc.Sniff(nw)
	dc.Old, dc.New = []byte(o), []byte(n)
	return dc, nil
}

// Loaded 是后台读好的东西，交给 Apply* 放进标签：解码、建缓冲区、读 HEAD 版本都在后台做完，主线程上只换指针。
type Loaded struct {
	Info     os.FileInfo
	Note     string // 不打开的说明（过大），原样放进 Info
	Image    bool   // 图片：Data 是原始字节，主线程上解码
	Hex      bool   // 十六进制 dump（二进制文件、以十六进制查看）：Buf 是建好的 dump，Total 是一共多少字节
	Total    int64
	Data     []byte // 只有图片留着；文本解码完就不要了
	Size     int64  // 读到的字节数
	Text     string // 解码好的文字（二进制为空）
	Enc      textenc.Encoding
	Editable bool
	Lossy    bool         // 见 Doc.Lossy
	Broken   bool         // 见 Doc.Broken
	Big      bool         // 超过 MaxEditBytes：只读，没读 HEAD 里的版本
	Buf      *text.Buffer // fresh 时在后台建好的缓冲区
	Base     *text.Buffer // HEAD（历史版本：父提交）里的版本，建好的；nil 为没有（或超过 MaxDiffBaseBytes）
	BaseSum  Sum          // HEAD 里那份原始字节的摘要（超过 MaxDiffBaseBytes 没建 Base 也记）
	Gone     string       // 历史版本：读不出来是因为这个提交不在了（GoneCommit）
	Err      error
	// base 是还没读的对比基准在哪（ReadFileText / ReadVersionText 留下的）：rev 为 "" 是不用读
	base struct{ root, rev, rel string }
}

// BasePending 是这份文字的对比基准还没读：先 Apply 文字，再在后台 LoadBase、主线程上 ApplyBase。
func (l *Loaded) BasePending() bool { return l.base.rev != "" }

// LoadBase 读 BasePending 记下的 HEAD（历史版本：父提交）里的那份，建成对比基准；不改 l，可以在后台和主线程读 l 同时调。
// 文件和那份有一个超过 MaxDiffBaseBytes 的只给摘要。
func (l *Loaded) LoadBase() (*text.Buffer, Sum) {
	if !l.BasePending() {
		return nil, Sum{}
	}
	blob := readBlob(l.base.root, l.base.rev, l.base.rel)
	sum := SumOf(blob)
	if !DiffBaseFits(l.Size, len(blob)) {
		return nil, sum
	}
	return BaseBufferAs(blob, l.Enc), sum
}

// blobReader 是读 HEAD 版本用的（git.Blob）；测试换成慢的，看文字是不是先出来（SetBlobReader）。
var blobReader atomic.Pointer[func(root, rev, rel string) []byte]

func readBlob(root, rev, rel string) []byte {
	if f := blobReader.Load(); f != nil {
		return (*f)(root, rev, rel)
	}
	return git.Blob(root, rev, rel)
}

// SetBlobReader 把读 HEAD 版本换成 f（nil 换回 git.Blob），返回换回原来的函数。只给测试用。
func SetBlobReader(f func(root, rev, rel string) []byte) (restore func()) {
	var p *func(root, rev, rel string) []byte
	if f != nil {
		p = &f
	}
	old := blobReader.Swap(p)
	return func() { blobReader.Store(old) }
}

// sizeNote 是 n 字节的文件不打开时的说明，开得了为空：文本最大 MaxViewBytes，图片最大 MaxEditBytes；
// onDisk 是磁盘上的文件（能用默认应用打开），不是的话（历史版本）只说不打开。
func sizeNote(n int64, image, onDisk bool) string {
	switch {
	case image && n > MaxEditBytes:
		return i18n.T("文件超过 8 MB，不打开")
	case n > MaxViewBytes && onDisk:
		return i18n.T("文件超过 64 MB，用默认应用打开")
	case n > MaxViewBytes:
		return i18n.T("文件超过 64 MB，不打开")
	}
	return ""
}

// decode 在后台按 enc（"" 为自动认）解码读到的 data 并拿走它（UTF-8 的文字直接借用这块内存，见 textenc.DecodeWith）；
// 不大的老编码（GB18030、Big5 等）编回去比一遍（Lossy）。fresh 时顺手建好缓冲区，大文件总是建（能编辑的文件变大成了 Big，也换新的缓冲区，不走 Reset）。
func (l *Loaded) decode(data []byte, fresh bool, enc textenc.Encoding) {
	l.Size, l.Big = int64(len(data)), len(data) > MaxEditBytes
	r := textenc.DecodeWith(data, enc, true, !l.Big)
	l.Text, l.Enc, l.Lossy, l.Broken = r.Text, r.Enc, r.Lossy, r.Broken
	l.Editable = r.Editable && !l.Big
	if l.Enc == textenc.Binary {
		l.hexify(data) // 二进制按十六进制看
		return
	}
	if fresh || l.Big {
		l.Buf = text.NewBuffer(l.Text)
	}
}

// readBase 当场读完 BasePending 记下的对比基准，放进 l.Base / l.BaseSum（ReadFileAs / ReadVersionAs 一步读完时用）。
func (l *Loaded) readBase() {
	l.Base, l.BaseSum = l.LoadBase()
	l.base.rev = ""
}

// DiffBaseFits 是 size 字节的文件和 base 字节的 HEAD 版本能不能对比：两份都不超过 MaxDiffBaseBytes
// （全删了、全换了的，diff 的代价看两份里大的那份）。
func DiffBaseFits(size int64, base int) bool {
	return size <= MaxDiffBaseBytes && base <= MaxDiffBaseBytes
}

// ReadFile 读磁盘上的文件并解码（过大的不读），仓库里的不大的文本同时读 HEAD 里的版本；fresh 是标签还没有缓冲区
// （或是大文件，重读也换一个新的）：在这里建好，主线程上只换指针。可以在后台调用。
func ReadFile(abs, root, rel string, fresh bool) Loaded { return ReadFileAs(abs, root, rel, fresh, "") }

// ReadFileAs 和 ReadFile 一样，但按 enc 解码（Doc.ForcedEnc；"" 为自动认）。
func ReadFileAs(abs, root, rel string, fresh bool, enc textenc.Encoding) Loaded {
	l := ReadFileText(abs, root, rel, fresh, enc)
	l.readBase()
	return l
}

// ReadFileText 和 ReadFileAs 一样，但不读 HEAD 里的版本，只记下要读（BasePending）：文字先放上，
// 基准在后台另读（LoadBase → ApplyBase），点文件不用等一个 git 进程。
func ReadFileText(abs, root, rel string, fresh bool, enc textenc.Encoding) Loaded {
	var l Loaded
	l.Info, l.Err = os.Stat(abs)
	if l.Err != nil {
		return l
	}
	l.Image = IsImage(abs)
	if l.Note = sizeNote(l.Info.Size(), l.Image, true); l.Note != "" {
		return l
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		l.Err = err
		return l
	}
	if l.Note = sizeNote(int64(len(data)), l.Image, true); l.Note != "" { // Stat 之后又变大了
		return l
	}
	if l.Image {
		l.Data, l.Size = data, int64(len(data))
		return l
	}
	l.Size = int64(len(data))
	l.decode(data, fresh, enc)
	if !l.Big && l.Enc != textenc.Binary && root != "" {
		l.base.root, l.base.rev, l.base.rel = root, "HEAD", rel
	}
	return l
}

// Start 开始一次（重）读，返回这次的编号。
func (d *Doc) Start() int {
	n := d.Gen.Next()
	d.Loading = d.Buf == nil && d.Image == nil && d.DiffModel == nil && d.ImgDiff == nil
	d.SlowLoad, d.BasePending = false, false
	d.Info = ""
	return n
}

// ApplyFile 把 ReadFile 的结果放进标签：文本进编辑器（已经开着的话保留撤销之外的状态），
// 图片解码，二进制给一句说明。gen 过期时什么都不做并返回 false。
func (d *Doc) ApplyFile(gen int, l Loaded) bool {
	if !d.Gen.Is(gen) {
		return false
	}
	d.Loading, d.Conflict = false, false
	switch {
	case l.Err != nil:
		d.Info = i18n.Tf("读取失败：%s", l.Err.Error())
		return true
	case l.Note != "":
		d.Info = l.Note
		return true
	}
	size := l.Info.Size()
	if !l.Hex && l.Size > 0 {
		size = l.Size
	}
	d.Mtime, d.Size, d.Mode = l.Info.ModTime(), size, l.Info.Mode().Perm()
	switch {
	case l.Hex:
		d.applyHex(l)
	case l.Image:
		img, err := decodeImage(l.Data)
		if err != nil {
			d.Info = i18n.Tf("图片解码失败：%s", err.Error())
			return true
		}
		d.Image, d.Buf, d.Base, d.Big, d.Hex = img, nil, nil, false, false
	default:
		d.Hex = false
		d.Image, d.Enc, d.Big, d.Lossy, d.Broken = nil, l.Enc, l.Big, l.Lossy, l.Broken
		d.setText(l)
		d.readOnly = !l.Editable || d.Snapshot != 0 || d.Locked // 本地历史的那一份、硬性只读的只读
	}
	return true
}

// ReadVersion 读某次提交里的文件并解码，不大的同时读它在父提交里的样子（新加的文件没有）；fresh 同 ReadFile。
// 可以在后台调用。
func ReadVersion(root string, ch git.Change, fresh bool) Loaded {
	return ReadVersionAs(root, ch, fresh, "")
}

// ReadVersionAs 和 ReadVersion 一样，但按 enc 解码（"" 为自动认）。
func ReadVersionAs(root string, ch git.Change, fresh bool, enc textenc.Encoding) Loaded {
	l := ReadVersionText(root, ch, fresh, enc)
	l.readBase()
	return l
}

// ReadVersionText 和 ReadVersionAs 一样，但父提交里的那份只记下要读（BasePending），同 ReadFileText。
func ReadVersionText(root string, ch git.Change, fresh bool, enc textenc.Encoding) Loaded {
	var l Loaded
	data, err := git.Run(root, "cat-file", "blob", ch.Commit+":"+ch.Path)
	if err != nil {
		l.Err, l.Gone = err, GoneCommit(root, ch.Commit)
		return l
	}
	l.Image = IsImage(ch.Path)
	if l.Note = sizeNote(int64(len(data)), l.Image, false); l.Note != "" {
		return l
	}
	if l.Image { // 历史里的图片也能看
		l.Data, l.Size = data, int64(len(data))
		return l
	}
	l.decode(data, fresh, enc)
	if !l.Big && l.Enc != textenc.Binary && ch.Parent != "" && ch.Code != 'A' {
		l.base.root, l.base.rev, l.base.rel = root, ch.Parent, ch.Path
	}
	return l
}

// GoneCommit 是 shas 里已经不在仓库里的第一个提交（空的不算），都在、或 root 根本不是仓库时为 ""。
// 读提交里的东西失败之后才调，分清"提交没了"和别的错；可以在后台调用。
func GoneCommit(root string, shas ...string) string {
	if _, err := git.Run(root, "rev-parse", "--git-dir"); err != nil {
		return ""
	}
	for _, sha := range shas {
		if sha == "" {
			continue
		}
		if _, err := git.Run(root, "cat-file", "-e", sha+"^{commit}"); err != nil {
			return sha
		}
	}
	return ""
}

// CommitGoneNote 是提交 sha 不在了时标签上的说明（历史版本、提交里的 Diff，重开会话和 ⇧⌘T 时最常见）。
func CommitGoneNote(sha string) string {
	return i18n.Tf("提交 %s 已经不在了（可能被变基或清理掉了）", git.Short(sha))
}

// ApplyVersion 把 ReadVersion 的结果放进只读的编辑器。
func (d *Doc) ApplyVersion(gen int, l Loaded) bool {
	if !d.Gen.Is(gen) {
		return false
	}
	d.Loading, d.Gone = false, l.Gone != ""
	switch {
	case d.Gone:
		d.Info = CommitGoneNote(l.Gone)
	case l.Err != nil:
		d.Info = i18n.Tf("读取失败：%s", l.Err.Error())
	case l.Note != "":
		d.Info = l.Note
	case l.Hex:
		d.Size = l.Size
		d.applyHex(l)
	case l.Image:
		img, err := decodeImage(l.Data)
		if err != nil {
			d.Info = i18n.Tf("图片解码失败：%s", err.Error())
			return true
		}
		d.Size, d.Image, d.Buf, d.Hex = l.Size, img, nil, false
	default:
		d.Size, d.Enc, d.Big, d.Lossy, d.Broken, d.Hex = l.Size, l.Enc, l.Big, l.Lossy, l.Broken, false
		d.setText(l)
		d.readOnly = true
	}
	return true
}

// ApplyDiff 把 git.LoadDiffContent 的结果放进 diff 视图；expand 为显示全文（界面下一帧把第一处改动滚进视图）。
func (d *Doc) ApplyDiff(gen int, dc git.DiffContent, err error, expand bool) bool {
	if !d.Gen.Is(gen) {
		return false
	}
	d.Loading = false
	d.Submodule = err == nil && dc.Submodule
	d.ImgDiff = nil
	f := d.EditDoc
	live := f != nil && f.Buf != nil && d.DiffModel != nil && d.DiffModel.New == f.Buf // 新的一边是文件的缓冲区，它自己跟着磁盘重读
	if live && f.Modified() && (err != nil || dc.Note != "" || dc.TooLarge || dc.Binary) {
		return true // 正改着、有没保存的字：别换成一句说明
	}
	switch {
	case err != nil:
		d.Info, d.DiffModel = i18n.Tf("读取失败：%s", err.Error()), nil
	case dc.Note != "":
		d.Info, d.DiffModel = dc.Note, nil
	case dc.TooLarge:
		d.Info, d.DiffModel = i18n.T("文件超过 2 MB，不显示 diff"), nil
	case d.Kind == Diff && IsImage(dc.NewName): // 图片并排看两边；读的时候按 MaxEditBytes 放宽（git.LoadDiffContentMax）
		d.Size, d.DiffModel, d.ImgDiff = int64(len(dc.New)), nil, imgSides(dc)
	case dc.Binary:
		d.Info, d.DiffModel = i18n.T("二进制文件，不显示 diff"), nil
	default:
		d.Size = int64(len(dc.New))
		d.Raw = [2][]byte{dc.Old, dc.New}
		// 两边和文件标签一样认编码、解码（Raw 留着原样的字节，暂存几行、几处时按它出补丁）
		ot, nt := diffSides(dc.Old, dc.New)
		if d.DiffModel != nil && bufIs(d.DiffModel.Old, ot) && (live || bufIs(d.DiffModel.New, nt)) {
			return true // 没变：保留滚动位置、展开状态和选中的行
		}
		old := text.NewBuffer(ot)
		if l := highlight.LanguageFor(dc.OldName); l != nil {
			old.SetLanguage(l)
		}
		nw := text.NewBuffer(nt)
		if l := highlight.LanguageFor(dc.NewName); l != nil {
			nw.SetLanguage(l)
		}
		if live { // 只有旧的一边变了（暂存了一块）：接着用那个缓冲区，光标在哪、滚到哪不动
			d.DiffModel = newDiffModel(old, f.Buf, d.DiffModel)
			d.DiffModel.Editable = true
			break
		}
		d.DiffModel, d.ToHunk = newDiffModel(old, nw, d.DiffModel), expand
	}
	return true
}

// StopEdit 让 Diff 放开手里的文件：新的一边换成那个缓冲区现在内容的一份拷贝。
func (d *Doc) StopEdit() {
	f := d.EditDoc
	d.EditDoc = nil
	if d.DiffModel == nil {
		return
	}
	d.DiffModel.Editable = false
	if f != nil && f.Buf != nil && d.DiffModel.New == f.Buf {
		nw := text.NewBuffer(f.Buf.String())
		if l := highlight.LanguageFor(d.Change.Path); l != nil {
			nw.SetLanguage(l)
		}
		d.DiffModel.New = nw
	}
}

// setText 把读到的内容放进标签：后台建好了缓冲区的（新标签、大文件重读）直接换上，否则重设原来的；
// 再换上 HEAD 里的版本。大文件重读换了缓冲区，光标留在原来那行（原来在最后一行的跟到新的最后一行；滚动 ged 自己留着）。
func (d *Doc) setText(l Loaded) {
	swap := l.Buf != nil && d.Buf != nil
	var at text.Pos
	if swap {
		at = d.CaretPos()
		if at.Line >= d.Buf.LineCount()-1 {
			at = text.Pos{Line: l.Buf.LineCount() - 1}
		}
	}
	fresh := d.Buf == nil || l.Buf != nil
	switch {
	case l.Buf != nil:
		d.Buf = l.Buf
	case d.Buf == nil:
		d.Buf = text.NewBuffer(l.Text)
	default:
		d.Buf.Reset(l.Text)
	}
	if fresh {
		if lang := d.language(); lang != nil {
			d.Buf.SetLanguage(lang)
		}
	}
	d.label = i18n.Tf("编辑 %s", d.Title)
	if d.BasePending = l.BasePending(); !d.BasePending {
		d.SetBase(l.Base, l.BaseSum)
	} else { // 基准还在后台读：重读的先留着原来的（HEAD 多半没变，改动标记不闪），新标签先占位
		d.holdGutter()
	}
	if swap {
		d.GoTo(at)
	}
	if d.Pending != nil {
		d.JumpTo(*d.Pending)
	}
}

// SetBase 换掉槽里的对比基准（BaseBuffer 建好的 HEAD 版本）和它的摘要；nil 为没有（新文件、仓库外、大文件），
// 有摘要没有基准的是超过 MaxDiffBaseBytes 没建（NoBase）。
func (d *Doc) SetBase(base *text.Buffer, sum Sum) {
	d.Base, d.BaseSum = base, sum
	d.NoBase = base == nil && sum.OK
	d.holdGutter()
}

// holdGutter 把槽里的基准交给编辑器。装订线有 DiffBase 才留改动条那 6 px：基准还没读到、仓库里
// 没有基准的（未跟踪、父提交里没有）拿文字自己占位，自己和自己比没有改动条，代码也不会在基准放上时横跳。
// 不和 HEAD 比的（大文件、NoBase、二进制、十六进制）不留这一条。
func (d *Doc) holdGutter() {
	d.diffBase = d.Base
	if d.Base == nil && d.Buf != nil && d.Root != "" && !d.NoBase && !d.Big && !d.Hex && d.Enc != textenc.Binary &&
		d.Buf.Len() <= MaxDiffBaseBytes {
		d.diffBase = d.Buf
	}
}

// ApplyBase 把后台读好的对比基准（Loaded.LoadBase）放上：这次读（gen）过期了（重读、改名重开）、
// 文字没放上（读失败、图片、十六进制）、已经不在等基准的什么都不做并返回 false。标签关掉了也没事：只改它自己。
func (d *Doc) ApplyBase(gen int, base *text.Buffer, sum Sum) bool {
	if !d.Gen.Is(gen) || !d.BasePending || d.Buf == nil {
		return false
	}
	d.BasePending = false
	d.SetBase(base, sum)
	return true
}

// language 是按标题认的语言（手动选了的用选的）；分词由 ged 在画的时候按预算做（大文件也一样）。
func (d *Doc) language() *text.Language {
	if d.Hex {
		return nil // dump 不高亮
	}
	var l *text.Language
	switch d.Lang {
	case "":
		l = highlight.LanguageFor(d.Title)
	case PlainLang:
		return nil
	default:
		l = highlight.LanguageNamed(d.Lang)
	}
	return l
}

// BaseBuffer 把 HEAD 里的版本（git.Blob 读到的原始字节，拿走它）和文件一样解码、建成缓冲区；nil 为没有。可以在后台调用。
func BaseBuffer(data []byte) *text.Buffer { return BaseBufferAs(data, "") }

// BaseBufferAs 和 BaseBuffer 一样，但先按文件的编码 enc 解（解得通才用，不然自动认）：短的 HEAD 版本自己认可能认成别的，
// 手动换的编码也跟着换。
func BaseBufferAs(data []byte, enc textenc.Encoding) *text.Buffer {
	if data == nil {
		return nil
	}
	r := textenc.Decoded{Enc: textenc.Binary}
	if enc != "" && enc != textenc.Unknown && enc != textenc.Binary {
		r = textenc.DecodeWith(data, enc, true, false)
	}
	if r.Broken || r.Enc == textenc.Binary {
		r = textenc.DecodeWith(data, "", true, false)
	}
	if r.Enc == textenc.Binary {
		r.Text = string(data)
	}
	return text.NewBuffer(r.Text)
}

// Sum 是一份原始字节的摘要（长度 + SHA-256），零值是"没有这份"（新文件、仓库外、大文件不读）。
type Sum struct {
	OK   bool
	Len  int
	Hash [sha256.Size]byte
}

// SumOf 是 data 的摘要；nil 为零值。可以在后台调用。
func SumOf(data []byte) Sum {
	if data == nil {
		return Sum{}
	}
	return Sum{OK: true, Len: len(data), Hash: sha256.Sum256(data)}
}

var errBufMismatch = errors.New("mismatch")

// eqWriter 边写边和目标字符串比对，发现第一个不同的字节就立刻停下，避免整篇拷贝。
// 实现 io.StringWriter，让 rope.WriteTo / io.WriteString 零分配直传绳块。
type eqWriter struct {
	want string
	pos  int
}

func (w *eqWriter) Write(p []byte) (int, error) {
	if len(p) > len(w.want)-w.pos || w.want[w.pos:w.pos+len(p)] != string(p) {
		return 0, errBufMismatch
	}
	w.pos += len(p)
	return len(p), nil
}

func (w *eqWriter) WriteString(s string) (int, error) {
	if len(s) > len(w.want)-w.pos || w.want[w.pos:w.pos+len(s)] != s {
		return 0, errBufMismatch
	}
	w.pos += len(s)
	return len(s), nil
}

// bufIs 是缓冲区 b 的文字是不是 s。nil 和空的算一样：新增文件的旧一边、删掉的文件的新一边 git 给 nil，
// 模型里是空缓冲区，不然这种 diff 每次刷新都重建（全文显示时还被拉回最后一处改动）。
// 缓冲区里的换行一律是 \n（每行原来的换行另记着），s 是带着 \r\n / \r 的原文：按每行自己的换行写出来再比，
// 不然 CRLF 的文件永远“变了”，每次刷新都换模型，选中的行、展开状态都丢（M48）。
func bufIs(b *text.Buffer, s string) bool {
	if b == nil {
		return s == ""
	}
	if b.Len() > len(s) { // 写出来只会更长（\n 换成 \r\n）
		return false
	}
	w := eqWriter{want: s}
	if _, err := b.WriteTo(&w); err != nil {
		return false
	}
	return w.pos == len(s)
}

// Stat 是磁盘上文件现在的修改时间和大小。可以在后台调用。
func Stat(abs string) (time.Time, int64, error) {
	fi, err := os.Stat(abs)
	if err != nil {
		return time.Time{}, 0, err
	}
	return fi.ModTime(), fi.Size(), nil
}

// ChangedOnDisk 是磁盘上的文件和上次读 / 写时不一样了。
func (d *Doc) ChangedOnDisk(mtime time.Time, size int64) bool {
	return !mtime.Equal(d.Mtime) || size != d.Size
}

// NeedsOverwrite 是保存前磁盘上的文件已经被别处改过（还没在冲突条里选"保留我的"）。冲突条亮着也算：
// 那时 Mtime 还是上次读 / 写时的，选了"保留我的"（KeepMine）才换成磁盘上的。
func (d *Doc) NeedsOverwrite() bool {
	if d.Mtime.IsZero() {
		return false
	}
	mt, sz, err := Stat(d.Abs)
	return err == nil && (!mt.Equal(d.Mtime) || sz != d.Size)
}

// Write 把缓冲区写回磁盘（保留原来的权限），成功后算已保存。
func (d *Doc) Write() error {
	if !d.Editable() || d.Kind != File {
		return errors.New(i18n.T("这个标签不能保存"))
	}
	return d.write(d.Enc)
}

// ConvertUTF8 把不是 UTF-8 的文件按 UTF-8 重写（只读条和编码菜单里的"转成 UTF-8…"，问过之后），之后可编辑。
func (d *Doc) ConvertUTF8() error {
	if !d.Convertible() {
		return errors.New(i18n.T("这个标签不能保存"))
	}
	if err := d.write(textenc.UTF8); err != nil {
		return err
	}
	d.Enc, d.ForcedEnc, d.Lossy, d.readOnly = textenc.UTF8, "", false, false
	return nil
}

// write 把缓冲区按 enc 编码（换行照原来的）写回 d.Abs，成功后算已保存。
func (d *Doc) write(enc textenc.Encoding) error {
	data, err := d.encode(enc)
	if err != nil {
		return err
	}
	mode := d.Mode
	if mode == 0 {
		mode = 0o644
	}
	if err := files.WriteAtomic(d.Abs, data, mode); err != nil { // 不原地截断：写到一半出事原文件还在
		return err
	}
	d.markSaved()
	d.Conflict = false
	if mt, size, err := Stat(d.Abs); err == nil {
		d.Mtime, d.Size = mt, size
	}
	return nil
}

// Encoded 是缓冲区现在的内容存盘时的字节（编码、换行照原来的）。
func (d *Doc) Encoded() ([]byte, error) { return d.encode(d.Enc) }

func (d *Doc) encode(enc textenc.Encoding) ([]byte, error) {
	var b bytes.Buffer
	if _, err := d.Buf.WriteTo(&b); err != nil {
		return nil, err
	}
	data := textenc.Encode(b.String(), enc)
	if data == nil {
		if n := textenc.Unencodable(b.String(), enc); n > 0 {
			return nil, &UnencodableError{Enc: enc, N: n}
		}
		return nil, fmt.Errorf(i18n.T("不能按 %s 保存"), enc.Label())
	}
	return data, nil
}

// UnencodableError 是保存时文字里有 N 个字按 Enc 写不进去（老编码，如 Shift_JIS 里的 emoji）：WriteDoc 问要不要转成 UTF-8 保存。
type UnencodableError struct {
	Enc textenc.Encoding
	N   int
}

func (e *UnencodableError) Error() string {
	return i18n.Tn("有 %d 个字 %s 写不了", e.N, e.Enc.Label())
}

// KeepMine 是冲突时选"保留我的"：下次保存直接覆盖，不再问。
func (d *Doc) KeepMine() {
	if mt, size, err := Stat(d.Abs); err == nil {
		d.Mtime, d.Size = mt, size
	}
	d.Conflict = false
}

// IsImage 按扩展名判断是不是能显示的图片。
func IsImage(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return true
	}
	return false
}

// HumanSize 是 1.5 KB 这样的大小。
func HumanSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
}

// diffSides 是 Diff 标签两边显示的文字：和文件一样认编码、解码（GB18030、Shift_JIS…解成看得懂的字，UTF-8 的 BOM 去掉；
// 二进制的原样）。老编码是猜的，两边各猜各的可能不一样（改动多、一边很短时），那样没改的行也会显示成改了：
// 旧的一边按新的那种解得通就跟新的。
func diffSides(old, nw []byte) (string, string) {
	o, n := textenc.DecodeWith(old, "", false, false), textenc.DecodeWith(nw, "", false, false)
	if o.Enc != n.Enc && o.Enc.Legacy() && n.Enc.Legacy() {
		if r := textenc.DecodeWith(old, n.Enc, false, false); !r.Broken && r.Enc == n.Enc {
			o = r
		}
	}
	side := func(r textenc.Decoded, raw []byte) string {
		if r.Enc == textenc.Binary {
			return string(raw)
		}
		return r.Text
	}
	return side(o, old), side(n, nw)
}
