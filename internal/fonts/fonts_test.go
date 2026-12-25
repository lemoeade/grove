package fonts

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestPick(t *testing.T) {
	withMeslo := []ui.FontFamily{{Name: "Menlo", Monospaced: true}, {Name: "MesloLGS Nerd Font Mono", Monospaced: true}}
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
