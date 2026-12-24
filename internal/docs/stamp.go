package docs

import "github.com/lemoeade/grove/internal/text"

// Stamp 是标签某一刻的文字：哪一次读的、哪个缓冲区、第几版。向别处要东西（语言服务器、格式化）之前记一个，回来时
// Same 才能把里面的位置、改动用上去。
type Stamp struct {
	d   *Doc
	buf *text.Buffer
	gen int
	ver uint64
}

// Stamp 记下 d 现在的文字。
func (d *Doc) Stamp() Stamp {
	st := Stamp{d: d, buf: d.Buf, gen: d.Gen.Count()}
	if d.Buf != nil {
		st.ver = d.Buf.Version()
	}
	return st
}

// Doc 是哪个标签。
func (st Stamp) Doc() *Doc { return st.d }

// Same 是标签还在、没重读、没换缓冲区，文字也一个字没动。
func (st Stamp) Same() bool { return st.SameBuf() && (st.buf == nil || st.buf.Version() == st.ver) }

// SameBuf 是没重读、没换缓冲区；文字可以改过。
func (st Stamp) SameBuf() bool { return st.d.Gen.Is(st.gen) && st.d.Buf == st.buf }
