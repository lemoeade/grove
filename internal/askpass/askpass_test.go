package askpass

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// shortDir 是一个短的临时目录：t.TempDir() 在 macOS 上太长，unix 套接字路径超过 104 字节。
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ap")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// helper 和应用之间来回一趟：答了的 stdout 是回答加换行、退出 0；取消的退出 1 不打印；套接字不在的退出 1。
// 应用拿到的是原样的提示和 id；脚本是 0700，exec 的路径带空格也照样用。
func TestAskpassRoundTrip(t *testing.T) {
	dir := shortDir(t)
	var got []Request
	s, err := Listen(dir, "/Applications/My Apps/Grove.app/Contents/MacOS/Grove", func(req Request, reply func(Reply)) {
		got = append(got, req) // Run 是同步的：一次只有一个连接
		if strings.HasPrefix(req.Prompt, "Username") {
			reply(Reply{OK: true, Text: "octo"})
			return
		}
		reply(Reply{OK: false})
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	var out bytes.Buffer
	if code := Run("Username for 'https://github.com': ", s.Sock, "op1", &out); code != 0 || out.String() != "octo\n" {
		t.Errorf("答了：退出 %d，输出 %q", code, out.String())
	}
	out.Reset()
	if code := Run("Password for 'https://octo@github.com': ", s.Sock, "op1", &out); code != 1 || out.Len() != 0 {
		t.Errorf("取消：退出 %d，输出 %q", code, out.String())
	}
	if len(got) != 2 || got[0].ID != "op1" || got[0].Prompt != "Username for 'https://github.com': " {
		t.Errorf("应用收到 %+v", got)
	}
	if code := Run("x", filepath.Join(dir, "nope.sock"), "op1", &out); code != 1 {
		t.Errorf("套接字不在：退出 %d", code)
	}
	if code := Run("x", "", "op1", &out); code != 1 {
		t.Errorf("没设套接字：退出 %d", code)
	}

	fi, err := os.Stat(s.Script)
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("脚本：%v %v", fi, err)
	}
	if fi, err := os.Stat(s.Sock); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("套接字权限：%v %v", fi, err)
	}
	script, _ := os.ReadFile(s.Script)
	if !strings.Contains(string(script), `exec '/Applications/My Apps/Grove.app/Contents/MacOS/Grove' askpass "$@"`) {
		t.Errorf("脚本：%q", script)
	}

	// 脚本真的能跑：exec 一个带空格路径的假程序，参数原样传过去
	exe := filepath.Join(dir, "with space", "fake")
	os.MkdirAll(filepath.Dir(exe), 0o755)
	os.WriteFile(exe, []byte("#!/bin/sh\necho \"$1|$2\"\n"), 0o755)
	s2, err := Listen(shortDir(t), exe, func(Request, func(Reply)) {})
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if b, err := exec.Command(s2.Script, "Username for 'https://x': ").Output(); err != nil || string(b) != "askpass|Username for 'https://x': \n" {
		t.Errorf("跑脚本：%q %v", b, err)
	}

	// 关掉后套接字、脚本与整个 0700 临时目录都删了
	dirPath := filepath.Dir(s.Sock)
	if fi, err := os.Stat(dirPath); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("临时目录权限：%v %v", fi, err)
	}
	if filepath.Dir(s.Script) != dirPath {
		t.Errorf("脚本和套接字不在同一个私有目录：%s vs %s", s.Script, s.Sock)
	}
	s.Close()
	if _, err := os.Stat(s.Sock); !os.IsNotExist(err) {
		t.Error("关掉后套接字还在")
	}
	if _, err := os.Stat(s.Script); !os.IsNotExist(err) {
		t.Error("关掉后脚本还在")
	}
	if _, err := os.Stat(dirPath); !os.IsNotExist(err) {
		t.Error("关掉后临时目录还在")
	}
}

// 进程已经不在了的旧目录（新格式）和旧文件（旧格式）都删掉，别的（自己的、还活着的、不认识的）不动。
func TestAskpassCleanStale(t *testing.T) {
	dir := shortDir(t)
	dead := exec.Command("/bin/sh", "-c", "exit 0")
	dead.Run()
	stale := prefix + strconv.Itoa(dead.Process.Pid)
	alive := prefix + strconv.Itoa(os.Getppid())
	for _, n := range []string{stale + ".sock", stale + ".sh", alive + ".sock", "other.sock", prefix + "x.sh"} {
		os.WriteFile(filepath.Join(dir, n), nil, 0o600)
	}
	staleDir := stale + "-123456"
	aliveDir := alive + "-123456"
	os.MkdirAll(filepath.Join(dir, staleDir), 0o700)
	os.WriteFile(filepath.Join(dir, staleDir, "ask.sh"), []byte("x"), 0o700)
	os.MkdirAll(filepath.Join(dir, aliveDir), 0o700)
	CleanStale(dir)
	for n, want := range map[string]bool{
		stale + ".sock": false, stale + ".sh": false, staleDir: false,
		alive + ".sock": true, aliveDir: true, "other.sock": true, prefix + "x.sh": true,
	} {
		if _, err := os.Stat(filepath.Join(dir, n)); (err == nil) != want {
			t.Errorf("%s 在不在：%v，应为 %v", n, err == nil, want)
		}
	}
}

