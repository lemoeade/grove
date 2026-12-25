package fonts

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestPick(t *testing.T) {
	if got := Pick("", withMeslo); got != "MesloLGS Nerd Font Mono" {
		t.Fatalf("装了 Meslo 时应该用它，得到 %q", got)
	}
	if got := Pick("Hack", withMeslo); got != "Hack" {
		t.Fatalf("WORKBENCH_FONT 应该优先，得到 %q", got)
	}
	other := []ui.FontFamily{{Name: "Menlo", Monospaced: true}, {Name: "0xProto Nerd Font Mono", Monospaced: true}}
	if got := Pick("", other); got != "0xProto Nerd Font Mono" {
		t.Fatalf("别的 Nerd Font 等宽家族也应该用，得到 %q", got)
	}
	// 没有系统 Nerd Font 时退到自带字体（go test 下从上级目录的 resources/fonts 读）。
	if got := Pick("", []ui.FontFamily{{Name: "Menlo", Monospaced: true}}); got != Bundled {
		t.Fatalf("没有系统 Nerd Font 时应该用自带字体，得到 %q", got)
	}
	t.Logf("这台机器会用 %q", Mono())
}

func TestHanFor(t *testing.T) {
	for _, c := range []struct {
		langs []string
		want  string
	}{
		{nil, "PingFang SC"},
		{[]string{"en-US", "zh-Hans-CN"}, "PingFang SC"},
		{[]string{"en-US", "zh-Hant-TW", "zh-Hans-CN"}, "PingFang TC"},
		{[]string{"zh-Hant-HK"}, "PingFang HK"},
		{[]string{"ja-JP", "zh-Hans-CN"}, "Hiragino Sans"},
		{[]string{"ko-KR"}, "Apple SD Gothic Neo"},
	} {
		if got := HanFor(c.langs); got != c.want {
			t.Errorf("%v：得到 %q，应为 %q", c.langs, got, c.want)
		}
	}
}

// 自带字体的文件是映射进来的（不占 Go 的堆）：读到的内容和文件一样；空文件映射不了，退回整个读，还是空的；没有的文件报错。
func TestFileData(t *testing.T) {
	dir := t.TempDir()
	want := bytes.Repeat([]byte("字体 font\n"), 40000) // 比一页大得多
	p := filepath.Join(dir, "a.ttf")
	if err := os.WriteFile(p, want, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := fileData(p)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("读到 %d 字节（%v），应是 %d 字节", len(got), err, len(want))
	}
	empty := filepath.Join(dir, "empty.ttf")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := fileData(empty); err != nil || len(got) != 0 {
		t.Errorf("空文件：%d 字节，%v", len(got), err)
	}
	if _, err := fileData(filepath.Join(dir, "没有.ttf")); err == nil {
		t.Errorf("没有的文件应报错")
	}
}

// 自带字体的数据不进 Go 的堆：是映射进来的。整个读进堆里的话两个文件 5 MB 多，连同垃圾回收留的余量，
// 应用自己的内存要多占 7 MB 左右。
func TestBundledFontOffHeap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("这个系统上字体是整个读进来的")
	}
	files, _ := filepath.Glob("../../resources/fonts/*.ttf")
	if len(files) == 0 {
		t.Skip("这里找不到 resources/fonts")
	}
	heap := func() int64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	before := heap()
	var all [][]byte
	size := 0
	for _, f := range files {
		data, err := fileData(f)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, data)
		size += len(data)
	}
	grew := heap() - before
	if size < 4<<20 {
		t.Fatalf("自带字体一共只有 %d 字节，应有 5 MB 多", size)
	}
	if grew > 1<<20 {
		t.Errorf("读了 %d 字节的字体，Go 的堆多了 %d 字节：应是映射进来的，不进堆", size, grew)
	}
	runtime.KeepAlive(all)
}

// fresh 把挑字体的状态清掉，列系统家族换成 families（返回列了几次），核对提前到 after 之后；测试完还原。
func fresh(t *testing.T, families []ui.FontFamily, after time.Duration) *atomic.Int32 {
	t.Helper()
	oldList, oldAfter := listFamilies, recheckAfter
	n := new(atomic.Int32)
	listFamilies = func() []ui.FontFamily { n.Add(1); return families }
	recheckAfter = after
	clear := func() {
		monoMu.Lock()
		mono = ""
		monoMu.Unlock()
	}
	clear()
	t.Setenv("WORKBENCH_FONT", "")
	t.Cleanup(func() {
		time.Sleep(2 * after) // 约好的核对跑完再还原
		listFamilies, recheckAfter = oldList, oldAfter
		clear()
	})
	return n
}

