// Command release 核对一次发布要传的文件，release.yml 建草稿之前跑它：有一处不对就不建。
//
//	go run ./tools/release <放着全部文件的目录>
//
// 在仓库根目录跑，版本、公钥、说明都从 mygo.json 和 CHANGELOG.md 来。查的是装好的 Grove 和安装脚本会依赖的那些：
// 文件齐不齐、有没有多出来的；SHA256SUMS 和文件对不对得上；更新清单的版本、说明、地址、大小；每个更新包的两种签名
// （signature 是 0.6.x 认的，signature2 是 0.7.0 起认的）。更新包里的 app 能不能开、签名在不在，由构建它的那台 Mac 看。
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// maxManifest 是更新清单的上限：装着的 Grove（mygo）只读这么多，再长的清单读不出来，谁也收不到更新。
const maxManifest = 1 << 20

// targets 是发布的平台，每个有自己的更新包和清单。
var targets = []string{"darwin-arm64", "linux-amd64", "windows-amd64"}

// config 是 mygo.json 里用得到的几项。
type config struct {
	Identifier string
	Version    string
	Updates    struct{ PublicKey, GitHub string }
}

// file 是清单里的一个文件：完整的更新包，或者从 From 打上来的增量包。
type file struct {
	From       string `json:"from"`
	URL        string `json:"url"`
	Size       int64  `json:"size"`
	Signature  string `json:"signature"`
	Signature2 string `json:"signature2"`
}

type manifest struct {
	file
	Version string `json:"version"`
	Notes   string `json:"notes"`
	Deltas  []file `json:"deltas"`
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "用法：go run ./tools/release <放着全部文件的目录>")
		os.Exit(2)
	}
	report, bad := check(".", os.Args[1])
	for _, l := range report {
		fmt.Println(l)
	}
	for _, l := range bad {
		fmt.Println("不对：" + l)
	}
	if len(bad) > 0 {
		os.Exit(1)
	}
	fmt.Println("全部对得上")
}

