# Grove

[English](README.md) · 中文

Grove 是一个 macOS 多仓库工作台，可以在同一个窗口里浏览文件、编辑代码、查看 Git 改动和提交历史，以及使用终端。
工作区里的所有仓库都会显示在文件树和 Git 栏中，方便一起查看各个仓库的改动。

Grove 使用 Go 编写，界面由 [mygo](https://github.com/egoist/mygo) 原生绘制。打开五个仓库时，空闲内存占用约为 79 MiB。

![Grove](docs/screenshots/light.png)

## 三条原则

- **所有仓库同时可见**：文件树和 Git 栏同时列出所有仓库，搜索、历史和终端也按仓库组织。
- **由你决定何时修改**：自动刷新只执行只读的 Git 命令（设置 `GIT_OPTIONAL_LOCKS=0`，不修改索引）。暂存、提交、推送等操作
  都需要手动触发，可能造成数据丢失的操作会先要求确认。
- **不主动上传数据**：只有你发起抓取、拉取、推送或克隆等 Git 操作时，Grove 才会连接远程仓库。

## 功能

| | |
| --- | --- |
| ![Git 栏](docs/screenshots/gitbar.png) | ![提交图](docs/screenshots/history-graph.png) |
| ![编辑器分屏](docs/screenshots/split-editors.png) | ![终端](docs/screenshots/terminals.png) |
| ![起始页](docs/screenshots/start-page.png) | ![所有仓库的历史](docs/screenshots/history-all.png) |

- **工作区**：支持打开 `.code-workspace` 文件或文件夹，也支持多窗口；右键程序坞图标可以在新窗口里打开最近的工作区。每个仓库一个颜色，文件树、Git 栏、终端标签和合并的历史里都用它标出是哪个仓库。
  编辑区什么都没开时是起始页：所有仓库里有改动的文件、最近打开的文件和别的工作树，键盘 ↑↓ ⏎ 就能打开。文件树支持跨仓库多选和拖动，可以撤销上一次文件操作，按空格用系统的“快速查看”看一眼（图片、PDF 也行）。
- **编辑器**：将标签拖到边缘即可分屏。支持大纲、粘性滚动、代码片段和 Markdown 预览（含 Mermaid 图和 MathJax 公式，颜色跟着主题、公式是矢量；front matter、README 常用的 HTML 和网上的徽章，带 `<style>` / `style=` 的 HTML 照 VS Code 画出 grid、flex、底色和边框，⌥⇧⌘V 在旁边开预览：和编辑器互相跟着滚、标出光标那一块、双击回到源码那一行，换到别的 Markdown 标签跟过去，锁定了就不跟；:tada: 这样的 emoji 短代码，标题左边的 🔗 复制链接），
  ⌘点击或 F12 按名字跳到定义（所有仓库都找，好几处时列出来选），指针停在名字上看它的声明和注释，⇧F12 在所有仓库里查找引用，敲字时补全这个文件、开着的文件和符号索引里的词（⌃Space 手动提示），
  也支持 GB18030、Big5 等编码。状态栏点语言可以换一种，菜单里直接打字筛选。保存时可运行 gofmt、prettier 等格式化工具，以及 go vet、eslint 等检查工具。预览标签换走的文件再打开时回到原来的位置。
- **Git**：支持按块或按行暂存，未暂存的 Diff 点进去就能直接改（⌘S 写回文件，⌘F8 / ⇧⌘F8 跳改动），折叠条上写着下面的改动在哪个函数 / 哪一节里，⌥Z 软换行，在编辑器中解决冲突，以及查看单个仓库的提交图或所有仓库按时间合并的历史。合并、变基（含交互式变基）、
  cherry-pick、贮藏、工作树和子模块操作都可以在界面中完成。Git 栏每个仓库的段头上都有拉取和推送按钮，并显示领先 / 落后的提交数。有几万个文件或提交的仓库，Git 菜单里的“优化仓库…”写上 git 自己的缓存，刷新和历史更快，不改文件、提交和设置；
  段里提交框在最上面，平时就是一行输入框，写了信息才出现提交按钮（一个纸飞机，指针移上去写会提交几个文件）；什么都没暂存时一下子提交全部改动（含未跟踪的文件），▾ 里是提交并推送、修改上一次提交、撤销上次提交。变更行左边是和文件树一样的文件图标，M / A / D 在行尾，放不下时路径先缩。未跟踪的文件和未暂存的改动同在"改动"一组，分组上的按钮指针移上去才有，工作树和贮藏默认不显示，在设置 → Git 里打开"在 Git 栏显示工作树 / 贮藏"（贮藏、弹出贮藏关着时也能用）。
  打开工作树后，每个工作树就是一个 agent 的工位：Git 栏里一行一个状态符号（等你、运行中、待审查、可合并、有改动、空闲、已合并），点开能看它比主分支多出的改动（没提交的也算）、
  一个个文件审查（⌥J / ⌥K）、合并到 main；工作树组收着时组头右边是最需要你的那一档的符号；侧栏顶上的"需要你"条列出所有仓库里在等你、agent 停下了留着没提交改动、可合并的工作树，上一个 / 下一个在它们之间跳。状态栏左边是所有仓库的总况（几个有改动、几个要推送、谁在合并），点了打开 Git 栏。
  灰着的 Git 操作会写明原因（"推送（和 origin 一致）""移除工作树（主工作树不能删）"），按钮的提示里带要跑的 git 命令。
  右栏的提交历史一个提交一行、按今天 / 昨天 / 本周 / 上周 / 本月 / 更早的月份分段（滚动时段头钉在顶上），点一下提交像 VS Code 那样就地展开：标题读全，作者、时间、分支、
  正文和改动的文件缩进排在下面，再点收起，可以同时开着好几个；编码 agent（Claude、Codex、Copilot……）通过 Co-Authored-By 参与的提交在那里写着它的名字，
  头部的筛选按钮（所有分支、只看 agent 写的）可以只看这些提交。右栏窄时每行先给标题留地方：本周 / 上周的时间只写星期几，
  分支标记只写名字的最后一段，展开的提交里长的目录省掉中间（`.agents/…/app-foo`）。
  变更文件行上悬停（或用键盘选中）就出打开文件、丢弃改动、暂存 / 取消暂存的按钮；列表有焦点时空格暂存 / 取消暂存、⌘⌫ 丢弃，多选时作用于选中的全部。
- **终端**：基于 Ghostty 的 libghostty-vt，每个仓库有一组终端，支持分屏。关闭窗口时会保存布局和输出。
  终端里跑着 claude、codex 等 agent 时，标签上会标出它在等你（琥珀色圆点：干完一阵活停下了、响铃或通知了，切进去就消失）还是在运行（转圈）；窗口不在最前面时还会发一条系统通知，点了回到那个终端，设置 → 终端里能关。别的 agent 命令可以在设置里加。
- **搜索和导航**：支持跨仓库搜索和替换。⌘P 查找文件，⇧⌘P 打开命令面板，⌘T 跳转到符号；⇧⌘[ / ⇧⌘] 切上一个 / 下一个标签，⌃Tab 切回上一个用过的标签。
- **语言服务器**（可选，默认关着）：在 设置 → 语言服务器 里打开 `gopls`（Go）、`typescript-language-server`（TypeScript / JavaScript）、`clangd`（C、C++、Objective-C）、`rust-analyzer`（Rust）、`ty`（Python）或 `ruff`（Python 检查），也可以用“添加语言服务器…”给别的扩展名加一个自定义服务器；每一行点开能看到命令、状态和进程。`ruff` 和 `ty`（或管 `.py` 的自定义服务器）一起服务同一个 Python 文件：两个都拿到这个文件，问题面板列出两边的诊断、各自写着服务器名，代码操作（⌘.）合并两边的修复，状态栏写“ty, ruff”。之后跳到定义、悬停提示、补全、查找引用（⇧F12）和大纲先问语言服务器（没装、还在启动或太慢时退回按名字找），它报的诊断显示在问题面板里。补全里语言服务器的项排在前面，带种类、类型和文档；接受一项时可以连 import 一起加上，一步撤销。在调用里敲 `(` 或 `,`，或按 ⇧⌘Space，显示签名帮助，正在填的参数突出显示。⌘T 加上语言服务器的符号，引用列出来时写着“N 处引用 · gopls”，磁盘上改了的文件（切分支、`git pull`）会告诉语言服务器。一个进程服务所有仓库（clangd 和自定义服务器每个仓库一个进程）；定义在工作区外的文件只读打开。状态栏显示当前文件的语言服务器，加载时转圈，菜单里有重启、停止和日志。重命名符号（F2）和代码操作（⌘.）向语言服务器要改动，编辑器右键菜单里也有：只改一个开着的文件时直接改在编辑器里（⌘Z 撤销），改得更多时先开重构预览，按仓库列出每个要改的文件和它的 diff，按“应用改动”之前什么都不改。开着的文件改在编辑器里、不保存；别的文件写进磁盘，记本地历史，能用“撤销上次替换或重构”写回。在 设置 → 格式化 里把某种语言的格式化命令写成 `lsp`，就由语言服务器格式化。Grove 不替你安装语言服务器。
- **谁改的、什么时候改的**：光标所在行的行尾和状态栏写着这一行的作者和时间（悬停或点一下看那次提交），⌃⌘B 给每一行都标上，“查看文件历史”把一个文件的提交和每次保存的版本按时间排在一起。
- **本地历史**：每次保存都会保留快照，方便找回误改或误删的内容。
- **其他**：支持中英文界面、浅色和深色主题，以及自定义快捷键。界面默认是英文，在 设置 → 语言 → 界面语言 里可以换成中文（英文成为默认之前就装好的保持中文）。

## 安装

需要搭载 Apple Silicon 芯片、运行 macOS 13 或更新版本的 Mac。在终端里运行：

```bash
curl -fsSL https://github.com/lemoeade/grove/releases/latest/download/install.sh | sh
```

它下载最新版本、验证签名，装到“应用程序”文件夹（没有写权限时装到 `~/Applications`）并打开。卸载：
`curl -fsSL https://github.com/lemoeade/grove/releases/latest/download/install.sh | sh -s -- --uninstall`（设置和数据会保留）。

也可以从 [Releases](https://github.com/lemoeade/grove/releases/latest) 下载 DMG，把 Grove 拖进“应用程序”。Grove 还没有经过
Apple 公证，第一次打开会被拦下：到 系统设置 → 隐私与安全性，在页面底部点“仍要打开”；或者在终端里运行
`xattr -dr com.apple.quarantine /Applications/Grove.app`。只有第一次需要这样做。

装好以后 Grove 每天检查一次更新，有新版本时弹窗列出改动，由你决定装不装；也可以从菜单 Grove → 检查更新… 手动检查。
在 设置 → 更新 里可以关掉自动检查，或者打开自动下载安装。

### Linux 和 Windows（预览版）

每个版本也有 Linux 和 Windows 的 x86-64 构建。它们是预览版：Grove 是在 macOS 上开发和测试的，别的系统上难免有毛病，
遇到问题请反馈。

- **Linux** 需要 GTK 3 和 WebKitGTK。上面那条 `install.sh` 命令会把 Grove 装到 `~/.local`，它能自己更新；
  [Releases](https://github.com/lemoeade/grove/releases/latest) 页面上的 `.deb` 和 `.rpm` 包则装到 `/opt/grove`。
- **Windows**：运行 Releases 页面上的 `grove-setup-<版本>-amd64.exe`，或者在 PowerShell 里运行
  `irm https://github.com/lemoeade/grove/releases/latest/download/install.ps1 | iex`。安装程序还没有签名，
  第一次运行时 SmartScreen 会提示（点“更多信息”→“仍要运行”）。

## 构建

也可以自己构建：

```bash
git clone https://github.com/lemoeade/grove.git
cd grove
GOTOOLCHAIN=auto go tool mygo build -skip-dmg -skip-notarize -sign -
open build/darwin-arm64/Grove.app
```

mygo 已在 `go.mod` 中声明，无需单独安装。如果本机 Go 版本较旧，`GOTOOLCHAIN=auto` 会自动下载所需版本。
发布流程、自动更新、签名和 DMG 打包说明见 [docs/release.md](docs/release.md)。

## 用法

按 ⌘O 打开文件夹或 `.code-workspace` 文件，也可以在命令行中运行 `open -a Grove <路径>`。
⌘1–9 跳转到对应序号的仓库，⌘J 显示或隐藏终端，⇧⌘J 把底栏最大化（占掉编辑区，再按一下还原；双击底栏标题行的空白处也行）。
完整快捷键见 [docs/shortcuts.md](docs/shortcuts.md)。

设置和会话保存在 `~/Library/Application Support/Grove/`，日志保存在 `~/Library/Logs/Grove/`。

## 已知限制

- 语言服务器默认关着，Grove 不替你安装。内置的几个都对着真的服务器验证过（gopls 0.21.1、Apple clangd 21、typescript-language-server 6.1.0 配 TypeScript 6.0.3、rust-analyzer 1.90.0、ty 0.0.112、ruff 0.17.6）。服务器会读仓库里的文件和配置：`typescript-language-server` 运行第一个仓库 `node_modules` 里的 TypeScript（也就是仓库里的代码），`rust-analyzer` 会运行 cargo，仓库的 `rust-toolchain.toml` 能让 rustup 运行它指定的程序；自定义服务器照原样运行你填的命令。所以只对信得过的仓库打开。`typescript-language-server` 要 TypeScript 6 或更早（TypeScript 7 没有 `tsserver.js`），它的工作区符号只搜最近打开的文件所在的项目。`ty` 不格式化：Python 的格式化用命令行的 ruff（设置 → 格式化），或者在打开了 `ruff server`、设置里写 `lsp` 时由它格式化。`ruff` 是附加服务器：只加诊断、代码操作和格式化，悬停、跳到定义、补全、重命名这些还是 `ty` 给（ruff 自己在 `noqa` 代码上的悬停不显示）；它接上的文件不再跑内置的 `ruff check` 检查命令（你自己填的检查命令照跑），`ty` 开着时语法错误留给 `ty` 报。只有内置的服务器能当附加服务器。clangd 没有后台索引，查找引用和重命名只看得到打开着的文件；rust-analyzer 的重命名可能漏掉宏调用（比如 `println!`）里的用法，重构预览里看得到改了哪些。自定义服务器只来自你自己的设置，工作区文件和仓库都定义不了。没有语言服务器时都是按名字找的（大纲、符号索引和全文搜索），不懂类型和作用域，同名的会混在一起。重命名符号、代码操作和 `lsp` 格式化都要有语言服务器。要建、改名或删文件的编辑一律拒绝，服务器的命令只执行很短的白名单里的（`gopls` 和自定义服务器一个都没有），没有选区格式化和敲字时格式化。
- 为 Apple Silicon 上的 macOS 开发和测试；Linux 和 Windows 版本是预览版。没有插件系统。

## 开发

```bash
GOTOOLCHAIN=auto go vet ./...
GOTOOLCHAIN=auto go test ./...
```

界面测试在内存中渲染，不会打开窗口；涉及写操作的测试只使用临时仓库。修改代码前请先阅读 [AGENTS.md](AGENTS.md)。
其他文档见 [docs/](docs/)，版本改动见 [CHANGELOG.md](CHANGELOG.md)。

## 致谢

[mygo](https://github.com/egoist/mygo)，egoist 的 [godiff](https://github.com/egoist/godiff) 和
[kero](https://github.com/egoist/kero)，[Ghostty](https://ghostty.org) 的 libghostty-vt，
[JetBrains Mono](https://www.jetbrains.com/lp/mono/)，[Mermaid](https://mermaid.js.org)，[MathJax](https://www.mathjax.org)。
其他第三方组件和许可证见 [resources/licenses/](resources/licenses/)。

## 许可证

[MIT](LICENSE)
