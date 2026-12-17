package mdprep

import (
	"strconv"
	"strings"
	"testing"
)

// FuzzMDPrep 随便什么源码：不 panic、不增删行，整理出来的每一段都查得回来，换回去和源码一字不差。
func FuzzMDPrep(f *testing.F) {
	f.Add("---\ntitle: hi\n---\n\n<details>\n<summary>a</summary>\n\nbody\n\n</details>\n")
	f.Add("---\r\ntitle: hi\r\n---\r\n\r\n<div align=\"center\">\r\n\r\n:tada:\r\n\r\n</div>\r\n")
	f.Add("```grove-region 0\nfoo\n```\n<details>\n\nfoo\n\n</details>\n")
	f.Add("  <!--\n<div>\n-->\n</div>\n")
	f.Add("<div>\n<div></div></div>\n<div>\n\n</div>\n")
	f.Add("> <details>\n> <summary>a</summary>\n>\n> [b][c]\n>\n> </details>\n\n[c]:\n  /d 'e'\n")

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
		if !strings.Contains(src, ":") { // 没有换过短代码
			if got := d.Restore("\n" + d.Src); got != "\n"+src {
				t.Fatalf("换回去是 %q，源码是 %q", got, src)
			}
		}
		if got := d.WithDefs(d.Src); !strings.HasPrefix(got, d.Src) {
			t.Fatalf("WithDefs 改了原文：%q", got)
		}
	})
}