var withMeslo = []ui.FontFamily{{Name: "Menlo", Monospaced: true}, {Name: "MesloLGS Nerd Font Mono", Monospaced: true}}

// 启动时记着上次挑的：Mono 马上是它，不列系统的字体家族（那几十毫秒在第一个窗口之前）；窗口出来以后核对，没变就什么都不做。
func TestRememberUsesLast(t *testing.T) {
	listed := fresh(t, withMeslo, 30*time.Millisecond)
	changed := make(chan string, 1)
	Remember("MesloLGS Nerd Font Mono", func(name string) { changed <- name })
	if got := Mono(); got != "MesloLGS Nerd Font Mono" || listed.Load() != 0 {
		t.Fatalf("Mono() = %q，列了 %d 次：应先用记着的、不列", got, listed.Load())
	}
	for i := 0; i < 200 && listed.Load() == 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if listed.Load() != 1 {
		t.Fatalf("过后应在后台核对一次，列了 %d 次", listed.Load())
	}
	select {
	case name := <-changed:
		t.Errorf("挑出来的没变，不该说变了（%q）", name)
	case <-time.After(50 * time.Millisecond):
	}
	if got := Mono(); got != "MesloLGS Nerd Font Mono" {
		t.Errorf("核对之后 Mono() = %q", got)
	}
}

// 记着的那个字体这期间删了（或者装了更靠前的）：先用记着的，核对之后换成现在挑出来的，说一声好记下来、重画。
func TestRememberStale(t *testing.T) {
	listed := fresh(t, withMeslo, 30*time.Millisecond)
	changed := make(chan string, 1)
	Remember("Hack Nerd Font Mono", func(name string) { changed <- name })
	if got := Mono(); got != "Hack Nerd Font Mono" || listed.Load() != 0 {
		t.Fatalf("Mono() = %q，列了 %d 次：应先用记着的、不列", got, listed.Load())
	}
	select {
	case name := <-changed:
		if name != "MesloLGS Nerd Font Mono" || Mono() != name {
			t.Errorf("核对之后说的是 %q，Mono() = %q，应都是 MesloLGS Nerd Font Mono", name, Mono())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("记着的字体不在了，核对之后没说变了")
	}
}

// 没记过（第一次用、老版本的 state.json）：当场挑，挑出来的当场交回去记下，之后不再核对。
func TestRememberFirstLaunch(t *testing.T) {
	listed := fresh(t, withMeslo, 30*time.Millisecond)
	var got []string
	Remember("", func(name string) { got = append(got, name) })
	if len(got) != 1 || got[0] != "MesloLGS Nerd Font Mono" || Mono() != got[0] || listed.Load() != 1 {
		t.Fatalf("交回 %q，Mono() = %q，列了 %d 次", got, Mono(), listed.Load())
	}
	time.Sleep(80 * time.Millisecond)
	if listed.Load() != 1 {
		t.Errorf("当场挑过了，不用再核对；列了 %d 次", listed.Load())
	}
}

// WORKBENCH_FONT 指定了的：不看记着的，不列、不核对、不记。
func TestRememberForced(t *testing.T) {
	listed := fresh(t, withMeslo, 10*time.Millisecond)
	t.Setenv("WORKBENCH_FONT", "Hack")
	Remember("MesloLGS Nerd Font Mono", func(name string) { t.Errorf("指定了字体不该记 %q", name) })
	if got := Mono(); got != "Hack" {
		t.Errorf("Mono() = %q，应是指定的 Hack", got)
	}
	time.Sleep(40 * time.Millisecond)
	if listed.Load() != 0 {
		t.Errorf("指定了字体不用列系统的家族，列了 %d 次", listed.Load())
	}
}

// 记着的是自带字体：先把它注册上（不然第一帧里没有这个家族），核对时系统里还是没有 Nerd Font，照旧。
func TestRememberBundled(t *testing.T) {
	if !Load() {
		t.Skip("这里找不到 resources/fonts")
	}
	listed := fresh(t, []ui.FontFamily{{Name: "Menlo", Monospaced: true}}, 20*time.Millisecond)
	Remember(Bundled, func(name string) { t.Errorf("没变，不该说变了（%q）", name) })
	if got := Mono(); got != Bundled || listed.Load() != 0 {
		t.Fatalf("Mono() = %q，列了 %d 次", got, listed.Load())
	}
	for i := 0; i < 200 && listed.Load() == 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if got := Mono(); got != Bundled {
		t.Errorf("核对之后 Mono() = %q", got)
	}
}
