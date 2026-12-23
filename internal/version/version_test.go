package version

import (
	"encoding/json"
	"os"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// TestVersions：编进来的 mygo 是 go.mod 里锁的那个；打包的许可说明里写的模块版本和 go.mod 一样；
// mygo.json 的版本号在 CHANGELOG 里有一节。
func TestVersions(t *testing.T) {
	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	if v := Mygo(); !strings.Contains(string(mod), MygoModule+" "+v) || v != MygoPinned {
		t.Errorf("Mygo() = %q，go.mod 里不是这个", v)
	}
	if !strings.HasPrefix(Go(), "go") || !strings.Contains(Platform(), "/") {
		t.Errorf("Go() = %q, Platform() = %q", Go(), Platform())
	}
	if s := String(); !strings.HasPrefix(s, "Grove dev (mygo v") {
		t.Errorf("String() = %q", s)
	}

	// 许可说明里提到 go.mod 里某个模块的那一行，写的版本号都得是 go.mod 里的（升级依赖时一起改）
	notice, err := os.ReadFile("../../resources/licenses/README.txt")
	if err != nil {
		t.Fatal(err)
	}
	semver, checked := regexp.MustCompile(`v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?`), 0
	for _, m := range regexp.MustCompile(`(?m)^(?:require\s+|\t)(\S+) (v\S+)`).FindAllStringSubmatch(string(mod), -1) {
		named := regexp.MustCompile(regexp.QuoteMeta(m[1]) + `(?:[^\w./-]|$)`)
		for _, line := range strings.Split(string(notice), "\n") {
			if !named.MatchString(line) {
				continue
			}
			checked++
			for _, v := range semver.FindAllString(line, -1) {
				if v != m[2] {
					t.Errorf("resources/licenses/README.txt 里 %s 写的是 %s，go.mod 里是 %s：改成 %s", m[1], v, m[2], m[2])
				}
			}
		}
	}
	if checked == 0 {
		t.Error("resources/licenses/README.txt 里没找到 go.mod 里的模块")
	}

	var cfg struct{ Version string }
	b, err := os.ReadFile("../../mygo.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Version == "" || !strings.Contains(string(log), "\n## v"+cfg.Version+" ") {
		t.Errorf("mygo.json 的版本 %q 在 CHANGELOG.md 里没有一节（## v%s …）", cfg.Version, cfg.Version)
	}
}

// TestAppName：应用叫 Grove——mygo.json 的名字和 bundle id（单实例锁、open -a、Dock 跟着它）、版本那一行的开头。
func TestAppName(t *testing.T) {
	var cfg struct{ Name, Identifier string }
	b, err := os.ReadFile("../../mygo.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Name != "Grove" || cfg.Identifier != "io.github.lemoeade.grove" || !strings.HasPrefix(String(), "Grove ") {
		t.Errorf("mygo.json %+v、String() %q，应是 Grove / io.github.lemoeade.grove", cfg, String())
	}
}

// TestSystem：关于窗口里的“系统”那一行读得到（macOS 上是版本和芯片）。
func TestSystem(t *testing.T) {
	s := System()
	if a, b, ok := strings.Cut(s, " · "); !ok || a == "" || b == "" || runtime.GOOS == "darwin" && !strings.HasPrefix(s, "macOS 1") && !strings.HasPrefix(s, "macOS 2") {
		t.Errorf("系统：%q", s)
	}
}