// check 核对 dir 里的文件，root 是仓库根目录。report 是看过的东西，bad 是不对的地方（空的就能发）。
func check(root, dir string) (report, bad []string) {
	fail := func(format string, a ...any) { bad = append(bad, fmt.Sprintf(format, a...)) }

	var c config
	data, err := os.ReadFile(filepath.Join(root, "mygo.json"))
	if err == nil {
		err = json.Unmarshal(data, &c)
	}
	if err != nil {
		fail("mygo.json：%v", err)
		return
	}
	key, err := base64.StdEncoding.DecodeString(c.Updates.PublicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		fail("mygo.json 的 updates.publicKey 不是 Ed25519 公钥")
		return
	}
	changelog, err := os.ReadFile(filepath.Join(root, "CHANGELOG.md"))
	if err != nil {
		fail("%v", err)
		return
	}
	notes := section(string(changelog), c.Version)
	if notes == "" {
		fail("CHANGELOG.md 里没有 ## v%s 这一节，或者是空的", c.Version)
	}

	// 目录里的文件，和它们的摘要
	entries, err := os.ReadDir(dir)
	if err != nil {
		fail("%v", err)
		return
	}
	sizes, digests := map[string]int64{}, map[string][]byte{}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			fail("%v", err)
			continue
		}
		sum := sha256.Sum256(b)
		sizes[e.Name()], digests[e.Name()] = int64(len(b)), sum[:]
		report = append(report, fmt.Sprintf("%9.1f KB  %s", float64(len(b))/1024, e.Name()))
		switch e.Name() {
		case "install.sh", "install.ps1":
			if !bytes.Contains(b, []byte(c.Updates.GitHub)) {
				fail("%s 里没有仓库 %s", e.Name(), c.Updates.GitHub)
			}
		}
	}

	// 清单，和它们说的更新包
	named := map[string]bool{} // 清单里说到的文件
	for _, target := range targets {
		name := "update-" + target + ".json"
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue // 缺文件下面会说
		}
		if len(b) > maxManifest {
			fail("%s 有 %d 字节，装着的 Grove 最多读 %d", name, len(b), maxManifest)
		}
		var m manifest
		if err := json.Unmarshal(b, &m); err != nil {
			fail("%s：%v", name, err)
			continue
		}
		if m.Version != c.Version {
			fail("%s 的版本是 %q，要的是 %q", name, m.Version, c.Version)
		}
		if words(m.Notes) != words(notes) {
			fail("%s 的说明和 CHANGELOG.md 的 v%s 不一样", name, c.Version)
		}
		full := "grove-" + c.Version + "-" + target + ".tar.gz"
		var from []string
		for i, f := range append([]file{m.file}, m.Deltas...) {
			kind, want := "archive", full
			if i > 0 {
				kind, want = "delta", "grove-"+f.From+"-to-"+c.Version+"-"+target+".delta"
				from = append(from, f.From)
			}
			named[want] = true
			if url := "https://github.com/" + c.Updates.GitHub + "/releases/download/v" + c.Version + "/" + want; f.URL != url {
				fail("%s 里的地址是 %s，要的是 %s", name, f.URL, url)
			}
			digest, ok := digests[want]
			if !ok {
				fail("%s 说到的 %s 不在", name, want)
				continue
			}
			if f.Size != sizes[want] {
				fail("%s 说 %s 有 %d 字节，实际 %d", name, want, f.Size, sizes[want])
			}
			statement := fmt.Appendf(nil, "mygo-update-file-2\napp %s\nkind %s\ntarget %s\nversion %s\nfrom %s\nsha256 %x\n",
				c.Identifier, kind, target, c.Version, f.From, digest)
			if !signed(key, digest, f.Signature) {
				fail("%s 的 signature 不对：0.6.x 更新不上来", want)
			}
			if !signed(key, statement, f.Signature2) {
				fail("%s 的 signature2 不对：0.7.0 起的版本更新不上来", want)
			}
		}
		report = append(report, fmt.Sprintf("%s：版本 %s，%d KB，增量包从 %s", name, m.Version, len(b)>>10, list(from)))
	}

	// 文件齐不齐
	want := []string{
		"SHA256SUMS", "install.sh", "install.ps1",
		"grove-" + c.Version + "-arm64.dmg",
		"grove_" + c.Version + "_amd64.deb", "grove-" + c.Version + "-1.x86_64.rpm",
		"grove-setup-" + c.Version + "-amd64.exe",
	}
	for _, target := range targets {
		want = append(want, "update-"+target+".json", "grove-"+c.Version+"-"+target+".tar.gz")
	}
	for _, name := range want {
		if sizes[name] == 0 {
			fail("缺 %s", name)
		}
	}
	for _, e := range entries {
		if !slices.Contains(want, e.Name()) && !named[e.Name()] {
			fail("多出来 %s", e.Name())
		}
	}

	// SHA256SUMS：除了清单和它自己，每个文件一行，摘要对得上
	sums, _ := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	listed := map[string]bool{}
	for line := range strings.Lines(string(sums)) {
		sum, name, _ := strings.Cut(strings.TrimRight(line, "\n"), "  ")
		if listed[name] {
			fail("SHA256SUMS 里 %s 有两行", name)
		}
		listed[name] = true
		if digest, ok := digests[name]; !ok {
			fail("SHA256SUMS 里的 %s 不在", name)
		} else if sum != hex.EncodeToString(digest) {
			fail("%s 和 SHA256SUMS 里的对不上", name)
		}
	}
	for _, e := range entries {
		if n := e.Name(); !listed[n] && n != "SHA256SUMS" && !strings.HasPrefix(n, "update-") {
			fail("SHA256SUMS 里没有 %s", n)
		}
	}
	return
}

// signed 说 signature（base64）是不是 key 给 message 签的。
func signed(key ed25519.PublicKey, message []byte, signature string) bool {
	sig, err := base64.StdEncoding.DecodeString(signature)
	return err == nil && ed25519.Verify(key, message, sig)
}

// section 是 CHANGELOG 里 version 那一节，不含标题行。
func section(changelog, version string) string {
	head := regexp.MustCompile(`(?m)^## \[?v?` + regexp.QuoteMeta(version) + `\]?([ \t].*)?$`)
	at := head.FindStringIndex(changelog)
	if at == nil {
		return ""
	}
	rest := changelog[at[1]:]
	if i := strings.Index(rest, "\n## "); i >= 0 {
		rest = rest[:i]
	}
	return strings.TrimSpace(rest)
}

// words 把空白都并成一个空格：清单里的说明可能重新折过行。
func words(s string) string { return strings.Join(strings.Fields(s), " ") }

func list(versions []string) string {
	if len(versions) == 0 {
		return "（没有）"
	}
	return strings.Join(versions, "、")
}
