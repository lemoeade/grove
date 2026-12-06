package mdprep

import (
	"strings"
	"testing"
)

// FuzzMDPrep 对 Prepare 和 Region 做模糊测试：保证不 panic、不增删行数，且所有产出的 Region 都可自洽查回。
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
		d := Prepare(src)
		if strings.Count(d.Src, "\n") != strings.Count(src, "\n") {
			t.Fatalf("行数变了：%d -> %d", strings.Count(src, "\n"), strings.Count(d.Src, "\n"))
		}
		for i, r := range d.Regions {
			info := Lang + " " + itoa(i)
			if d.token != "" {
				info += " " + d.token
			}
			if got := d.Region(info, r.Code); got == nil {
				t.Fatalf("第 %d 段 Region(%q) 查不回", i, info)
			}
			if got := d.RegionAt(info, r.Code, r.Line); got == nil {
				t.Fatalf("第 %d 段 RegionAt(line=%d) 查不回", i, r.Line)
			}
		}
	})
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}
