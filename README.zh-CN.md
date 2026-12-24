# Grove

[English](README.md) · 中文

Grove 是一个 macOS 原生代码编辑器，一个窗口打开你的所有仓库：写代码、跨仓库搜索和跳转、提交，都不用离开编辑器。
文件树和 Git 栏始终列出工作区里的所有仓库，提交历史和终端按一下快捷键就出来。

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

### 工作区与文件树

- 支持打开 `.code-workspace` 文件或文件夹，也能把列表里的仓库存成 `.code-workspace` 文件；支持多窗口，右键程序坞图标可以在新窗口中打开最近的工作区。
- 第一次打开时只有侧栏和编辑器。`⌥⌘B` 打开历史栏，`⌘J` 打开终端，每个工作区记住你离开时的布局。
- 编辑器区没有打开标签时显示起始页：快速打开、搜索、新建文件等命令和它们的快捷键，最近打开的文件，以及所有仓库里有改动的
  文件，用键盘 `↑↓ ⏎` 即可打开。没有打开工作区的窗口里列的是最近的工作区，在那里按 `⌘P` 也是，`⌘⏎` 在新窗口中打开。
- 文件树支持跨仓库多选和拖动，支持撤销上一次文件操作（`⌘Z`），按 `空格` 可调用系统的“快速查看”（支持图片和 PDF）。

### 编辑器、Markdown 与搜索

