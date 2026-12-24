package docs

import (
	"testing"

	"github.com/lemoeade/grove/internal/text"
)

// 改了字、重读了、换了缓冲区都不是原来的文字了；改了字的还是那个缓冲区。
func TestStamp(t *testing.T) {
	d := &Doc{Document: &Document{Buf: text.NewBuffer("abc")}}
	st := d.Stamp()
	if !st.Same() || st.Doc() != d {
		t.Fatal("什么都没动，不是原来的文字了")
	}
	d.Buf.Edit(text.Edit{Start: 0, End: 0, Text: "x"})
	if st.Same() || !st.SameBuf() {
		t.Fatalf("改了一个字：Same %v SameBuf %v", st.Same(), st.SameBuf())
	}
	st = d.Stamp()
	d.Gen.Next()
	if st.Same() || st.SameBuf() {
		t.Fatal("重读了，还认成原来的文字")
	}
	st = d.Stamp()
	d.Buf = text.NewBuffer("abc")
	if st.Same() || st.SameBuf() {
		t.Fatal("换了缓冲区，还认成原来的文字")
	}
	if st = (&Doc{Document: &Document{}}).Stamp(); !st.Same() {
		t.Fatal("没有缓冲区的标签")
	}
}
