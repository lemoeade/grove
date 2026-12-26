# Terms

When the UI, README, CHANGELOG or code comments talk about the same thing, they use the same word. **The UI is the
source of truth**: the English terms below are the strings that actually appear in `internal/i18n/en.json`, and the
Chinese terms are the source strings in code (the keys of `internal/i18n/en.json`). English docs (README.md,
CHANGELOG, docs/) use the English column; the Chinese README (README.zh-CN.md) and code comments use the Chinese column.
When the UI renames something, update this table and both READMEs together; define new concepts here first.

Terms in quotes are exact UI strings; the rest are the words to use in prose.

## Git

| English UI term | Chinese UI term (zh-CN) | Meaning / usage |
|---|---|---|
| Staged (group); "Stage" / "Unstage" (actions) | 已暂存；“暂存” / “取消暂存” | Changes in the index. Avoid: cached; 已缓存、staged |
| Unstaged ("Unstaged changes") | 未暂存（“未暂存的改动”） | Changes in the working tree that aren't staged. Avoid: modified; 已修改、未缓存 |
| Untracked (untracked files) | 未跟踪（“未跟踪的文件”） | Files Git doesn't track; in the Git panel they share the "Changes" (改动) group with unstaged changes. Avoid: new files; 新文件、untracked |
| "Stage Hunk", "Discard Hunk", "Stage Selected Lines" | 暂存这一块、丢弃这一块、暂存选中的行 | Per-hunk / per-line operations. Avoid: partial staging; hunk、局部暂存 |
| "Discard Changes" | 丢弃改动 | Throws away working-tree changes (`git restore` / `git clean`, asks first). Avoid: revert, reset, undo changes; 放弃改动、还原改动、回退 |
| "Stash", "Pop Stash", "Apply Stash", "Drop Stash" | 贮藏、弹出贮藏、应用贮藏、丢弃贮藏 | `git stash`. Avoid: 储藏; 暂存 (clashes with stage) |
| "Prune…", "Prune Stale Worktrees…"; "Folder gone" | 清理…、清理失效的工作树…；目录没了 | `git worktree prune`: forget worktrees whose folder no longer exists. "Remove Worktree…" (移除工作树…) deletes the folder. Avoid: delete, clean up; 删除、修剪 |
| "New commit", "Changed inside" | 换了提交、里面有改动 | What a changed submodule's row says: another commit is checked out in it, or files in it have changes. Avoid: modified, dirty; 已修改 |
| "Optimize Repository" | 优化仓库 | Writes Git's own caches (commit graph, untracked files) into `.git`. Avoid: Clean Up, Compact, gc; 清理、压缩 |
| "Fetch" / "Pull" / "Push"; "Force Push"; "Sync" ("Sync (Pull, then Push)") | 抓取 / 拉取 / 推送；强制推送；同步（拉取再推送） | fetch / pull / push. Avoid: get, upload; 获取、拉、上传 |
| ahead / behind (↑ / ↓) | 领先 / 落后（↑ / ↓） | Commits ahead of / behind the upstream ("%d ahead", "Commits ahead of / behind the upstream"). Avoid: to push; 超前、待推送 |
| "cherry-pick" / "Revert Commit" | 拣选 / 还原提交 | cherry-pick / revert. Avoid: 挑选、回滚 |
| "Abort" / "Continue" / "Skip" | 中止 / 继续 / 跳过 | An in-progress merge, rebase or cherry-pick, in the banner in the Git panel, the conflict bar and the tab of an interactive rebase. Avoid: cancel, resume; 取消、恢复 |
| "merging", "rebasing", "Detached HEAD · %s" | 合并中、变基中、分离 HEAD · %s | What a repository is on, after its branch in the title bar, file tree and Git panel ("main · merging"). Avoid: Git's "(detached 8122999)"; 游离 |
| ours / theirs ("Accept Ours", "Accept All Theirs") | 我的 / 他们的（“用我的”“全部用他们的”） | The two sides of a conflict; ours is the user's own work, also in a rebase, where Git calls it theirs. Avoid: local / remote; ours / theirs（中文里）、本地 / 远程 |
| "Working tree clean" | 工作区干净 | A repo with no changes at all. Avoid: no changes; 无变更、clean |
| "Running", "To review", "Ready to merge", "Has changes", idle, "Merged" | 运行中、待审查、可合并、有改动、空闲、已合并 | Worktree states; the row spells out only the first three. Tooltips: "Agent is running", "Agent stopped with uncommitted changes" (to review), "Agent idle". |
| "Tags" ("New Tag…", "Delete Tag") | 标签（新建标签…、删除标签） | git tags. Chinese 标签 also means an editor tab; tell them apart by context. Avoid: 中文里写 tag |

## Diff

| English UI term | Chinese UI term (zh-CN) | Meaning / usage |
|---|---|---|
| side by side / unified ("Unified Diff") | 并排 / 统一（“统一 diff”） | Two columns vs. one. Avoid: split, inline; 左右、分栏、内联 |
| "Show Only Lines Around Changes" | 只看改动附近 | A Diff with the unchanged lines folded away; off, it shows the whole file. One name on the button, in the menus and in the Command Palette. Avoid: Full-File Diff, partial, context; 全文 diff、局部、上下文 |

