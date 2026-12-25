package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const changelog = `# Changelog

## Unreleased

## v1.2.0 — 2026-01-02

### Added

- One thing, told in a line that is
  wrapped.

## v1.1.0 — 2026-01-01

- Old.
`

// fake 造一个能发的 1.2.0：仓库根目录 root 和文件都在的 dir。
func fake(t *testing.T) (root, dir string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	root, dir = t.TempDir(), t.TempDir()
	write(t, root, "CHANGELOG.md", changelog)
	write(t, root, "mygo.json", fmt.Sprintf(`{"identifier": "test.app", "version": "1.2.0", "updates": {"publicKey": %q, "github": "me/app"}}`,
		base64.StdEncoding.EncodeToString(pub)))

	sums := ""
	add := func(name, content string) []byte {
		write(t, dir, name, content)
		sum := sha256.Sum256([]byte(content))
		sums += fmt.Sprintf("%x  %s\n", sum, name)
		return sum[:]
	}
	add("install.sh", "https://github.com/me/app")
	add("install.ps1", "https://github.com/me/app")
	for _, n := range []string{"grove-1.2.0-arm64.dmg", "grove_1.2.0_amd64.deb", "grove-1.2.0-1.x86_64.rpm", "grove-setup-1.2.0-amd64.exe"} {
		add(n, n)
	}
	for _, target := range targets {
		pack := func(kind, from, name string) file {
			digest := add(name, name)
			statement := fmt.Sprintf("mygo-update-file-2\napp test.app\nkind %s\ntarget %s\nversion 1.2.0\nfrom %s\nsha256 %x\n", kind, target, from, digest)
			return file{From: from, URL: "https://github.com/me/app/releases/download/v1.2.0/" + name, Size: int64(len(name)),
				Signature:  base64.StdEncoding.EncodeToString(ed25519.Sign(key, digest)),
				Signature2: base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte(statement)))}
		}
		m := manifest{file: pack("archive", "", "grove-1.2.0-"+target+".tar.gz"), Version: "1.2.0",
			Notes: "### Added\n\n- One thing, told in a line that is wrapped."}
		if target == "darwin-arm64" {
			m.Deltas = []file{pack("delta", "1.1.0", "grove-1.1.0-to-1.2.0-"+target+".delta")}
		}
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		write(t, dir, "update-"+target+".json", string(b))
	}
	write(t, dir, "SHA256SUMS", sums)
	return root, dir
}

func TestCheck(t *testing.T) {
	const pkg, delta = "grove-1.2.0-linux-amd64.tar.gz", "grove-1.1.0-to-1.2.0-darwin-arm64.delta"
	for _, tt := range []struct {
		name  string
		spoil func(t *testing.T, root, dir string)
		want  string // 报出来的里面要有这句；空的是全对
	}{
		{"全对", func(*testing.T, string, string) {}, ""},
		{"缺安装包", remove("grove-1.2.0-arm64.dmg"), "缺 grove-1.2.0-arm64.dmg"},
		{"缺清单", remove("update-windows-amd64.json"), "缺 update-windows-amd64.json"},
		{"缺增量包", remove(delta), "说到的 " + delta + " 不在"},
		{"缺校验和", remove("SHA256SUMS"), "缺 SHA256SUMS"},
		{"多了别的版本的", func(t *testing.T, _, dir string) { write(t, dir, "grove-1.1.0-arm64.dmg", "x") }, "多出来 grove-1.1.0-arm64.dmg"},
		{"更新包坏了", func(t *testing.T, _, dir string) { write(t, dir, pkg, strings.ToUpper(pkg)) }, pkg + " 的 signature 不对"},
		{"安装包坏了", func(t *testing.T, _, dir string) { write(t, dir, "grove_1.2.0_amd64.deb", "x") }, "grove_1.2.0_amd64.deb 和 SHA256SUMS 里的对不上"},
		{"两台机器的 install.sh 不一样", edit("SHA256SUMS", "", strings.Repeat("0", 64)+"  install.sh\n"), "install.sh 有两行"},
		{"换了公钥", func(t *testing.T, root, _ string) {
			pub, _, _ := ed25519.GenerateKey(nil)
			b, _ := os.ReadFile(filepath.Join(root, "mygo.json"))
			var c map[string]any
			json.Unmarshal(b, &c)
			c["updates"].(map[string]any)["publicKey"] = base64.StdEncoding.EncodeToString(pub)
			b, _ = json.Marshal(c)
			write(t, root, "mygo.json", string(b))
		}, delta + " 的 signature2 不对"},
		{"清单是旧版本的", edit("update-darwin-arm64.json", `"version":"1.2.0"`, `"version":"1.1.0"`), `版本是 "1.1.0"`},
		{"地址不对", edit("update-darwin-arm64.json", "download/v1.2.0/grove-1.2.0", "download/v1.1.0/grove-1.2.0"), "里的地址是"},
		{"说明不对", edit("update-darwin-arm64.json", "One thing", "Another thing"), "说明和 CHANGELOG.md 的 v1.2.0 不一样"},
		{"清单太长", edit("update-darwin-arm64.json", `{`, `{`+strings.Repeat(" ", maxManifest)), "装着的 Grove 最多读"},
		{"没写说明", func(t *testing.T, root, _ string) { write(t, root, "CHANGELOG.md", "## Unreleased\n") }, "没有 ## v1.2.0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root, dir := fake(t)
			tt.spoil(t, root, dir)
			_, bad := check(root, dir)
			got := strings.Join(bad, "\n")
			if tt.want == "" && got != "" || !strings.Contains(got, tt.want) {
				t.Errorf("报出来的是：\n%s\n要有：%s", got, tt.want)
			}
		})
	}
}

func remove(name string) func(*testing.T, string, string) {
	return func(t *testing.T, _, dir string) {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
}

// edit 把 dir 里 name 的第一处 from 换成 to；from 是空的就加在开头。
func edit(name, from, to string) func(*testing.T, string, string) {
	return func(t *testing.T, _, dir string) {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !strings.Contains(string(b), from) {
			t.Fatalf("%s 里没有 %q（%v）", name, from, err)
		}
		write(t, dir, name, strings.Replace(string(b), from, to, 1))
	}
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
