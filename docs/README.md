# Documentation

Development rules, recipes, common commands and memory-measurement procedures live in [AGENTS.md](../AGENTS.md) at the
repo root. The documents under `docs/` cover product scope, architecture, testing, pitfalls and releasing:

- [product.md](product.md): product scope — an editor first: who Grove is for, its core jobs, non-goals and how to decide on a feature
- [architecture.md](architecture.md): architecture overview — layers and dependencies, package table, threads and state,
  and structural ratchets
  - [architecture/app.md](architecture/app.md): `App` (`Window` / `Workspace`), modules and subpackages, frame phases,
    dialogs, focus, command registry, custom shortcuts, multiple windows, startup, quitting and auto-updates
  - [architecture/ui.md](architecture/ui.md): beats and bindings, view parameters and regions, view state, context and
    button menus (`PopoverMenus`), `uikit` and UI tests
  - [architecture/state.md](architecture/state.md): workspaces, settings, sessions, state folder, `state.json` schema
    and migrations
  - [architecture/git.md](architecture/git.md): multi-repo Git panel, merged history, reads/refresh, write queue,
    credentials, conflicts, branches/tags/remotes, history, blame, commit graph, worktrees, submodules, rebase and clone
  - [architecture/staging.md](architecture/staging.md): Diff tabs, hunk and line staging, patch assembly, in-place diff
    editing, editor change bar and peek card
  - [architecture/ged.md](architecture/ged.md): Grove's editor and diff widget (`internal/ged`), line diff engine
    (`internal/linediff`) and text seam (`internal/text`)
  - [architecture/files.md](architecture/files.md): per-repo file watching, file tree model, incremental refresh,
    interaction and Open Editors
  - [architecture/editor.md](architecture/editor.md): documents and tabs, file sizes, encodings, atomic saving, editor
    groups, formatting/linting, outline, Command Palette navigation, search/replace and local history
  - [architecture/markdown.md](architecture/markdown.md): preprocessing (`mdprep`, `emoji`), native preview (`gmd`,
    `css`), Mermaid/MathJax rendering (`render`) and synced side-by-side preview
  - [architecture/lsp.md](architecture/lsp.md): language features (`langclient`) and optional language servers (`lsp`,
    built-in servers and trust boundaries, custom servers, additional servers, refactor preview and write gate)
  - [architecture/terminal.md](architecture/terminal.md): terminal tabs and splits, tasks, agent status,
    scrollback persistence and `termd`
  - [architecture/look.md](architecture/look.md): VS Code and Grove visual styles, window backdrops, frosted-glass
    overlays, accent colors, UI zoom, app icon and localization
- [testing.md](testing.md): test layout, flaky-test patterns, `uitest.Tester` gotchas, `termd` smoke testing and
  pre-release checks
- [pitfalls.md](pitfalls.md): non-obvious mygo, Git, macOS, encoding and Go runtime traps
- [release.md](release.md): versioning, builds, DMG packaging, GitHub Actions release pipeline, auto-updates, signing,
  notarization, CI and licenses
- [shortcuts.md](shortcuts.md): full keyboard shortcut table, generated from the command registry (`TestShortcutDoc
  -update`); do not edit by hand
- [terms.md](terms.md): bilingual UI glossary (English ↔ Chinese)

`screenshots/` holds the screenshots used by the README and nothing else. The screenshot tests generate them, then they
are picked and copied here (see "README screenshots" in [testing.md](testing.md#before-committing)).
