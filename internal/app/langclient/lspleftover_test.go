package langclient

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lemoeade/grove/internal/langserver"
	"github.com/lemoeade/grove/internal/lsp"
	"github.com/lemoeade/grove/internal/workspace"
)

// 内置的 pyright 换成了 ty：state.json 里留下的 "pyright" 项（开着的，有的还填了命令）照样读进来、原样留着，
// 但它既不是内置服务器也不是自定义服务器（没有扩展名），lspSpecSet 不给它 Spec，什么都不会启动；
// Python 文件只归开着的 ty。
func TestLSPLeftoverPyright(t *testing.T) {
	dir := t.TempDir()
	data := `{"version":5,"settings":{"languageServers":{"pyright":{"on":true,"command":"pyright-langserver --stdio"},"gopls":{"on":true}}}}`
	if err := os.WriteFile(filepath.Join(dir, workspace.StateFile), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := workspace.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	ls, env := st.Settings.LangServers, NewEnv()
	if e, ok := ls["pyright"]; !ok || !e.On || e.Cmd != "pyright-langserver --stdio" || workspace.IsCustomServer("pyright", e) {
		t.Fatalf("留下的 pyright 读成 %+v（在 %v）", e, ok)
	}
	specs := env.lspSpecSet(ls)
	if len(specs) != 1 || specs[0].Name != langserver.Gopls {
		t.Fatalf("生效的服务器：%+v", specs)
	}
	if _, ok := lsp.Resolve(specs, "/x/a.py"); ok {
		t.Fatal("ty 关着时 .py 不该归哪个服务器")
	}
	ls["ty"] = workspace.LangServer{On: true}
	specs = env.lspSpecSet(ls)
	if sp, ok := lsp.Resolve(specs, "/x/a.py"); !ok || sp.Name != langserver.TyServer || sp.Cmd[0] != "ty" {
		t.Fatalf(".py 归 %+v（%v）", sp, ok)
	}
	// pyright 现在只是个普通的名字：填了扩展名就是自定义服务器，排在内置的前面
	ls["pyright"] = workspace.LangServer{On: true, Cmd: "pyright-langserver --stdio", Exts: []string{".py"}}
	if sp, ok := lsp.Resolve(env.lspSpecSet(workspace.ClampLangServers(ls)), "/x/a.py"); !ok || sp.Name != "pyright" || !sp.Custom {
		t.Fatalf("填了扩展名的 pyright：%+v（%v）", sp, ok)
	}
}

// 自定义服务器以前可以叫 ruff：state.json 里留下的 "ruff" 项（开着、填了命令和扩展名）照样读进来，但 ruff 现在是
// 内置的名字，Clamp 去掉扩展名、留下开关和命令——成了内置的 ruff（附加服务器）用用户自己的命令，只起一个，
// 不再是管 .py 的主服务器；大小写不同的 "Ruff" 和内置的重名，不是合法的自定义服务器，丢掉。
func TestLSPLeftoverRuff(t *testing.T) {
	dir := t.TempDir()
	data := `{"version":5,"settings":{"languageServers":{` +
		`"ruff":{"on":true,"command":"ruff server","extensions":[".py"],"languageId":"python"},` +
		`"Ruff":{"on":true,"command":"ruff server","extensions":[".py"]}}}}`
	if err := os.WriteFile(filepath.Join(dir, workspace.StateFile), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := workspace.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	ls, env := st.Settings.LangServers, NewEnv()
	if len(ls) != 1 || !ls["ruff"].Equal(workspace.LangServer{On: true, Cmd: "ruff server"}) {
		t.Fatalf("读成 %+v", ls)
	}
	specs := env.lspSpecSet(ls)
	if len(specs) != 1 || specs[0].Name != langserver.Ruff || !specs[0].Extra || specs[0].Custom || !slices.Equal(specs[0].Cmd, []string{"ruff", "server"}) {
		t.Fatalf("生效的服务器：%+v", specs)
	}
	if _, ok := lsp.Resolve(specs, "/x/a.py"); ok {
		t.Fatal("ruff 不该当 .py 的主服务器")
	}
	if ex := lsp.Extras(specs, "/x/a.py", "Python"); len(ex) != 1 || ex[0].Name != langserver.Ruff {
		t.Fatalf("附加的：%+v", ex)
	}
}
