// Grove 的渲染页（internal/render/web.go）：在看不见的 web view 里，Go 那边 Eval wbRender(...) 拿结果。
// 脚本第一次要时才加载：mermaid.min.js（图，Grove 自己的外观）、MathJax 4（公式）。
// 什么都不从网上取：MathJax 的字体分片也在本地（loader.paths.fonts），图里不许引外面的东西。
window.MathJax = {
  loader: { load: [], paths: { fonts: "[mathjax]/fonts" } },
  startup: { typeset: false },
  // 无障碍那一套（语义增强、朗读、盲文、探索器）要另外加载几 MB 的 SRE，这里只要 SVG
  options: {
    enableMenu: false, enableEnrichment: false, enableSpeech: false, enableBraille: false,
    enableExplorer: false, enableComplexity: false, enableAssistiveMml: false,
    menuOptions: { settings: { enrich: false, speech: false, braille: false, assistiveMml: false, collapsible: false } },
  },
  tex: {
    // 禁用 \require 与 html / action / setoptions / texhtml 等危险扩展，避免恶意 TeX 注入事件或改配置
    packages: { "[-]": ["require"] },
    // 本地带了这两个的字体（mathjax/fonts）：用到时自己加载，不用 \require；清掉 html / action 的自动加载
    autoload: { html: [], action: [], bbm: ["mathbbm", "mathbbmss", "mathbbmtt"], dsfont: ["mathds"] },
    require: { allow: { html: false, action: false, require: false, setoptions: false, texhtml: false } },
    formatError: (jax, err) => { throw new Error(err.message || String(err)) }, // TexError 不是 Error，直接抛出去只剩 [object Object]
  },
  // fontCache none：每个字形就地一条 path，不用 <use>，Go 那边自己画；行内公式不断行（不然一个公式拆成几个 <svg>）
  svg: { fontCache: "none", linebreaks: { inline: false } },
};

// 不是源码的错用前缀告诉 Go 那边（web.go 的 evalError）：grove:page: 是页面坏了（脚本没加载上），关掉重建、过一会儿再试；
// grove:retry: 是这一张在页面里没画成（图片解不开、canvas 导不出），页面照用，过一会儿再试。别的错是源码的错，一直记着。
const loaded = {};
function load(src) {
  return loaded[src] ||= new Promise((ok, fail) => {
    const s = document.createElement("script");
    s.src = src;
    s.onload = ok;
    s.onerror = () => { delete loaded[src]; fail(new Error("grove:page:cannot load " + src)) };
    document.head.appendChild(s);
  });
}

const FONT = "-apple-system, BlinkMacSystemFont, 'PingFang SC', 'Helvetica Neue', sans-serif";

// mix 是颜色 a 占 t、b 占 1-t 混出来的颜色（#rrggbb）。
function mix(a, b, t) {
  const rgb = (c) => { c = c.replace("#", ""); if (c.length === 3) c = [...c].map((x) => x + x).join(""); return [0, 2, 4].map((i) => parseInt(c.slice(i, i + 2), 16)) };
  const x = rgb(a), y = rgb(b);
  return "#" + x.map((v, i) => Math.round(v * t + y[i] * (1 - t)).toString(16).padStart(2, "0")).join("");
}

