# Markdown rendering

[← Architecture overview](../architecture.md)

The Markdown preview (internal/gmd), styles for HTML blocks (internal/css), source preprocessing (internal/mdprep, internal/emoji), Mermaid and math (internal/render), plus how a preview and its source keep the same place, the side-by-side preview and synchronized scrolling.

## Overview: how a Markdown document gets drawn

| Step | Code | What it does |
|---|---|---|
| Get the source | `markdownPreview` in `ui/mdpreview.go` | Takes the tab's buffer (`Doc.PreviewSource`); the side-by-side preview takes that of its source file |
| Preprocess | `internal/mdprep` (`mdprep.Doc.Next`) | Turns front matter and HTML containers spanning several blocks into fenced code blocks; finally replaces emoji shortcodes via `internal/emoji` |
| Draw | `internal/gmd` (`mdPane.chunk` in `ui/mdpreview.go` → `gmd.ViewBlocks`) | Parsing, layout, selection and copy |
| HTML blocks | `internal/css` + `gmd/html*.go` | Native HTML + CSS layout (grid / flex / tables / `<details>` / `<picture>` / badge rows / `<pre><code>` highlighting) |
| Content Grove adds | Hooks installed by `mdPane.env` in `ui/mdblocks.go` | Mermaid diagrams and TeX math (through the WebView in `internal/render`), tables with images (`ui/mdtable.go`), front matter cards, cross-block collapsible/aligned containers, Markdown image-link badge rows… |

`gmd.Options` exposes `Theme`, `Extensions`, `CodeBlock`, `Code`, `Block`, `Math`, `InlineMath`, `LinkMenu`, `Menu`,
`OnLink`, `CodeLink`, `CodeLinkVer`, `Preview`, `Image`, `ImageVer`, `ImageError`, `OnImage`, `TextWidth`, `CSS` and
`Strings` (`mdStrings` in `ui/mdtheme.go`, including `Details`). A view doesn't notice a field being changed: `Options.Refresh`
tells every view using these options to look at them again.

## internal/gmd: Grove's own Markdown view

It follows the same approach as `internal/ged`: parsing still uses mygo's `ui/markdown/parser`, while layout and drawing use only mygo's public UI APIs (Column / Row / Grid, RichText, Painter). It knows nothing about Grove's theme or `internal/ui`: its look comes from `markdown.Theme` (`gmd/theme.go`) and its strings from `Options.Strings`. The rendering of paragraphs, lists, tables and code blocks is adapted from mygo's `ui/markdown`, with features Grove doesn't use — streaming display, mentions / citations and link icons — removed.

Main files:

- `view.go`: `View(src, o)` draws a document; `src` is a string, a function or a signal. The view is made once: `viewState` keeps a `blockRow` per block (its elements, paragraph text, code highlighting, table column widths, computed HTML styles), and a new source, theme or `Options.Refresh` changes only the rows that differ. It dispatches by block kind (paragraph, heading, thematic break, code block, HTML block, `$$` math, blockquotes and GitHub alerts, lists, tables), and also handles footnote numbering and the footnote list.
- `runs.go`: turns a paragraph's comparable spans into RichText runs, links and inline objects.
- `options.go`: `Options` (see above), `Refresh`.
- `spans.go`: a paragraph is styled text (RichText), split at links, with each link being a `ui.Link` inside; it records where each span of text sits in the source, for copying. A full-width punctuation mark right before inline code is written in the system's Han font (`fonts.Han`), see [pitfalls](../pitfalls.md#markdown-preview-rendering); superscripts and footnote numbers are raised by `supRaise`, subscripts lowered by `subRaise`.
- `softbreak.go`: what a line break inside a paragraph is drawn as: nothing between two Chinese or Japanese characters, a space otherwise (Korean has spaces between words).
- `code.go`: `CodeBlockView` and `DefaultCodeBlock` (the default look when no hook takes over); only changed lines are
  re-highlighted. There is no header row: `corner` puts the language at the top right, level with the first line, and the
  copy button in its place while the pointer or the keyboard is in the block. `Fit` makes a block at least as wide as the
  text and at most as wide as the view, following its longest line in between.
