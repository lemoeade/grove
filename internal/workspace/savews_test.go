package workspace

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// FileOf：在新文件的目录下面的写相对路径，别处的写绝对路径；从一个工作区文件来的只换 folders，别的字段、注释、名字都留着。
// 写出来的 Load 读得回来，先后一样。
func TestFileOf(t *testing.T) {
	const old = "\ufeff{\n  // 我的\n  \"folders\": [\n    { \"path\": \"web\", \"name\": \"前端\" }, // 一\n    { \"path\": \"/别处/lib\" },\n  ],\n  \"settings\": { \"a\": 1 }\n}\n"
	for _, c := range []struct {
		name, dir string
		roots     []string
		from      string
		want      string
	}{
		{"文件夹", "/w", []string{"/w/web", "/w", "/w2/a&b"}, "",
			"{\n\t\"folders\": [\n\t\t{\"path\":\"web\"},\n\t\t{\"path\":\".\"},\n\t\t{\"path\":\"/w2/a&b\"}\n\t]\n}\n"},
		{"同一个目录", "/w", []string{"/w/api", "/w/web"}, old,
			"\ufeff{\n  // 我的\n  \"folders\": [\n\t\t{\"path\":\"api\"},\n\t\t{ \"path\": \"web\", \"name\": \"前端\" }\n\t],\n  \"settings\": { \"a\": 1 }\n}\n"},
		{"别的目录", "/另一个", []string{"/w/web", "/别处/lib"}, old,
			"\ufeff{\n  // 我的\n  \"folders\": [\n\t\t{\"name\":\"前端\",\"path\":\"/w/web\"},\n\t\t{\"path\":\"/别处/lib\"}\n\t],\n  \"settings\": { \"a\": 1 }\n}\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var from []byte
			if c.from != "" {
				from = []byte(c.from)
			}
			got, err := FileOf(c.dir, c.roots, from, "/w")
			if err != nil || string(got) != c.want {
				t.Fatalf("%v\n%q\n应是\n%q", err, got, c.want)
			}
		})
	}
	if _, err := FileOf("/w", []string{"/w/a"}, []byte(`{"folders": 3}`), "/w"); err == nil {
		t.Error("不认识的写法没报错")
	}

	dir := t.TempDir()
	roots := []string{filepath.Join(dir, "b"), "/x/a", filepath.Join(dir, "a")}
	data, err := FileOf(dir, roots, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "我的"+Ext)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if back, err := Load(p); err != nil || !slices.Equal(back, roots) {
		t.Errorf("读回来 %v %v，应是 %v", back, err, roots)
	}
}