- 将标签拖到边缘（或按 `⌘\` / `⌥⌘\`）即可左右 / 上下分屏，`⇧⌘\` 在另一组打开同一文件的镜像标签。被预览标签替换走的文件
  再次打开时回到原来的位置。
- 一个框找所有东西：`⌘P` 按名字找文件、命令和仓库，中英文都认。Git 命令写明在哪个仓库、哪个分支上跑；会改东西的命令
  不预选，不会顺手一个回车就推了出去。`⇧⌘P` 只列命令和设置，最近用过的在前。`:` 和 `@` 边选边在编辑器里给你看那一行、
  那个符号，`?` 列出全部找法。
- 支持跨仓库搜索和替换（`⇧⌘F` / `⇧⌘H`），也可以只在一个文件里（`⌘F` / `⌥⌘F`），都能区分大小写、全字匹配、用正则，
  替换时可以保留大小写。结果在打开的文件里标出来，在编辑器里按 `F4` / `⇧F4` 一处一处走；替换前能逐个文件预览，换完能撤销。
  `⌘T` 跳到工作区符号，`⇧⌘[` / `⇧⌘]` 切换相邻标签，`⌃Tab` 切回上一个用过的标签。
- 内置大纲、粘性滚动、代码片段、自动缩进检测（“跟文件里用的”）、GB18030 / Big5 / Shift-JIS / EUC-KR / UTF-16 等编码、
  状态栏可筛选语言切换，以及保存时运行格式化工具（`gofmt`、`prettier` 或 `lsp`）和检查工具（`go vet`、`eslint`、`ruff`）。
- **按名字导航**（无需语言服务器）：`⌘` 点击或 `F12` 跨仓库跳到定义，悬停显示声明与注释，`⇧F12` 把引用列在侧栏里（不动你的搜索），敲字时补全当前文件、
  已打开文件和符号索引中的词（`⌃Space` 手动触发）。
- **Markdown 预览**（`⇧⌘V` 来回切都停在同一处；`⌥⇧⌘V` 在侧边打开同步预览，支持双向滚动同步、光标块高亮、双击回源码、
  标题 `🔗` 复制链接与锁定）：原生渲染 Mermaid 图、矢量 MathJax 公式、front matter、emoji 短代码（`:tada:`）、在线徽章，以及带 `<style>` /
  `style=` 的 HTML（grid、flex、表格、`<details>`、`<picture>`）。

### 语言服务器（可选）

- 在 **设置 → 语言服务器** 中按需开启（默认全部关闭，Grove 不替你安装）。内置支持 `gopls`（Go）、
  `typescript-language-server`（TypeScript / JavaScript）、`clangd`（C、C++、Objective-C）、`rust-analyzer`（Rust）、
  `ty`（Python）和 `ruff`（Python 检查），也可以用 **添加语言服务器…** 按扩展名添加自定义服务器。
- `ruff` 作为附加的服务器与 `ty`（或管 `.py` 的自定义服务器）同时服务同一 Python 文件：两边保持同步，问题面板按服务器标注
  各自诊断，`⌘.` 代码操作合并两边修复，状态栏显示“ty, ruff”。
- 语言服务器就绪后，跳到定义、悬停提示、补全（带种类、类型、文档，接受时可连 import 一步加上并一步撤销）、签名帮助
  （`⇧⌘Space` 或敲 `(` / `,`，`↑` / `↓` 换重载）、大纲、`⌘T` 工作区符号和查找引用（`⇧F12`，标出哪一处是定义）都会优先问服务器，未就绪或超时时
  退回按名字查找。
  **跳到实现**（`⌘F12`）和 **跳到类型定义** 只有服务器能答；悬停在问题上有 **快速修复…**。
  工作区外的定义以只读打开；磁盘变动（切分支、`git pull`）会自动通知服务器。
- **重命名符号**（`F2`）的输入框就开在名字下面，**代码操作**（`⌘.`）是光标旁的菜单，直接打字筛选。
  只改单个已打开文件时直接改在编辑器里（`⌘Z` 撤销），涉及更广改动时先开多仓库
  **重构预览**，点击 **应用改动** 前不修改任何内容；预览之后文件又变了，重命名可以在里面重新算一遍。已打开文件改在编辑器里不自动保存；其余文件原子写入磁盘，记入本地历史，
  并可用 **撤销上次替换或重构…** 写回。在 设置 → 格式化和检查 中把格式化命令设为 `lsp` 即可由语言服务器格式化。
- 默认一个进程服务所有仓库（`clangd` 和自定义服务器每个仓库一个进程）。状态栏显示当前文件的语言服务器、加载进度，菜单里可
  重启、停止或查看日志。

### Git 审查与暂存

- Git 栏同时列出所有仓库；有东西可拉、可推的仓库才显示拉取 / 推送按钮，后面写着几个提交（只有一个仓库时只在标题栏上）；
  状态栏左侧汇总所有仓库的总况（点击打开 Git 栏），并写着正在跑的 Git 命令，可以点开看队列、取消。未跟踪文件与未暂存改动同列于"改动"组。
- **可编辑的 Diff**：点进未暂存、未跟踪或冲突文件的 Diff 右侧即可直接修改（`⌘S` 保存，`J` / `K` 或 `⌘F8` /
  `⇧⌘F8` 逐处查看改动、看完接着到下一个文件，`⌥Z` 开关软换行，折叠条写明下方改动所在的函数或章节）。放不下两栏的 Diff 自动排成统一的一栏，用 `⌥⌘L` 选过就按选的
  来。支持按块或按行暂存（`⌘K ⌥⌘S`）、取消暂存（`⌘K ⌘N`）和丢弃（`⌘K ⌘R`）；列表有焦点时 `空格` 暂存 / 取消暂存、`⌘⌫` 丢弃改动，多选时作用于全部选中行。
- **提交框**：位于每个仓库顶部，平时为单行输入框；输入提交信息后出现提交按钮并提示将提交的文件数（未暂存任何改动时会
  提交全部改动，含未跟踪的文件），`▾` 菜单提供提交并推送、修改上一次提交、撤销上次提交。
- 可在编辑器中解决冲突：合并或变基停下时，仓库顶部和正在处理的标签上的一个按钮始终是下一步（打开文件、下一处冲突、标记为已解决、
  继续）。冲突两边都写明来自哪个分支，图片和一边删掉的文件也一样。改写了推送过的提交以后，原来拉取和推送的位置是强制推送，照旧先问。
  合并、变基（含交互式变基）、拣选、贮藏、工作树和子模块操作都在界面里完成。工作树和贮藏在 Git 栏中默认隐藏，可在 设置
  → Git 中开启（关闭时贮藏与弹出贮藏命令照常可用）。
- 对有数万文件或提交的大仓库，Git 菜单里的 **优化仓库…** 会写入 Git 自己的 commit-graph 与未跟踪文件缓存，加快刷新和历史
  读取，不改动文件、提交或 Git 设置。
- 灰显的 Git 操作会在提示里写明原因，按钮提示里带有即将执行的 `git` 命令。

### 提交历史、Blame 与本地历史

- 右栏提供当前仓库的提交图以及按时间合并的 **所有仓库** 历史，按今天、昨天、本周、上周、本月及更早月份分段（段头滚动吸顶）。
- 点击提交即可就地展开查看完整标题、作者、时间、分支、正文和改动文件（可同时展开多个）。通过 `Co-Authored-By` 由编码
  agent 参与的提交会显示 agent 名称。头部的 **显示** 菜单里有 **只看 agent 写的**、**所有分支** 和提交图。
- 指针停在提交上，卡片里是完整标题、作者、时间和分支。键盘在历史里按 `⌘F`，或用“视图”菜单的 **在历史里搜索**，按提交信息、
  作者或哈希找提交。往下滚会接着读更早的提交。
- **Blame**：光标所在行行尾与状态栏默认显示该行的作者与时间（悬停看提交卡片，点击在历史中定位），`⌃⌘B` 开关全文件 blame 列。
- **本地历史**：每次保存自动留存快照。**查看文件历史** 按时间将 Git 提交与本地历史快照排在一起；误删的文件可通过命令面板找回。

### 终端

- 基于 Ghostty 的 `libghostty-vt`。每个仓库有一组终端标签，支持分屏、`⌘` 点击打开文件路径与链接，关闭窗口时保存布局和输出。
  右键一格终端可以拷贝、粘贴、查找、分屏、把输出开成标签或关掉这一格。
- 标签的名字是里面正在跑的命令，自己起过名的不变。shell 出错退出时输出留着，下面有 **重新启动** 和 **关闭**。
- 底栏里是问题、输出和终端。它的 **更多** 菜单里有 **放到右边**，把底栏挪到编辑器旁边。
- 可在 设置 → 终端 中开启终端后台进程（`termd`），关闭窗口后 shell 继续在后台运行，重新打开工作区时自动重新接上。

### 工作树与编码 Agent

- 在 Git 栏开启工作树后，每个工作树占一行，写明当前状态（运行中、待审查、可合并、有改动、空闲、已合并）。
- 展开工作树即可查看它相对主分支多出的全部改动——包括尚未提交的改动——支持逐文件审查（`⌥J` / `⌥K`）或直接合并到主分支。
- 终端里运行 `claude`、`codex` 等 agent（更多命令可在设置中添加）时，它干活的时候标签上用灰字写着“运行中”，Grove 关着时仍在
  后台运行的 agent 也一样。

### 外观与语言

- 支持中英文界面（设置 → 语言 → 界面语言；默认英文，英文成为默认前的旧安装保持中文）。
- 浅色与深色主题、界面缩放（`⌘=` / `⌘-` / `⌘0`）以及自定义快捷键（设置 → 快捷键）。
- 设置能搜索，改过的有标记，可以单独一项恢复默认；全部恢复、导入都能撤销。也可以直接编辑 JSON。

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

按 `⌘O` 打开文件夹或 `.code-workspace` 文件，也可以在命令行中运行 `open -a Grove <路径>`。
`⌘1–9` 跳转到对应序号的仓库，`⌘J` 显示或隐藏底栏，`⇧⌘J` 把底栏最大化（覆盖编辑器区，再按一下还原；双击底栏标题行的空白处也行）。
完整快捷键见 [docs/shortcuts.md](docs/shortcuts.md)。

设置和会话保存在 `~/Library/Application Support/Grove/`，日志保存在 `~/Library/Logs/Grove/`。

## 已知限制

- **语言服务器信任边界**：语言服务器会读取仓库里的文件和配置——`typescript-language-server` 会运行第一个仓库
  `node_modules/typescript/lib/tsserver.js`（即仓库里的代码），`rust-analyzer` 会运行 `cargo`（仓库的
  `rust-toolchain.toml` 若含绝对路径 `path`，可让 `rustup` 执行仓库指定的程序），自定义服务器则照原样运行你填写的命令。
  请仅对信任的仓库开启语言服务器。自定义服务器只来自你自己的设置，`.code-workspace` 文件和仓库均无法定义。
- **各服务器限制**（已对着真实服务器验证：`gopls` 0.21.1、Apple `clangd` 21、`typescript-language-server` 6.1.0 配
  TypeScript 6.0.3、`rust-analyzer` 1.90.0、`ty` 0.0.112、`ruff` 0.17.6）：
  - `typescript-language-server` 需要 TypeScript 6 或更早版本（TypeScript 7 没有 `tsserver.js`），且工作区符号只搜索最近打开
    文件所在的项目。
  - `clangd` 不启用后台索引，查找引用和重命名符号只能看到已打开的文件。
  - `rust-analyzer` 重命名可能漏掉宏调用（如 `println!`）内部的引用（重构预览里看得到将改哪些）。
  - `ty` 不支持格式化；Python 格式化使用命令行 `ruff`，或开启 `ruff server` 并将格式化命令设为 `lsp`。`ruff` 是附加的服务器
    （仅内置服务器可作为附加服务器）：只提供诊断、代码操作和格式化，接管的文件不再运行内置 `ruff check`（用户自填的检查命令
    照跑），悬停（不显示 `noqa` 悬停）、跳到定义、补全、重命名以及（`ty` 开启时的）语法错误均由 `ty` 负责。
- **服务端编辑限制**：拒绝新建、改名或删除文件的编辑；服务端命令只允许执行极短白名单里的命令（`gopls`、`rust-analyzer`、
  `ty`、`ruff` 与自定义服务器均为空）；不支持选区格式化和敲字时格式化。
- **未开启语言服务器时**：导航和补全按名字匹配，不理解类型和作用域，同名符号会混在一起；重命名符号、代码操作和 `lsp` 格式化
  需要语言服务器；没有时按它们的快捷键，Grove 会说要用哪个服务器，旁边的按钮可以当场启用。
- **平台与扩展**：为 Apple Silicon 上的 macOS（macOS 13+）开发和测试，Linux 和 Windows 构建为预览版；没有插件系统。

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