// groveConfig 是 Mermaid 的配置：Mermaid 12 自带的排法（流程图 / 状态图 / 类图 / ER 图用 ELK，线走直角、拐角带圆）和 classic 的
// 形状，配色是黑白灰的文档风（照 VS Code 里 Markdown 预览常见的那种）：节点白底（深色是比底亮一档的灰）、深色细边，连线是字色，
// 边上的字垫浅灰底，节点带 Mermaid 自己那种往右下偏的淡影子。颜色都从 Grove 的主题（pal）来，换深色跟着变。
// 分颜色的图（饼图、思维导图、git 图、甘特图）用一套低饱和的颜色（蓝、绿、琥珀、红、紫、橄榄）：浅色是淡的、深色是暗的，上面都压正文色的字。
// （VS Code 2026 的 charts.* 和 Mermaid 自己的 default 主题都太艳，跟黑白的节点放在一起扎眼。）
function groveConfig(pal, dark) {
  const bg = pal.bg, fg = pal.fg;
  const node = dark ? mix(fg, bg, 0.07) : bg, border = mix(fg, bg, dark ? 0.55 : 0.85), line = mix(fg, bg, dark ? 0.7 : 0.9);
  const chip = mix(fg, bg, dark ? 0.16 : 0.1), quote = pal.surface2 || mix(fg, bg, 0.08);
  const shadow = dark ? "drop-shadow(1px 2px 2px rgba(0,0,0,0.55))" : "drop-shadow(1px 2px 2px rgba(185,185,185,1))";
  const charts = dark ? ["#2F4A6E", "#33553A", "#6B5226", "#6E3A36", "#4F416C", "#555A30"]
    : ["#B6CDEE", "#BFDDB8", "#F1D5A3", "#F0BDB7", "#D3C3E8", "#DDE2B0"];
  const v = {
    darkMode: dark, fontFamily: FONT, fontSize: "14px", background: bg, useGradient: false, dropShadow: shadow,
    textColor: fg, lineColor: line, primaryColor: node, primaryTextColor: fg, primaryBorderColor: border, mainBkg: node, nodeBorder: border,
    secondaryColor: quote, secondaryTextColor: fg, secondaryBorderColor: border,
    tertiaryColor: bg, tertiaryTextColor: fg, tertiaryBorderColor: border,
    clusterBkg: dark ? mix(fg, bg, 0.03) : mix(fg, bg, 0.02), clusterBorder: border,
    noteBkgColor: quote, noteTextColor: fg, noteBorderColor: border,
    titleColor: fg, edgeLabelBackground: chip, labelBackgroundColor: chip,
    actorBkg: node, actorBorder: border, actorTextColor: fg, actorLineColor: border, signalColor: line, signalTextColor: fg,
    labelBoxBkgColor: chip, labelBoxBorderColor: border, labelTextColor: fg, loopTextColor: fg,
    activationBkgColor: quote, activationBorderColor: border,
    pieStrokeColor: bg, pieOuterStrokeColor: bg, pieOpacity: "1",
  };
  // 分颜色的：饼图、思维导图（cScale；节点下面那道线是 cScaleInv，给同色，不然是撞色的一道）、git 图。字都是正文色
  const onChart = fg;
  charts.forEach((c, i) => {
    v["pie" + (i + 1)] = c; v["cScale" + i] = c; v["cScaleLabel" + i] = onChart; v["cScaleInv" + i] = c;
    v["git" + i] = c; v["gitBranchLabel" + i] = onChart;
  });
  v.pieSectionTextColor = onChart;
  // 甘特图：普通的条是浅灰，进行中 / 关键的是上面那套蓝 / 红，边往字色压一点，字都是正文色
  const edge = (c) => mix(fg, c, dark ? 0.3 : 0.35); // 色块的边：往字色压一点
  Object.assign(v, {
    taskBkgColor: quote, taskBorderColor: border, taskTextColor: fg, taskTextDarkColor: fg, taskTextLightColor: fg, taskTextOutsideColor: fg,
    activeTaskBkgColor: charts[0], activeTaskBorderColor: edge(charts[0]), critBkgColor: charts[3], critBorderColor: edge(charts[3]),
    doneTaskBkgColor: mix(fg, bg, 0.22), doneTaskBorderColor: border, gridColor: mix(fg, bg, 0.15), todayLineColor: edge(charts[3]),
    sectionBkgColor: bg, altSectionBkgColor: bg, sectionBkgColor2: bg, excludeBkgColor: quote,
    // ER 图 / 类图的属性行：一行节点底、一行深一点点（深色时 Mermaid 自己推出来的是黑的）
    rowOdd: node, rowEven: mix(fg, bg, dark ? 0.11 : 0.035), attributeBackgroundColorOdd: node, attributeBackgroundColorEven: mix(fg, bg, dark ? 0.11 : 0.035),
  });
  // 影子只给节点的形状（不给整个节点，不然字也带影子）；边上字的底是实的（classic 默认半透明）
  const css = `
    .node > rect, .node > path, .node > polygon, .node > ellipse, .node > circle, .node > .label-container, .node > g.basic,
    rect.actor, .classGroup > rect, .entityBox, rect.note { filter: ${shadow}; }
    .edgeLabel rect, .labelBkg { opacity: 1; }
  `;
  // htmlLabels: false 是关键：有 foreignObject 的 SVG 画到 canvas 上算跨域，canvas 被污染、取不出 PNG
  // （Mermaid 12 起只认根上的 htmlLabels，flowchart.htmlLabels 废了）；secure 锁住 htmlLabels 与 themeCSS，
  // 不让文档里的 front matter / %%{init}%% 覆盖它们。layout 不写：12 按图挑（全局写 elk 思维导图就画不出来）。
  // 用户在 front matter 里写 look / layout 照样管用。minNodeWidth（12 新加，默认 120，短字的节点撑成一样宽）关掉：
  // 菱形、圆柱跟着撑得很大，状态图的字还会靠左。甘特图的宽和条高是 Grove 的：渲染页没有真的宽度，不给 useWidth 就按 #box 的 960 排。
  return {
    startOnLoad: false, theme: "base", look: "classic", darkMode: dark, securityLevel: "strict", suppressErrorRendering: true,
    secure: ["secure", "securityLevel", "startOnLoad", "maxTextSize", "suppressErrorRendering", "maxEdges", "htmlLabels", "themeCSS"],
    htmlLabels: false, fontFamily: FONT, themeVariables: v, themeCSS: css,
    flowchart: { minNodeWidth: 0 }, state: { minNodeWidth: 0 },
    gantt: { useWidth: 760, barHeight: 22, barGap: 6, fontSize: 12, sectionFontSize: 12 },
  };
}

