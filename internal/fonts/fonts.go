// Package fonts 挑终端、编辑器和 diff 用的等宽字体，必要时注册自带的 Nerd Font。
// 它是叶子包：app（终端字体）和 ui 都用它。
package fonts

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Bundled 是 resources/fonts 里自带的等宽字体（带 Nerd Font 图标）。
// 字体文件是映射进来的（fileData），不占 Go 的堆；Core Text 照它建的字体还是要占应用自己几 MB，
// 所以系统里装了 Nerd Font 时优先用系统的。
const Bundled = "JetBrainsMono Nerd Font"

// systemNerdFonts 是常见的 Nerd Font 家族，按偏好排序；装了哪个就用哪个。
var systemNerdFonts = []string{
	"JetBrainsMono Nerd Font Mono",
	"JetBrainsMono Nerd Font",
	"MesloLGS Nerd Font Mono",
	"MesloLGS Nerd Font",
	"MesloLGM Nerd Font Mono",
	"Hack Nerd Font Mono",
	"FiraCode Nerd Font Mono",
}

var (
	loadOnce sync.Once
	loaded   bool

	monoMu sync.Mutex
	mono   string // 挑好的等宽字体，空的是还没挑

	// 测试换掉的：列系统的字体家族、Remember 过多久再核对。
	listFamilies = ui.FontFamilies
	recheckAfter = time.Second
)

// Load 注册 resources/fonts 里的字体：打包后在 Contents/Resources/fonts，
// go test 和 go run 时从当前目录往上找 resources/fonts。
func Load() bool {
	loadOnce.Do(func() {
		var dirs []string
		if res, err := mygo.App.Path(mygo.PathResources); err == nil {
			dirs = append(dirs, filepath.Join(res, "fonts"))
		}
		if wd, err := os.Getwd(); err == nil {
			for d, i := wd, 0; i < 6; d, i = filepath.Dir(d), i+1 {
				dirs = append(dirs, filepath.Join(d, "resources", "fonts"))
			}
		}
		for _, dir := range dirs {
			ents, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, e := range ents {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".ttf") {
					continue
				}
				data, err := fileData(filepath.Join(dir, e.Name()))
				if err != nil {
					continue
				}
				if ui.RegisterFont(data, Bundled) == nil {
					loaded = true
				}
			}
			if loaded {
				return
			}
		}
	})
	return loaded
}

// Mono 是终端和 diff 用的等宽字体，按这个顺序挑：
//  1. 环境变量 WORKBENCH_FONT 指定的家族（"monospace" 为系统默认等宽字体，
//     "JetBrainsMono Nerd Font" 强制用自带字体）；
//  2. 系统里已经装好的 Nerd Font，不占应用自己的内存；
//  3. 自带的 JetBrainsMono Nerd Font；
//  4. 系统默认等宽字体。
//
// 挑一次要列系统的字体家族（WORKBENCH_FONT 指定了的不用），Core Text 得一个个问是不是等宽：装了两三百个家族时
// 在主线程上要几十毫秒，在启动时的后台线程上更慢。所以启动时先用上次挑的（Remember），没有才当场挑。
func Mono() string {
	monoMu.Lock()
	defer monoMu.Unlock()
	if mono == "" {
		mono = pickNow()
	}
	return mono
}

// pickNow 现在挑一次。
func pickNow() string {
	forced := os.Getenv("WORKBENCH_FONT")
	var families []ui.FontFamily
	if forced == "" { // 指定了就不用问系统有哪些
		families = listFamilies()
	}
	return Pick(forced, families)
}

// Remember 是启动时交代上次挑的是 last（记在 state.json 里），在第一个窗口之前调：有的话 Mono 先用它，不列系统的
// 字体家族——那几十毫秒正好在主线程上、窗口出来之前。过 recheckAfter（窗口已经出来了）在后台照常挑一遍，
// 和记着的不一样（这期间装了、删了字体）就换过来、调 changed。last 是空的（第一次用、老版本留下的 state.json）
// 当场挑，也调 changed。changed 要把新的记下来、让窗口重画；它可能当场调，也可能晚些在后台 goroutine 上调。
// WORKBENCH_FONT 指定了的不记也不核对。
func Remember(last string, changed func(name string)) {
	if os.Getenv("WORKBENCH_FONT") != "" {
		return
	}
	if last == Bundled && !Load() { // 记着的是自带的，这次却读不到
		last = ""
	}
	monoMu.Lock()
	if mono != "" { // 已经挑过了：记下来就行
		name := mono
		monoMu.Unlock()
		if name != last {
			changed(name)
		}
		return
	}
	mono = last
	monoMu.Unlock()
	if last == "" {
		changed(Mono())
		return
	}
	time.AfterFunc(recheckAfter, func() { recheck(changed) })
}

// recheck 现在挑一遍，和 Mono 正用着的不一样就换过来、调 changed。
func recheck(changed func(name string)) {
	got := pickNow()
	monoMu.Lock()
	same := got == mono
	mono = got
	monoMu.Unlock()
	if !same {
		changed(got)
	}
}

// Pick 是 Mono 的挑法，families 是系统里的字体家族。
func Pick(forced string, families []ui.FontFamily) string {
	if forced != "" {
		if forced == Bundled {
			Load()
		}
		return forced
	}
	// 只看系统的字体；已注册的自带字体不算，它恰恰是要避免加载的那个。
	have := make(map[string]bool, len(families))
	for _, f := range families {
		if !f.Registered {
			have[strings.ToLower(f.Name)] = true
		}
	}
	for _, name := range systemNerdFonts {
		if have[strings.ToLower(name)] {
			return name
		}
	}
	for _, f := range families {
		if !f.Registered && f.Monospaced && strings.Contains(f.Name, "Nerd Font") {
			return f.Name
		}
	}
	if Load() {
		return Bundled
	}
	return "monospace"
}

// Han 是系统给中文、日文、韩文挑的字体，照用户读的语言；不是 macOS 时是 ""。
func Han() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	return HanFor(mygo.App.PreferredLanguages())
}

// HanFor 是 Han 的挑法：langs 里第一种写汉字的语言说了算，一种都没有就是简体中文。
func HanFor(langs []string) string {
	for _, l := range langs {
		switch {
		case strings.HasPrefix(l, "zh-Hant-HK"), strings.HasPrefix(l, "zh-Hant-MO"):
			return "PingFang HK"
		case strings.HasPrefix(l, "zh-Hant"):
			return "PingFang TC"
		case strings.HasPrefix(l, "zh"):
			return "PingFang SC"
		case strings.HasPrefix(l, "ja"):
			return "Hiragino Sans"
		case strings.HasPrefix(l, "ko"):
			return "Apple SD Gothic Neo"
		}
	}
	return "PingFang SC"
}