## UI regions and editor

| English UI term | Chinese UI term (zh-CN) | Meaning / usage |
|---|---|---|
| "Sidebar", right panel ("Right Panel (History)"), bottom panel ("Bottom Panel") | 侧栏、右栏（历史）、底栏 | The three panels; the bottom panel holds Problems / Output / Terminal, below the editor or on its right. Avoid: left bar, panel area; 左边栏、面板区 |
| "File Tree", "Search", Git panel ("Git Sidebar"), "Outline"; "Open Editors" above the file tree | 文件树、搜索、Git 栏、大纲；文件树上面一段“打开的编辑器” | Sidebar pages. In prose, say "Git panel" (the UI also uses "Git view" / "Git Sidebar"). Avoid: Explorer, Source Control; 资源管理器、源代码管理 |
| editor area; "Split Right" / "Split Down" | 编辑器区；向右拆分 / 向下拆分 | The main area; the same two names in the editor and in terminals. Avoid: 编辑区 (the Chinese README has used both; the UI says 编辑器区), 左右分屏 / 上下分屏 |
| preview tab / pinned tab ("Pin Tab", "Open File (Pinned)") | 预览标签 / 固定标签（“固定打开文件”） | A tab opened with a single click that the next one replaces / a tab kept after double-clicking or editing. Avoid: temporary tab; 临时标签. Note: a bare "Preview" (预览) in the UI means the Markdown / SVG preview |
| "Preview", "Locked Preview" (after a tab's name); "Go to Source Line"; "Open Image" | 预览、锁定的预览；转到这一行源码；打开图片 | The Markdown preview, in place or to the side, and the first items of its context menu. "The source" (源码) is the text the preview is made from. Avoid: raw, code view; 原文、代码视图 |
| "Command Palette…", "Quick Open", "Go to Symbol…" | 命令面板、快速打开、跳到符号 | Command palette and quick open. Avoid: 命令选项板 |
| "Keep unsaved changes when quitting" | 退出时留着没保存的改动 | Avoid: hot exit; 热退出 |
| "Install “grove” Command" | 安装命令行工具 grove | Puts the `grove` command on the `PATH`; in prose "the `grove` command". Avoid: CLI, shell command; 命令行程序 |
| "Local history" | 本地历史 | The snapshot kept on every save. Avoid: timeline; 时间线 |
| "Problems", "Output", "Terminal" | 问题、输出、终端 | The three tabs of the bottom panel ("Problems Panel" = 问题面板). Avoid: Diagnostics, Console; 诊断面板、控制台 |
| "Show Inline Blame", "Status bar blame", "View File History" | 显示行内 blame、状态栏 blame、查看文件历史 | Caret-line end-of-line blame, status-bar blame item, and the file's interleaved commit + local-history view. |
| "Match the file" | 跟文件里用的 | Automatic indentation setting that detects the file's own indentation. |
| "Go to Definition", "Go to Implementation", "Go to Type Definition", "Find References", "Show definition on hover" | 跳到定义、跳到实现、跳到类型定义、查找引用、悬停时显示定义 | Navigation: name-based, or from a language server when one is on (implementations and type definitions only from a server). Avoid: Find All References; 转到定义、查找所有引用 |

## Language servers

| English UI term | Chinese UI term (zh-CN) | Meaning / usage |
|---|---|---|
| "Format & Lint" (settings page) | 格式化和检查（设置页） | The formatter and the linter of each language, with "Format on save" and "Lint on save". Avoid: Formatting, Linters; 格式化 (as the name of the page) |
| "Language Servers" (settings page); language server | 语言服务器（设置页）；语言服务器 | Optional `gopls` / `typescript-language-server` / `clangd` / `rust-analyzer` / `ty` / `ruff` processes (and custom servers) behind Go to Definition, hover, diagnostics, completions, Signature Help, the outline, ⌘T, Find References, Rename Symbol, Code Actions and (with `lsp` as the formatter) formatting. Not to be confused with "Language" (语言), the interface-language page, or the file's language in the status bar. Avoid: LSP (in the UI and README prose, except as a technical name); LSP 服务、语言服务 |
| "Restart Language Servers", "Stop All Language Servers", "Show Language Server Log"; "Restart %s" / "Stop %s" | 重启语言服务器、停止所有语言服务器、显示语言服务器日志；重启 %s / 停止 %s | Command Palette commands and the status bar menu. Avoid: reload, kill; 重载、杀掉 |
| "Ready", "Starting", "Error", "Not found", "Disabled", "Stopped", "Not started" | 就绪、正在启动、出错、未找到、已停用、已停止、未启动 | Language server states, as in the status bar label "Language server: gopls (Ready)". "Disabled" means it crashed too often and waits for Restart; "Stopped" means the user stopped it. On the settings page a row says "Running" (运行中) instead of "Ready", "Running · %d processes" (运行中 · %d 个进程) with one process per repository, and nothing while it is off or has no file to serve |
| primary server; additional server | 主服务器；附加的服务器 | Docs only (the UI just lists names: "ty, ruff"). A file's primary server is the one that owns it and answers hover, Go to Definition and the rest; an additional server (only the built-in `ruff`) also gets the file and adds diagnostics, Code Actions and formatting. Avoid: secondary, sidecar, companion; 副服务器 |
| "Custom Servers"; "Add Language Server…"; "Extensions", "languageId" | 自定义服务器；添加语言服务器…；扩展名、languageId | A language server the user adds on the Language Servers page for files with the given extensions; it runs one process per repository and takes precedence over a built-in for the same extension. `languageId` is the LSP term and stays untranslated. Avoid: plugin, extension (for the server itself); 插件、扩展 |
| "Taken over by other servers"; "Remove" / "Revert" / "Save" (custom server) | 别的服务器接手了；移除 / 还原修改 / 保存 | A built-in's extensions handled by a custom server instead (".h → zz"). Remove deletes a custom server from the settings without asking, like other Remove buttons in Settings; Revert drops unsaved edits in its fields. Avoid: Delete, Reset; 删除、重置 |
| "Exited right after starting"; "Quit unexpectedly"; "Initialization failed" | 一启动就退出了；意外退出；初始化失败 | Language server errors on the settings page and in the log; an early exit is followed by the first line the server wrote to stderr. Avoid: crashed on launch; 启动崩溃 |
| "Signature Help"; "↑ ↓ 1/2" (read out as "1 of 2") | 签名帮助；“↑ ↓ 1/2”（读屏念“第 1 个，共 2 个”） | The card above a call that shows the function's parameters, the one being typed in bold and underlined; "1/2" counts overloads, and the arrow keys go through them. Avoid: parameter hints, parameter info; 参数提示 |
| completions; "Trigger Suggest", "Suggest while typing"; "Documentation from %s"; "Deprecated" | 补全；提示补全、敲字时提示补全；%s 的文档；已弃用 | The completion list and its settings / command; the panel beside the selected server item; the mark on a deprecated item. Avoid: autocomplete, IntelliSense, suggestions (in prose); 自动完成、联想 |
| "References to %s", "Implementations of %s"; "3 matches in 2 files · gopls", "· searched by name"; text matches | %s 的引用、%s 的实现；“3 处，2 个文件 · gopls”、“· 按名字搜的”；文本匹配 | Find References in the sidebar's Search page, answered by a language server, versus the name-based search used as the fallback ("searching by name instead (text matches)"). Avoid: usages, hits; 用法 |
| progress (of a language server) | 进度 | What a server reports while it works ("Setting up workspace: Loading packages..."), shown in the status bar tooltip and on the settings page. Avoid: loading status; 加载状态 |
| "Read-only · outside the workspace" | 只读 · 不在工作区的仓库里 | A file opened by Go to Definition that lies in no repository of the workspace (module cache, type declarations); it can't be edited. Avoid: external file; 外部文件 |
| "Rename Symbol…" (F2) | 重命名符号… | Renames the symbol under the caret everywhere the language server finds it, in a box under the name. Not the file tree's rename (also F2 while the file tree has the keyboard). Avoid: Rename Refactoring; 改名符号 |
| "Code Actions…" (⌘.); "Quick Fix", "Refactor", "Source Action"; "Preferred" | 代码操作…；快速修复、重构、源代码操作；推荐 | Fixes and refactors the language server offers at the caret or selection, in a menu at the caret, by group with the server's preferred one first. Avoid: Quick Actions, lightbulb; 快速操作、小灯泡 |
| refactor preview ("Preview: %s"); "Apply" / "Cancel"; "Can't apply"; "Recalculate"; "Editor"; "Now ↔ After refactor" | 重构预览（“预览: %s”）；应用改动 / 取消；不能应用；重新算一遍；编辑器；现在 ↔ 重构后 | The tab that lists every file a rename or code action would change, grouped by repository, with a diff per file; nothing changes until "Apply". The "Editor" tag marks files whose change lands in the open editor (not saved); the others are written to disk. "Recalculate" asks for the same rename again after a file changed. Note: the Chinese for "Apply" is 应用改动, because a bare 应用 is "App". Avoid: Confirm, Commit (for Apply); 确认、提交 |
| "Undo Last Replace or Refactor…"; "Undo last replace" / "Undo last refactor" | 撤销上次替换或重构…；撤销上次替换 / 撤销上次重构 | The Command Palette command and the link in the search summary line: writes back the files the most recent replace or refactor not undone yet wrote to disk (open files are undone with ⌘Z) |
| "Preserve Case" | 保留大小写 | The toggle in the replacement of the Search page and the find bar: the new text takes the case of the text it replaces |
| "Next Search Result" / "Previous Search Result" | 下一处搜索结果 / 上一处搜索结果 | `F4` / `⇧F4` in the editor: to the next or previous result of the Search page, across files |
| `lsp` (in "Formatter commands"); "Refactor" (local history entry) | lsp（格式化命令里）；重构（本地历史条目） | `lsp` as a language's formatter makes its language server format the file instead of a command. "Refactor" is the local-history entry for a file a refactor wrote to disk |