// polish 是画完以后再改的一处：思维导图的圆形节点（根）不用 HTML 标签时字从圆心往右排（mermaid 11、12 都这样），挪回正中。
function polish(el) {
  el.querySelectorAll(".mindmap-node > circle + g.label").forEach((g) => {
    if (/^translate\(0[ ,]/.test(g.getAttribute("transform") || "")) g.querySelectorAll("text").forEach((t) => t.setAttribute("text-anchor", "middle"));
  });
}

let theme = "", seq = 0;

// mermaidSVG 是 mermaid.js 画的 SVG 文本，Grove 的外观。
async function mermaidSVG(src, pal, dark) {
  // Mermaid 12 要 ES2024（Safari 17.4 / macOS 14.4 起的 WebKit）；macOS 13 没更新 Safari 的，它的脚本加载了也跑不起来。
  // 先查一下，抛一个 Go 那边认得的错（render.OldWebKit），界面换成一句看得懂的
  if (typeof Object.groupBy !== "function" || typeof Promise.withResolvers !== "function") throw new Error("grove:old-webkit");
  await load("mermaid.min.js");
  const t = JSON.stringify(pal) + dark;
  if (theme !== t) {
    mermaid.initialize(groveConfig(pal, dark));
    theme = t;
  }
  const box = document.getElementById("box");
  try {
    return (await mermaid.render("wb" + (++seq), src, box)).svg;
  } finally {
    box.textContent = "";
  }
}

// parseSVG 把 SVG 文本解成元素，宽高写成 DIP（没有就按 viewBox）。
function parseSVG(text, what) {
  const el = new DOMParser().parseFromString(text, "image/svg+xml").documentElement;
  if (el.nodeName !== "svg") throw new Error(what + " gave no SVG");
  const vb = el.viewBox && el.viewBox.baseVal;
  const len = (a) => {
    const v = el.getAttribute(a) || "";
    if (/%$/.test(v)) return 0;
    const n = parseFloat(v);
    return Number.isFinite(n) && n > 0 ? n : 0;
  };
  let w = len("width"), h = len("height");
  if (vb && Number.isFinite(vb.width) && Number.isFinite(vb.height) && vb.width > 0 && vb.height > 0) {
    if (!w && !h) { w = vb.width; h = vb.height }
    else if (!w) w = h * vb.width / vb.height;
    else if (!h) h = w * vb.height / vb.width;
  }
  el.setAttribute("width", w);
  el.setAttribute("height", h);
  el.style.maxWidth = "";
  return { el, w, h, depth: 0 };
}

// defineMacros 把公式里的宏换成这篇文章的。\newcommand、\def 定义的记在 MathJax 整页共用的表里：不清掉的话，一篇里定义的会漏到
// 别的文章里。macros 是文章里定义宏的公式（render.Request.Macros），先跑一遍。
async function defineMacros(macros) {
  const tables = MathJax.startup.document.inputJax[0].parseOptions.handlers;
  for (const name of ["new-Command", "new-Delimiter", "new-Environment"]) tables.retrieve(name).map.clear();
  for (const tex of macros ? macros.split("\0") : []) {
    try { await MathJax.tex2svgPromise(tex, { display: true }) } catch { /* 写错了：画到它自己那一条时会报 */ }
  }
}

// svgOf 是一张的 SVG 元素和它的大小（CSS 像素 = DIP；行内公式 depth 是基线以下多少）。
async function svgOf(kind, src, dark, size, macros, pal) {
  if (kind === "svg") return parseSVG(src, "image"); // 带文字的 SVG 图片（徽章）：原样画
  if (kind === "mermaid") {
    const r = parseSVG(await mermaidSVG(src, pal, dark), "mermaid");
    polish(r.el);
    return r;
  }
  await load("mathjax/tex-svg.js");
  await MathJax.startup.promise;
  await defineMacros(macros);
  const node = await MathJax.tex2svgPromise(src, { display: kind === "math" });
  const el = node.querySelector("svg");
  if (!el) throw new Error("MathJax gave no SVG");
  // MathJax 的 SVG 一个 em 是 1000。它的框是排版用的，有的字形伸出去（\int 的左边、CD 左边的标签），四周留一点：
  // 块级左右半个 em、上下 0.15 em，行内只左右留一丝（不改行高）
  const b = el.viewBox.baseVal, display = kind === "math";
  const px = display ? 500 : 60, py = display ? 150 : 0;
  const vb = { x: b.x - px, y: b.y - py, width: b.width + 2 * px, height: b.height + 2 * py };
  el.setAttribute("viewBox", `${vb.x} ${vb.y} ${vb.width} ${vb.height}`);
  const em = size / 1000;
  const w = vb.width * em, h = vb.height * em, depth = Math.max(0, (vb.height + vb.y) * em);
  el.removeAttribute("style");
  el.removeAttribute("role");
  el.removeAttribute("focusable");
  el.setAttribute("width", w);
  el.setAttribute("height", h);
  return { el, w, h, depth };
}

// vectorOK 是这张 SVG Go 那边自己画得了：只有路径和形状，没有文字（字体里没有的字 MathJax 用 <text> 画）、图片、外链。
function vectorOK(text) {
  return !/<(text|foreignObject|image|filter|pattern|marker)\b/i.test(text);
}

// wbRender 渲染一张。公式能画成矢量的返回 SVG 文本（字形是 currentColor，Go 那边按主题的字色画），
// 别的画到 canvas 上（scale 倍，最多 maxPixels 个像素、单边不超过 8192）返回 PNG（base64）。都带大小。
async function wbRender(kind, src, dark, scale, size, color, maxPixels, palette, macros) {
  const pal = palette ? JSON.parse(palette) : {};
  const { el, w, h, depth } = await svgOf(kind, src, dark, size, macros, pal);
  if (!(Number.isFinite(w) && Number.isFinite(h) && w > 0 && h > 0)) throw new Error("empty picture");
  const safeDepth = Number.isFinite(depth) && depth >= 0 ? depth : 0;
  el.setAttribute("xmlns", "http://www.w3.org/2000/svg");
  if (kind === "math" || kind === "inline") {
    const text = new XMLSerializer().serializeToString(el);
    if (vectorOK(text)) return { svg: text, w, h, depth: safeDepth };
    el.setAttribute("color", color);
    el.style.color = color; // 画成位图：currentColor 是这个颜色
  }
  const maxDim = 8192;
  let k = Number.isFinite(scale) && scale > 0 ? scale : 1;
  if (w * h * k * k > maxPixels) k = Math.sqrt(maxPixels / (w * h));
  if (w * k > maxDim) k = maxDim / w;
  if (h * k > maxDim) k = maxDim / h;
  const cw = Math.min(maxDim, Math.max(1, Math.ceil(w * k)));
  const ch = Math.min(maxDim, Math.max(1, Math.ceil(h * k)));
  const img = new Image();
  img.src = "data:image/svg+xml;charset=utf-8," + encodeURIComponent(new XMLSerializer().serializeToString(el));
  let url;
  try {
    await img.decode();
    const cv = document.createElement("canvas");
    try {
      cv.width = cw;
      cv.height = ch;
      cv.getContext("2d").drawImage(img, 0, 0, cw, ch);
      url = cv.toDataURL("image/png");
    } finally {
      // 导出完立即归零画布尺寸，促使 WebKit 马上释放底层 IOSurface 位图内存
      cv.width = 0;
      cv.height = 0;
    }
  } catch (e) {
    throw new Error("grove:retry:" + (e && e.message || String(e)));
  }
  return { png: url.slice(url.indexOf(",") + 1), w, h, depth: safeDepth };
}
