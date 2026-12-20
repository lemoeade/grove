package textenc

import "testing"

// BOM 就是 U+FEFF 的 UTF-8；BOMLen 只认开头完整的三个字节，string、[]byte 和以它们为底的类型都行。
func TestBOMLen(t *testing.T) {
	if BOM != "\ufeff" {
		t.Fatalf("BOM = %q", BOM)
	}
	type raw []byte
	for s, want := range map[string]int{"": 0, "\xef": 0, "\xef\xbb": 0, BOM: 3, BOM + "a": 3, BOM + BOM: 3, "a" + BOM: 0, "\xef\xbb\xbe": 0} {
		if got := BOMLen(s); got != want {
			t.Errorf("BOMLen(%q) = %d，要 %d", s, got, want)
		}
		if got := BOMLen([]byte(s)); got != want {
			t.Errorf("BOMLen([]byte(%q)) = %d，要 %d", s, got, want)
		}
		if got := BOMLen(raw(s)); got != want {
			t.Errorf("BOMLen(raw(%q)) = %d，要 %d", s, got, want)
		}
	}
}
