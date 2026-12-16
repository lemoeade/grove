package mdprep

import (
	"strconv"
	"strings"
	"testing"
)

// FuzzMDPrep 随便什么源码：不 panic、不增删行，整理出来的每一段都查得回来。
func FuzzMDPrep(f *testing.F) {
	f.Add("---\ntitle: hi\n---\n\n<details>\n<summary>a</summary>\n\nbody\n\n</details>\n")
	f.Add("---\r\ntitle: hi\r\n---\r\n\r\n<div align=\"center\">\r\n\r\n:tada:\r\n\r\n</div>\r\n")
	f.Add("```grove-region 0\nfoo\n```\n<details>\n\nfoo\n\n</details>\n")
	f.Add("  <!--\n<div>\n-->\n</div>\n")
	f.Add("<div>\n<div></div></div>\n<div>\n\n</div>\n")

	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 32<<10 {
			return
		}
		d := prepare(src)
		if strings.Count(d.Src, "\n") != strings.Count(src, "\n") {
			t.Fatalf("行数变了：%d -> %d", strings.Count(src, "\n"), strings.Count(d.Src, "\n"))
		}
		for i, r := range d.Regions {
			if info := Lang + " " + strconv.Itoa(i) + " " + d.token; d.Region(info, r.Code) != &d.Regions[i] {
				t.Fatalf("第 %d 段 Region(%q) 查不回", i, info)
			}
		}
	})
}
