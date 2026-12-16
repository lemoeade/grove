package workspace

import (
	"math"
	"testing"
)

// TestSaveBadFloat：存不进 JSON 的数（NaN、无穷）要报错，不能拿空内容盖掉已有的 state.json。
func TestSaveBadFloat(t *testing.T) {
	dir := t.TempDir()
	good := Default()
	good.SidebarW = 300
	if err := SaveState(dir, good); err != nil {
		t.Fatal(err)
	}
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		bad := Default()
		bad.SidebarW = float32(v)
		if err := SaveState(dir, bad); err == nil {
			t.Errorf("SidebarW = %v：应该报错", v)
		}
	}
	st, err := LoadState(dir)
	if err != nil || st.SidebarW != 300 {
		t.Errorf("出错之后读回来 SidebarW = %v（%v），要还是 300", st.SidebarW, err)
	}
}