- `table.go`: automatic table layout (see [Tables and tables with images](#tables-and-tables-with-images) below).
- `image.go`: images come from `Options.Image`; the caller manages the cache. A view keeps only an image's size and asks
  again for the pixels when it paints (`Picture`); with `Options.ImageVer` set, it asks again only for images inside the
  window. `ImageNote` is what stands in for a picture that isn't there, in Markdown, in `<img>` and in the badge rows
  Grove builds: a spinner and the alt text while it is being read, a struck-out picture, the alt text and the reason
  (`Options.ImageError`) when it can't be.
- `html.go` parses an HTML block and computes every element's style; `htmlbox.go` turns CSS values into mygo styles;
  `htmlrender.go` makes the elements of block flow, lists, `<pre>` and `<details>`, `htmlinline.go` those of inline
  content, `htmlflexgrid.go`, `htmltable.go` and `htmlimage.go` the rest (see [HTML blocks](#html-blocks) below).
- `blocks.go`: `ViewBlocks`, which also returns the view's top-level blocks (`Blocks`: their place in the source, their
  bounds, and the headings), for jumping and synchronized scrolling; `Slugs`, the `#name` of every heading, numbered as
  on GitHub when a heading repeats (`#added`, `#added-1`, …).
- `copy.go`: selection and copying. Copying as text puts a blank line between paragraphs, code blocks and tight lists
  line by line, and table cells separated by Tab; a run of parts built by a nested `ShareSelection` view (a `<details>`
  body, a chunk) copies as that view copies it, with its own separators, and counts as one of this view's blocks. "Copy
  as Markdown" (context menu, or ⇧⌘C when the view has focus) copies the source between the two ends of the selection,
  completing any emphasis, code or link syntax that was cut off. Parts at the ends of the selection that the view
  doesn't know (text built by the `Block` / `CodeBlock` hooks: front matter, images not yet loaded) have no source it
  can place and are left out rather than turning the copy into plain text; an alert's title, which gmd writes itself, is
  noted with `lineTitle` and copies as the alert's `> [!NOTE]` line. `Options.Original` (`mdprep.Doc.Restore`) puts back
  the lines that preprocessing replaced with region fences.
- `pieces.go`: `Pieces`, copying from a document drawn in chunks (see [Large files](#large-files)).
- `macros.go`: `DocMacros` collects `\newcommand` / `\def` definitions per document for MathJax.
- `alert_icons.go`: Octicons icons for GitHub alerts (Note, Tip…).

`ShareSelection`: when the view is embedded in another selectable container (the body of a `<details>`, a chunk of a large file, a table cell), it shares the selection with the outer container and is no longer Selectable itself or handles copy.

## internal/css: style sheets for HTML blocks

UI-free CSS parsing and cascading. Elements are supplied by the caller implementing the `css.Element` interface (`Tag` / `Attr` / `Parent` / `Prev` / `Next`); gmd's `hnode` (`gmd/html.go`, a node parsed with `x/net/html`) is that implementation.

- `parse.go`: `ParseSheet` (contents of `<style>` → `Sheet`), `ParseDecls` (`style=` → `[]Decl`); strips comments, recognizes `!important` and expands the shorthands of a rule (those with `var()` wait until `Compute` has substituted it). Rules are kept in buckets by the id, class or tag of their rightmost compound selector and their pseudo-element, so an element is only matched against the buckets it has a name for. A rule's prelude ends at the first unquoted `{` / `;` / `}` even inside `(` / `[` (a selector never contains them there), so a missing `)` or `]` only drops that one rule, not every rule after it.
- `selector.go`: selectors (compound selectors plus the `' '`, `>`, `+`, `~` combinators) and specificity. A selector is at most `maxParts` (32) compound selectors, and its parentheses nest at most `maxNest` (9) levels; a deeper one makes the whole selector invalid (each level of `:not()` / `:is()` / `:where()` rescans its parentheses, so unbounded nesting was O(n²) with unbounded recursion). Matching one element against a sheet tries at most `matchBudget` (50,000) steps, the selectors inside `:not()` / `:is()` and the siblings counted for `:nth-*()` included; a match that runs out of steps doesn't match. Two things keep
  ordinary sheets far from that limit. A failed combinator says how it failed (`matchResult`: this element only, every
  sibling, or every sibling and ancestor), as browsers' matchers do, so a chain of descendant combinators whose left end
  is missing is given up after one walk up the tree instead of trying every way of pairing the middle parts with
  ancestors. And `:nth-child()` and the other structural pseudo-classes ask the element for its position when it
  implements `css.Indexed` (gmd's HTML nodes record the four positions as the tree is built) instead of counting its
  siblings for every element they are tried on.
- `cascade.go`: `Compute(author, e, pseudo, inline, parent, rootPx)` computes the `Style` of an element (or of `::before` / `::after`). Cascade order: UA → presentational attributes → the document's `<style>` → `style=`. `!important` turns the last two around: in `<style>` it beats a plain `style=`, in `style=` it beats everything. Within the same level, by specificity, then by order. It handles inheritance, then `finish` converts `font-size` to px, `font-weight` to a number, em / % / rem in `line-height` to px, and `currentcolor` to the element's `color`.
- `shorthand.go`: the table of shorthands (`shorthands`), each with the longhands it sets and the function that reads its value.
- `vars.go`: custom properties and `var()` (a value longer than `MaxVarLen`, 32 KB, after substitution is invalid, as CSS Variables §2.4 allows, so doubling chains can't grow exponentially; `var(` is found case-insensitively byte by byte in the original value, because `strings.ToLower` changes byte lengths for some letters). One element substitutes at most `maxVarSteps` (1,000) `var()`s, and properties refer to each other at most `maxVarResolveDepth` (32) deep; the ones in a cycle are all invalid, whatever their fallback. Custom properties aren't copied into every element's `Style`: an element that declares none shares its parent's `varScope` pointer, and one that declares some adds a layer holding only its own on top of the parent's (`varScope.push`). A chain 16 layers deep (`maxVarDepth`) is flattened once, and that flattened layer is shared by all of that element's children. An element keeps at most `MaxCustomProps` (4,096) custom properties of its own; later ones are ignored. So memory is the declarations plus one pointer per element, not variables × elements.
- `ua.go`: `UA` (following the Rendering section of the HTML standard, with the browser default styles that can't be drawn removed) and `presentational` (declarations derived from `align`, `valign`, `width` / `height`, `bgcolor`, `<font>`, `<table>`'s `border` / `cellpadding` / `cellspacing`, and `nowrap`).
- `color.go`, `length.go`: `ParseColor` (hex, `rgb()` / `hsl()`, color names), `ParseLength` (px, em, rem, %, fr, vw / vh; pt and the like are converted to px), `ParseTracks` (grid tracks).

Only what the preview can actually draw is supported. Unrecognized rules, selectors and values are skipped silently — no errors, no panics.

## HTML blocks

1. `gmd.DocCSS` collects `<style>` only from HTML blocks (not from fenced code). `ui` collects it once per preprocessing
   result (`mdView.css`) and passes it to `Options.CSS` (`mdEnv.css` adds the alignment of an enclosing container), so
   large files drawn in chunks and paragraphs nested inside cross-block containers are all laid out with the whole
   document's style sheet.
2. Every HTML block, and every CommonMark paragraph of HTML images alone (`htmlImagesOnly`), goes through
   `viewState.htmlContent`. Cross-block container headers (`mdprep.Opener.HTML`) use `Options.HTMLView`.
   Both lay out again only when the source, style sheet or theme changed (`viewState.setHTML`).
3. `viewState.layoutHTML` parses the block into `hnode`s, at most `maxHTMLDepth` (64) levels, and computes their styles;
   `viewState.renderHTML` makes mygo elements of them, reading the computed `css.Style` as it goes, since elements are
   made once per layout. Lengths are clamped to `maxLayoutDim` and NaN / ±Inf never reach the layout. Supported:
   - block flow (with margin collapsing), flex (Row / Column, wrapping, alignment), grid (fr / px / `repeat` / `minmax`
     in `grid-template-columns`, `grid-column: span`; at most `css.MaxTracks` = 1000 tracks, no nested `repeat()`),
     tables (columns sized by content, `colspan` clamped to 1–1000 as in HTML, at most 1000 columns; cells placed on an
     occupancy grid as browsers do, so `rowspan` pushes later rows' cells right and `rowspan="0"` spans to the last row;
     the `<caption>` takes the first grid row. `planTable` works in three steps: `placeTable` places the cells of the
     first 30,000 rows (`maxTableRows`) on raw columns; `pack` merges rows and columns in which no cell starts into their neighbor, so a `colspan="1000"` over two
     real columns is a span of 2 and a `rowspan="0"` over 30,000 otherwise empty rows is a span of 1 (mygo's grid sizes
     a span over empty tracks very slowly: 2,000 rows of `colspan="1000"` took 15 s, and the result looks the same);
     `capCols` then limits what is left to 1000 columns and `maxTableCells` (about a million) rows ×
     columns, so a long table with many real columns gets fewer of them and cells past the limit aren't drawn), images (`imgSide`: a percentage `width` / `height`
     resolves against the containing block, or is treated as auto when that has no definite size; a side given alone
     keeps the image's proportions; one that can't be shown is an `ImageNote`), `<picture>`
     (`<source media="prefers-color-scheme:...">` and `srcset`), image-only badge rows (centered wrap rows with
     clickable `linkBox` links), native collapsible `<details>` / `<summary>` (`Options.Strings.Details` fallback),
     unstyled `<pre><code>` syntax highlighting, theme defaults for `<blockquote>`, `<mark>` (`themeDefaults`), `<code>`
     and `<table>` the author gave no style, lists, absolute positioning;
   - background colors and linear gradients, borders (native borders when all four sides match, trapezoids otherwise), rounded corners, shadows, opacity, `overflow: hidden`;
   - inline content joined into one run of rich text (links, decorations, inline backgrounds, empty inline-block dots drawn as objects).
4. Text color (`textColor`): when the author sets a background but no text color, the text switches to a color that is readable on that background; when the author's text color is nearly indistinguishable from the background (for example dark gray text hard-coded into a page viewed in a dark theme), it is also switched to a readable one (`readable`).
5. HTML blocks containing only `<style>` (plus comments, `<script>` and the like) take up no space and add no spacing
   around them (a heading above still sets the next block's gap); the `Block` hook still runs for them, so the preview
   knows which lines they cover.
6. A block is a fragment without `<html>` / `<body>`, so `layoutHTML` computes a synthetic `html` and `body` against the author sheet (theme color, font size and line height as their inherited base), makes that body the parent style of the top-level elements (`htmlState.body`) and their parent element for selectors (so `body > p` and `html div` match, and `:root` is the synthetic `html` alone): rules for `:root`, `html` and `body` (custom properties, color, fonts, `text-align`) apply to both wrapped and bare top-level content. `htmlState.root` stays the theme-only style, since `rootC` uses its color to tell text the author didn't color.

## Tables and tables with images

The preview has one right edge. Text is at most `mdTextW` (900) wide and starts at the left edge
(`gmd.Options.TextWidth`, applied to each block by `viewState.column`): paragraphs, headings, rules, math and plain HTML
with the images in it. Inside lists and quotes the indentation is taken off (`viewState.inset`), so that text ends where
paragraphs end. Front matter, `<details>` cards and code blocks end there too, and a Mermaid diagram is centered within
that width, as is a centered container (`<div align="center">`). What needs more room takes it, up to the width of the
tab: a code block with longer lines (`CodeBlockView.Fit`), tables, images, and HTML with a table, grid or flex layout
(`htmlState.laid`).

Tables follow the browser's automatic table layout (`gmd/table.go`):

- Each column asks for the width of its widest cell laid out on one line (max-content), and shrinks no further than its longest unbreakable piece (min-content; `minContent` measures by splitting at spaces, hyphens and CJK characters).
- When it fits, the whole table is sized by content; when it doesn't, the table takes the column's width and each cell gives way in proportion to what it asked for, via `Width(max)` and `MinWidth(min)` (mygo shrinks a row's children by default).
- Only when even the sum of min-content widths doesn't fit does it scroll sideways, judged by the laid-out width of the element around it (`Size()`, known from the frame before).

Tables with images are in `ui/mdtable.go`: when the `Block` hook meets a table with an image in a cell
(`tableHasImage`), it builds the table itself (`imageTable`) — equal-width columns filling the column, an all-empty
header row not drawn, and each cell a small `ShareSelection` view (`gmd.View`; the cells of a table share one set of
options per alignment). `cellSource` backslash-escapes leading text that looks like block markers, so a cell isn't
parsed on its own as a heading or list. Other tables are still laid out by the preview itself.

## internal/mdprep and internal/emoji: preprocessing before parsing

`mdprep.Doc.Next` handles constructs that mygo's parser doesn't recognize but that are common in READMEs:

- front matter at the start of the file (`---` YAML `---` or `+++` TOML `+++`);
- HTML containers spanning several blocks (`<details>`, `<div align>`, `<p align>`, `<center>`… with Markdown written between the opening and closing tags, separated by blank lines).

Containers are found in one pass: per container tag, `scanner` keeps the running difference of opening and closing
tags and a stack of unbalanced openers (each with the difference before it). When the difference falls to an opener's,
that opener is settled: a region if it equals it on a line holding only the closing tag, otherwise not. Every opener
line in an opener's HTML block (up to a blank line) is a candidate, so an inner one can match when the outer one doesn't;
regions are then taken first to last, skipping candidates inside a taken one. Tags inside fenced code and `<!-- -->`
comments don't count. A fence or a multi-line comment written right under a line that starts an HTML block at column 0
(`<h1>`, `<img>`, an unmatched `</div>`) is neither: in CommonMark that block runs to the next blank line, so `inHTML`
asks the parser about the lines above, and the rest of the block is scanned as HTML. A container opening right below it
therefore starts at the block's first line, like one below an `<hr>`. Tags on a line of an indented code block (indented
four columns or a tab, after a blank line or another such line) don't count either, so a closing tag shown as a code
sample doesn't end the container. The scanner tells such a line from the lines themselves, without the parser, and only
outside lists: after a list item, until a line indented less than two columns follows a blank line, an indented line may
be the item's content, and its tags count.

Each such region is replaced with a fenced code block whose info string is `grove-region N token`, with the contents of region N recorded in `Doc.Regions`; the preview recognizes it in the `CodeBlock` hook and draws it itself. A region starts with the first line of the HTML block its opening tag is in (`blockStart`): a fence in the middle of an HTML block is no fence, so an `<hr>` right above a `<div>` belongs to the region and is drawn above it (`Region.Before`). A block that starts with `<pre>`, `<script>`, `<style>` or `<textarea>` at column 0 runs to the line with one of their closing tags, empty lines included (`rawOpen` / `rawClose`), as fences and multi-line comments run to their ends: tags in it aren't counted and nothing in it becomes a region. The token is random and kept from one `Next` to the next (so untouched fences stay the same text), so a `grove-region` fence written in the document never passes for a real one. `Doc` also carries the link reference definitions (`Defs`, by name) and whether there are footnotes (`Footnotes`; if so, no chunking). What is parsed on its own (a chunk, a container's body, a cell of a table with images)
goes through `Doc.WithDefs`, which appends the definitions it refers to, and only those: a changelog has hundreds.
A piece that ends inside a fenced code block that isn't closed (the one being typed at the end of the document) gets
the closing fence first (`closeFence`), or the definitions would become lines of that code.

At the end, `Next` replaces shortcodes like `:tada:` with emoji via `emoji.Replace` from `internal/emoji`:

- The table `emoji/gemoji.txt` holds GitHub's gemoji aliases (one "alias TAB emoji" per line, embedded in the binary and read into a map on first use; `Lookup` looks one up).
- Shortcodes inside fenced code blocks (also in a blockquote: `>` markers are stripped before looking for fences), indented code blocks (4 spaces or a tab after a blank line, outside a list: inside a list item that indentation is the item's paragraph) and inline code aren't replaced, and colons with a letter or digit directly on either side (`10:100:20`) don't count; neither do shortcodes in URLs, HTML tags and comments, `<style>` and `$…$` / `$$…$$` math; shortcodes inside the fenced blocks produced by preprocessing aren't replaced either (the Markdown inside a container is replaced when it is preprocessed separately).

Both steps only replace text within a line and never add or remove line breaks: line k of the source is still line k after preprocessing, so outline navigation and synchronized scrolling line up by line number.

## internal/render: Mermaid and math

There is one `Renderer` per window (`a.MD().Renderer()` in `app/render.go`, created lazily; the `NoDiagrams` setting turns it off, showing only the code block and the raw TeX).

- The preview asks for a result (`Get`) on every beat while the picture is inside the window, and when it paints it: a
  cache hit returns immediately; otherwise the request is queued, and in the meantime the version of the image from
  before the theme / scale change stands in, or, if there's no old version, the code block or raw TeX is shown.
- A single background goroutine renders requests one by one and notifies the UI when each finishes (a beat, see
  [ui.md](ui.md#when-a-beat-happens)).
- The cache holds at most 512 images / 32 MB, not counting those in use (`shown`: asked for within `inUse`, 2 s, or in the current round, as for images). When these alone pass
  64 MB (`hardMaxBytes`), `trim` drops the largest bitmaps, and they are rendered again at half the resolution, for the
  same reason as images (`squeezed`, [Preview hooks](#preview-hooks)). The queue holds 128 requests and drops the oldest when full (new requests take priority). `Wait` (SVG images mygo can't parse, read on a background goroutine) queues its request again when it was dropped that way, once, and looks in the cache after either wait. `Result.Retry` says the error isn't the source's (the backend wouldn't open, a timeout, `grove:retry:`): the image cache then keeps it only for `imageRetry` (a minute) instead of for good, as it does when there is no renderer at all.
- After 60 seconds idle the backend is destroyed and recreated when next needed. An error in the source itself (`SourceError`) only means that one image can't be drawn and is remembered until the source changes; any other error is treated as a broken backend, which is closed and recreated, and remembered only for `retryAfter` (30 s); so is one that takes longer than `renderTimeout` (20 s). `page.js` marks its own failures with a prefix that `evalError` in `web.go` reads: `grove:page:` (a script failed to load) is a broken backend; `grove:retry:` (the SVG wouldn't decode as an image, or the canvas wouldn't export) is a `SourceError` with `Retry`, so the backend stays but the error expires after `retryAfter`.

The backend (`web.go`) is an invisible `mygo.WebView` running `page.html` + `page.js` (`wbRender`, with `PageOptions{Untrusted: true}` and navigation/download/permission blockers). Resources are embedded in the binary, with scripts stored as `.js.gz` and decompressed by `assetHandler` each time the page asks for one over the custom `wbrender://` scheme (a page loads each script once, so nothing is kept). `page.html` carries a strict Content-Security-Policy `<meta>` (`default-src 'none'`, `script-src 'self' wbrender:` with no `'unsafe-inline'`, `style-src 'self' wbrender: 'unsafe-inline'`, images only `data:` / `blob:`, `connect-src 'none'`), so nothing a document puts into a diagram (Mermaid's `@{ img: "https://…" }` shape, a `url()` in `classDef`) is fetched; `TestPageCSP` pins it. No `'unsafe-eval'`: neither mermaid.js nor MathJax needs it.

### Mermaid

mermaid.js 12.4 draws all diagrams; their look is set by `groveConfig` in `page.js`:

- `theme: "base"`, `look: "classic"`; `layout` is left unset so Mermaid 12 picks one itself (flowcharts, state diagrams, class diagrams and ER diagrams use ELK, with right-angle edges and rounded corners; setting `elk` globally breaks mind maps).
- `themeVariables` are blended from the palette into the black-and-white document style common in VS Code's Markdown preview: nodes with white fill (in dark mode, a gray one step lighter than the background) and thin dark borders, edges in the text color, edge labels on a light gray background, and nodes with Mermaid's own faint drop shadow offset to the lower right (`themeCSS` applies it only to shapes, not text).
- Pie charts, mind maps, git graphs and Gantt charts use a low-saturation set of six colors (pale in light mode, dark in dark mode, with text always in the body text color; VS Code 2026's `charts.*` and Mermaid's own default theme are both too saturated).
- `minNodeWidth` is turned off for `flowchart` / `state` (Mermaid 12 defaults to 120, which stretches short nodes).
- After drawing, `polish` does only one thing: moves the text of a mind map's circular root node back to the exact center.
- The user's own front matter / `%%{init}%%` still overrides this (for example `layout: dagre` to go back to the old layout), except what `secure` locks, `themeCSS` and `htmlLabels` among them.
- `htmlLabels: false`, so labels are drawn as SVG text, which is the only way the canvas can capture them. Every diagram is drawn onto a canvas and captured as PNG.
- Mermaid 12 needs WebKit from Safari 17.4 or later: `mermaidSVG` checks first and throws `render.OldWebKit` on older versions, which the preview replaces with a message asking the user to update macOS ("Mermaid diagrams need Safari 17.4 or later: update macOS in System Settings → General → Software Update").

Colors: `mdPalette` in `ui/mdrender.go` computes them from the theme (background, text, line, accent, node fill,
border); the JSON goes in `Request.Palette` and is part of the cache key. When the theme changes, the old image stands
in while the new one renders. The background is taken from the window background of mygo's light / dark theme, not from
the `Background` around the preview.

### Math

MathJax 4 (`tex-svg.js`, with the New Computer Modern font; the font chunks and the font extensions for mhchem / bbm / dsfont are in `mathjax/fonts/`, which `loader.paths.fonts` points to, so nothing is fetched from the network).

- When the SVG contains only paths (`fontCache: "none"`, glyphs in `currentColor`), the SVG text is returned, `render`
  parses it with `ui.ParseSVG` into `Result.Vector`, and mygo draws it with the text color and pixel density at draw
  time (inline math is painted from a bitmap of it in the text color, `mdPane.inkOf`).
- Only output mygo can't draw, such as `<text>` (characters missing from the font, for example Chinese inside `\text{}`), is rendered as PNG.
- Vector results don't depend on theme, scale or text color: `Get` hands back the same image (`near`) directly, without queuing.
- Macros belong to a document: MathJax keeps what `\newcommand` and `\def` define in tables shared by the whole page, so
  `defineMacros` in `page.js` empties them before each formula and runs the document's defining formulas
  (`Request.Macros`, collected by `gmd.DocMacros`; part of the cache key) first. A macro therefore works
  wherever in the document it is defined, and not in another document.

### Hooking into the preview

`mdPane.renderHooks` in `ui/mdrender.go` wires the renderer into `gmd.Options`: it installs `Code["mermaid"]`, `Math`
and `InlineMath`, and `$…$` inline math relies on `ExtDollarMath`. Result keys include the theme and palette, and the
pixel scale is the display's (noted while painting, `seenScale`) times the UI scale's `ZoomFactor`. The renderer, its
`Gen()` and the scale are read into `mdRend` on every beat; when it changes (a new inline math result arrived, the
window moved to another display), the views' options are refreshed and the paragraphs with math are laid out again. When
there is no renderer (turned off in Settings, or not provided in tests), these hooks aren't installed and `$…$` isn't
recognized either, staying as plain text; the preview is rebuilt when that changes.

## Preview hooks

The preview (`markdownPreview` in `ui/mdpreview.go`) builds an `mdPane` over the tab's `mdView`. It compares the source
on every beat (`mdPane.poll`), runs a new one through the `mdprep.Doc` (`Next`) and puts the result in the signals that
gmd's views follow. Every gmd view in the preview (the whole document or a chunk, the body of a container, a table cell)
gets its options and hooks from `mdPane.env`, an `mdEnv`; a changed style sheet, folder, renderer or remote images
setting refreshes them:

- Blocks: `CodeBlock` (`codeBlock` in `ui/mdblocks.go`) recognizes `grove-region` fences: front matter is drawn as a
  card (`mdEnv.frontMatter`), closed at first with one line that says what it is ("Metadata", the format and the number of
  entries); its column of names is as wide as the longest one. And cross-block containers read the align, summary, open
  state (an `open` attribute of the tag; the word inside a quoted attribute value, or `open-…`, isn't one) and remaining HTML of their opening tag from `mdprep.Region.Opener` and draw collapsible cards or aligned columns, rendering any
  header HTML through `Options.HTMLView` and the inner Markdown through a nested `ShareSelection` view (`mdEnv.nested`,
  with its own `mdEnv` and preprocessing result). Cards stay open or collapsed while the text inside them is edited. The
  `Block` hook (`mdEnv.block`) places the bar for the source's caret and the link button of headings (below), and takes
  over Markdown paragraphs consisting only of images / linked images (`mdImageItems`) and tables with images
  (`ui/mdtable.go`).
- HTML blocks are drawn by `internal/gmd` itself (see [HTML blocks](#html-blocks) above); `Options.Strings.Details` supplies the default `<details>` summary.
- Images all go through `PreviewImage` in `app/mdimages.go`:
  - They reach it through `Options.Image` (`ImageSource`, set in `mdPane.env` for every gmd view of a preview), those
    gmd draws itself as well as the badge rows Grove builds (`mdEnv.image`, over `Options.Picture`).
  - `PreviewImage` is a process-wide cache keyed by `imgCacheKey{key, scale}` (`scale = 0` for PNG/JPEG/native SVG so UI
    zoom changes never re-decode or duplicate bitmaps; non-zero `scale` only for WebKit-fallback SVGs), shared by all
    windows and previews, sized by pixel bytes (48 MB, max 256 entries; an SVG that mygo draws as vectors counts as
    `svgCostFactor` (4) × its source size, at least 64 KB; entries in use stay) that tells the UI
    once the background load finishes; the views ask again on the next beat (`Options.ImageVer`). When the images in use
    alone pass 96 MB (`imageHardMaxBytes`), `trim` drops the largest bitmaps and notes them in `squeezed`; asked for again
    within `imageHold` (2 s), they are decoded at half the size and laid out at their own. Dropping them without shrinking would
    decode them again on every beat. In use means asked for since the current round of asking began or within `imageHold`:
    a quiet window asks for nothing, then for every image it shows one after the other, so a gap of `imageHold` starts a
    new round (`imageCache.ask`), and what the last round asked for is still on screen. At most `imageDecoders` (4) images are read and decoded at once. SVGs (including `<text>`
    badges) are parsed natively via `ui.ParseSVG` first without waking WebKit (it also draws an `<image>` holding a
    `data:` SVG, which is how shields.io badges embed their logo), falling back to the window's WebKit
    renderer only if native SVG parsing fails. Once no Markdown preview has been open in the window for 2 minutes
    (`mdIdle`, `mdIdleTrimAge`), `MDMod.TrimIdleImages` and `MDMod.TrimIdleRender` shrink the image and diagram caches
    to 4 MB. `trimBackgroundTabs` drops the preprocessed source of previews in tabs hidden for long (`mdTrim`,
    `Doc.TrimPreviewSource`) and keeps their scroll position (`mdView.scroll`).
  - It accepts local files (read relative to the document's folder), `data:` URLs and remote URLs; remote ones are fetched in the background via `FetchImage` (GET only, no cookies, 8 MB limit, at most 6 at once; stubbed out in tests). Bitmaps whose header claims more than `docs.MaxImagePixels` (50 megapixels) aren't decoded and show an error. `http:` URLs aren't loaded (`imageKey` returns `errInsecure`). The `NoRemoteImages` setting turns off remote images. `ForgetImages` clears the process-wide cache (for tests).
  - Why an image can't be shown is said by `MDMod.ImageProblem` (behind `Options.ImageError`), in one sentence and never
    in Go's words: the errors of `mdimages.go` and `mdimagenet.go` are typed (`imgErr` for the fixed sentences, `imgSaid`
    for one with a name or a number in it, `imgStatus` for what a site answered, `imgFetchErr` for no answer). A local
    file is named by its path in the repository, a remote one by its site.
  - An image inside a line of text, between words, is still drawn as its alt text.
- Theme: `mdTheme` in `ui/mdtheme.go` adjusts font size, line height, and heading and block spacing on top of mygo's
  default theme, using the editor font for code; sizes follow VS Code's `markdown.preview.fontSize` 14 /
  `lineHeight` 1.6. It is computed when the preview is built; a change of theme rebuilds the window
  ([ui.md](ui.md#when-the-window-is-rebuilt)).
- Emoji shortcodes: see `internal/emoji` above.
- Links:
  - `LinkMenu` (`mdPane.linkMenu` in `ui/mdlinks.go`): Open Link and Copy Link, plus Copy Path and Reveal in Finder for
    local files, followed by the items below and the editing items for the selected text.
  - `Preview` (`mdLinkPreview`): resting on a link to a local file shows its path within the repository (written as
    `~/…` outside a repository), or says if it can't be found. gmd asks for it when it builds a link: `mdLinkRawPath`
    rejects external URLs and `#anchors` with zero allocations (ASCII byte scanning, no regex), and local path joining,
    stat and display formatting all stay inside the tooltip closure so they only run while hovered.
  - `CodeLink` (`mdPane.codeLink` in `ui/mdblocks.go`) turns inline code that looks like a path, and that exists under
    the document's folder or the repository root, into a link. ui only decides whether it looks like a path; whether the
    file exists is `MDMod.CodeLink` (`app/links.go`), which never stats on the main thread: answers are kept on the
    preview tab (`codeLinkState`, two generations of `mdCodeLinkMax`/2 entries, so the spans being shown always stay),
    unknown ones are checked in a background batch and count as plain code until it answers. `MDMod.CodeLinkVer` feeds
    `Options.CodeLinkVer` (hashed from doc path, `checks` and `changed`): the view asks `CodeLink` about its spans again
    only when it changes. When the content changes (`adopt` → `RecheckCodeLinks`) the old answers keep being served and
    are checked again in the background, so a file created since then is found without the links flickering.
  - The link menu and the tooltip stat on the main thread, when they open; none of these ever reads contents.

The context menu starts with Go to Source Line, and with Open Image on a picture of the workspace (`mdPane.menuTop` in
`ui/mdmenu.go`, also given to gmd's own menus through `Options.Menu`). Where the button went down is noted in
`mdPane.press`, and which picture is there by `mdPics`, filled in through `Options.OnImage`.

An empty file says "This file is empty" (`mdPane.blank`) instead of leaving the page white.

Clicking a link (`MarkdownLink` in `app/markdown.go`): `#heading` scrolls to that heading; http, https and mailto are handed to the system; anything else is treated as a file path (relative to the document's folder, optionally with `:line[:col]`) and opened in the editor — Markdown files open straight into the preview (scrolling to the heading if there's a `#fragment`; a link to the file itself scrolls the preview it was clicked in), and directories are revealed in the file tree. Other schemes aren't opened.

## The preview and its source

⇧⌘V swaps the two in the same tab. While the preview is drawn, `mdPane` stands behind `Doc.PreviewView`
(`docs/preview.go`) as the ged view stands behind the editor, and says which line of the source is at its top
(`TopLine`), which section is being read (`ReadingLine`) and whether it was scrolled since it was switched to (`Moved`).
What the app does with that is in `app/mdplace.go`:

- **Place.** The line at the top of the source is at the top of the preview, and the other way round. A preview that
  wasn't scrolled leaves the source as it was; the caret only moves if it would be out of sight.
- **Keyboard.** `FocusEditor` goes to whichever of the two is shown.
- **To a line.** Whatever goes to a line (a search result, `:42`, a problem, a definition, a conflict) shows the source
  first (`hidePreview`); what goes to a section (the outline, the breadcrumb, `@`, a `#heading` link) scrolls the preview
  (`EdMod.ShowLine`, `NoteAnchor`). Both are steps of Back and Forward, which also remember what was shown (`navPoint`,
  `resumeNav`).
- **Find and Replace** look through the source: `findSource` switches to it at the same place, or from a preview to the
  side to the tab of its source, before the bar opens.
- **Commands on the source** (folding, comments, the caret, blame, soft wrap…) can't run while the preview hides it.
  `Command.onSourceOnly` says which they are, and their `Why` is "Switch to the source first".
- **Where you are.** With the preview shown, the outline, the breadcrumb and the first entry of `@` follow
  `Doc.ReadingLine`; the tab has an eye and "Preview" after its name, and the status bar only the language, since no caret
  is to be seen.

## Jumping

Clicking a `#heading` link sets `Doc.Anchor` (`SeekHeading`); clicking an item in the sidebar outline, or scrolling the
editor alongside, sets `Doc.AnchorLine` (1-based, `SeekLine`; `SeekSource` for the place brought over from the source). `mdPane.seek` serves both on the next beat by scrolling the
block to the top of the view:

- A line is looked up among the laid-out top-level blocks (`mdView.laidBlocks`), a heading by its slug among the
  headings of the document (`mdChunk.headings`; a chunked one is numbered as a whole, in `mdSplit`), then in the nested
  views (open `<details>`), which number their own headings.
- When the target isn't laid out yet, the list first scrolls to its chunk (`mdPane.jump`) and a frame loop tries again on
  the following frames, at most `mdSeekTries` (8) times.
- Space below the content (`mdPane.tail`): like the editor's `scrollBeyondLastLine` (ged's `Diff.tail`), a document
  taller than the view gets roughly a view's height of space below its last block (the view's height minus 2 em), so the
  last block can scroll up to the top; at the end of the file the editor and the preview stop on the last line
  together instead of the preview reaching its bottom while the editor still has a screen to go. A document that fits
  gets the usual 48 px and doesn't scroll. Chunked previews are always large and always get it.
- If there is no such heading, it shows a notice; a line that can't be reached is given up silently.

## Large files

After preprocessing, documents over 32 KB (`mdChunkMin`) with no footnotes are split into chunks by top-level blocks
(`mdSplit`: a new chunk starts at the next heading once a chunk reaches 512 bytes, or at any block once it reaches 4
KB). Each chunk (`mdChunk`) is its own gmd view, a row of a `ui.List` that lays out only the visible ones.

- When the source changes, `mdMatch` matches the new chunks to the old ones: unchanged chunks keep their views, and an
  edited one only gets its new source, so its view changes just the blocks that differ.
- The line range of each chunk's last block extends up to the first line of the next chunk.
- Copying (`ui/mdcopy.go`, `gmd.Pieces`): the selection only holds text that is laid out. One that reaches the first or
  the last text laid out goes on to that end of the file, the chunks not laid out being taken from their source. Select
  All is remembered (`mdCopy.all`) until the next click, so ⌘A ⌘C copies everything even after scrolling.
- `mdView` (an attachment on the tab, `mdViewKey`; started over when a side preview follows a different source) remembers
  the preprocessing result, the chunks and the scroll position: switching between source and preview doesn't preprocess
  again. When the source changes while typing, the preview waits for a 150 ms pause before taking it over (`mdSettle`);
  a preview that has just been opened takes it at once.

## Side-by-side preview

`app/mdside.go`. Entry points: ⌥⇧⌘V (`view.markdownSidePreview`), or the "Open Preview to the Side" button on a Markdown tab strip (as in VS Code, the tab strip has no eye button for the in-place preview; the in-place preview, ⇧⌘V, is reached through the shortcut and the menu).

- It is a `docs.MDPreview` tab: `Side.Source` (`docs.SidePreview`) points to the source file's Doc, and its Key is `(MDPreview, Root, Rel)` (an absolute path when outside a repository).
- It goes into the neighboring group (moving there if a neighboring group already exists; with only one group, `splitOff` splits off a new group to the right), as a pinned tab. On opening, it scrolls to the section the editor is currently showing, and the keyboard goes back to the source file.
- It doesn't read from disk; it shows `Side.Source`'s buffer.
- When the source file's editor isn't visible (the preview was dragged into the same group, or the source file is
  showing the in-place preview; `EdMod.EditorShown`), the preview doesn't follow it: an invisible editor isn't laid out,
  and its `TopLine` stays at the last frame drawn.
- These tabs aren't saved in the session (state.json is unchanged).

### Mapping to the source (`ui/mdsync.go`)

Modeled on VS Code's Markdown preview:

- `mdView.laidBlocks` measures the laid-out top-level blocks whenever a position is needed: the source lines each covers
  and its bounds in the window (`mdBlock`). `lineAt(y)` converts a position within a block proportionally into a
  fractional line number, and `offset` converts a line back into a distance from the block's top.
- Spread by screen rows: as in VS Code, the span from the top of one block to the top of the next (including the gap
  between them) maps to the span from the block's first line to the next block's first line. Within it, positions are
  spread by the source editor's screen rows (`Doc.RowOf` / `LineAtRow`, accounting for the editor's wrapping and
  folding; when there is no editor, each line is one screen row), not by source line count. With line counts, a
  paragraph wrapped onto three rows and the blank line after it would each count as one line, so when the editor scrolls
  at a steady speed the preview would alternate between fast and slow frames.
- `RowOf` / `LineAtRow` use ged's `etops`, computed only from estimated wrap counts (`TopLine` still uses `tops`, from actual layout): while scrolling, newly laid-out lines differ from the estimates, so `tops` changes and so does the denominator of the in-block ratio, making the preview jump around; `etops` is recomputed only when the lines, width or font change, and stays put while scrolling.

### Two-way sync

- Editor → preview: when `Doc.TopLine()` changes (ged's `Viewport.TopLine`, fractional: how much of the top line has
  scrolled past), `followEditor` sets `AnchorLine` and keeps the fraction beside it (`mdSync.frac`), so `seek` scrolls
  proportionally into the block. This corresponds to VS Code's `scrollPreviewWithEditor`; the `NoPreviewSync` setting
  (`noPreviewScrollSync` in state.json) turns it off.
- Preview → editor: when the preview scrolls with the pointer over it, `leadEditor` finds the line at its top and
  `Doc.ScrollToFrac` (ged's `ScrollToLineFrac`, which stops partway through that line by the fraction) scrolls the
  editor. This corresponds to VS Code's `scrollEditorWithPreview`; the `NoEditorSync` setting (`noEditorScrollSync`)
  turns it off.
- After one side drags the other along, for `mdSyncQuiet` (200 ms) changes on the other side only update the baseline and aren't sent back, so the two sides don't pull each other back and forth.

### Other mappings

- The block containing the source file's caret gets a vertical bar on its left (VS Code's `markEditorSelection`, built
  by `mdEnv.marks`).
- Double-clicking the preview (`mdPane.track` observes the scroll container's input) runs `EdMod.RevealSource` once the
  click is over, to go back to that line (VS Code's `doubleClickToSwitchToEditor`), as does Go to Source Line in the
  context menu. A block reaches down to the next one, blank lines included, so `sourceLine` steps back from a blank line
  to the text that was clicked.
- Hovering to the left of a heading shows 🔗 (`headingLink`); clicking it copies `repo-relative-path#slug` and scrolls to the heading.

### Following the current tab

- When the keyboard switches to another Markdown file in another group (one without its own side-by-side preview),
  `FollowSidePreview`, called on every beat, retargets this preview to it and scrolls to where that editor is currently
  looking.
- A preview whose source tab is gone (when the preview tab is pushed out by `addDoc` without going through `RemoveDoc`) also follows, so it follows first and then checks whether the source file still exists.
- `view.markdownLockPreview` ("Lock Preview" is also in the tab context menu) locks it so it doesn't follow; the gray word after its name is then "Locked Preview" instead of "Preview".
- When the source file is closed (`RemoveDoc` → `closeSidePreviews`), the preview switches to another copy of the same file, or closes along with it if there is none.