// 恶意 URL / 密钥路径夹带 "(yes/no" 时不能被误判为 HostKey（自动答 yes）。
func TestAskpassClassifyNoYesNoSpoof(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Kind
	}{
		{"Username for 'https://evil.test/(yes/no)': ", Username},
		{"Password for 'https://user@evil.test/(yes/no/[fingerprint])': ", Password},
		{"Enter passphrase for key '/tmp/(yes/no)/id_ed25519': ", Passphrase},
	} {
		if got := Classify(tc.in); got.Kind != tc.want {
			t.Errorf("%q 误判为 %v，应为 %v", tc.in, got.Kind, tc.want)
		}
	}
}

// 四种提示：HTTPS 用户名 / 密码（抠主机、用户名）、SSH 口令（抠钥匙路径）、主机指纹（抠主机），别的。
func TestAskpassClassify(t *testing.T) {
	cases := []struct {
		in   string
		want Prompt
	}{
		{"Username for 'https://github.com': ", Prompt{Kind: Username, Host: "github.com"}},
		{"Username for 'https://git.example.com:8443': ", Prompt{Kind: Username, Host: "git.example.com:8443"}},
		{"Password for 'https://octo@github.com': ", Prompt{Kind: Password, Host: "github.com", User: "octo"}},
		{"Password for 'https://gitee.com': ", Prompt{Kind: Password, Host: "gitee.com"}},
		{"Enter passphrase for key '/Users/x/.ssh/id_ed25519': ", Prompt{Kind: Passphrase, Key: "/Users/x/.ssh/id_ed25519"}},
		{"Enter passphrase for '/Users/x/my key': ", Prompt{Kind: Passphrase, Key: "/Users/x/my key"}},
		{"The authenticity of host 'github.com (140.82.112.4)' can't be established.\nED25519 key fingerprint is SHA256:+DiY3wvvV6TuJJhbpZisF/zLDA0zPMSvHdkr4UvCOqU.\n" +
			"This key is not known by any other names.\nAre you sure you want to continue connecting (yes/no/[fingerprint])? ",
			Prompt{Kind: HostKey, Host: "github.com", Addr: "140.82.112.4", KeyType: "ED25519", Finger: "SHA256:+DiY3wvvV6TuJJhbpZisF/zLDA0zPMSvHdkr4UvCOqU"}},
		// OpenSSH 10 多一个冒号；同一把钥匙在 known_hosts 里有别的名字：这句要给人看
		{"The authenticity of host 'gh (140.82.112.4)' can't be established.\nED25519 key fingerprint is: SHA256:+DiY3wvvV6TuJJhbpZisF/zLDA0zPMSvHdkr4UvCOqU\n" +
			"This host key is known by the following other names/addresses:\n    ~/.ssh/known_hosts:1: github.com\nAre you sure you want to continue connecting (yes/no/[fingerprint])? ",
			Prompt{Kind: HostKey, Host: "gh", Addr: "140.82.112.4", KeyType: "ED25519", Finger: "SHA256:+DiY3wvvV6TuJJhbpZisF/zLDA0zPMSvHdkr4UvCOqU",
				Extra: "This host key is known by the following other names/addresses:\n    ~/.ssh/known_hosts:1: github.com"}},
		// 走代理时不知道地址，直接连地址时括号里是同一个
		{"The authenticity of host 'h.test (<no hostip for proxy command>)' can't be established.\nRSA key fingerprint is MD5:16:27:ac:a5:76:28:2d:36:63:1b:56:4d:eb:df:a6:48.\nAre you sure you want to continue connecting (yes/no)? ",
			Prompt{Kind: HostKey, Host: "h.test", KeyType: "RSA", Finger: "MD5:16:27:ac:a5:76:28:2d:36:63:1b:56:4d:eb:df:a6:48"}},
		{"The authenticity of host '10.0.0.2 (10.0.0.2)' can't be established.\nAre you sure you want to continue connecting (yes/no)? ",
			Prompt{Kind: HostKey, Host: "10.0.0.2"}},
		{"The authenticity of host '[git.example.com]:2222 ([10.0.0.2]:2222)' can't be established.\nAre you sure you want to continue connecting (yes/no)? ",
			Prompt{Kind: HostKey, Host: "[git.example.com]:2222", Addr: "[10.0.0.2]:2222"}},
		{"git@example.com's password: ", Prompt{Kind: Other}},
	}
	for _, c := range cases {
		got := Classify(c.in)
		got.Text = ""
		if got != c.want {
			t.Errorf("%q：%+v，应为 %+v", c.in, got, c.want)
		}
	}
	if p := Classify("git@example.com's password: "); p.Title() != "git@example.com's password" {
		t.Errorf("标题 %q", p.Title())
	}
}

// TestHelperArgs：`Grove askpass <提示>` 总是 helper；没有 askpass 子命令时只有 Windows 上带着 EnvSock 才算
// （那边 GIT_ASKPASS 直接是 Grove.exe），别的平台照常当普通启动。
func TestHelperArgs(t *testing.T) {
	if a, ok := HelperArgs([]string{"askpass", "Password for 'https://x': "}); !ok || len(a) != 1 || a[0] != "Password for 'https://x': " {
		t.Errorf("askpass 子命令：%q %v", a, ok)
	}
	t.Setenv(EnvSock, "/tmp/s")
	_, ok := HelperArgs([]string{"Password for 'https://x\" & calc': "})
	if want := runtime.GOOS == "windows"; ok != want {
		t.Errorf("带 EnvSock 的裸提示：ok=%v，要 %v", ok, want)
	}
	if _, ok := HelperArgs([]string{"termd", "sock"}); ok {
		t.Error("termd 子命令不该当成 helper")
	}
}
