import { readFileSync, writeFileSync, mkdirSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const entryJS = resolve(here, "src/main.js");
const toneCSSPath = resolve(here, "../frontend/tokens.css");
const cssPath = resolve(here, "src/styles.css");
const outPath = resolve(here, "../internal/mcpapp/dist/app.html");

const SHELL_HTML = `<body class="tone-app">
  <div id="app" class="shell">
    <div class="tone-empty-state mcp-boot" role="status" aria-live="polite">
      <span class="tone-spinner" aria-hidden="true"></span>
      <p class="tone-empty-state-title">正在连接 AgyMate 服务…</p>
    </div>
  </div>`;

function stripCSSComments(css) {
  let out = "";
  let i = 0;
  let quote = "";
  while (i < css.length) {
    const ch = css[i];
    const next = css[i + 1];
    if (quote) {
      out += ch;
      if (ch === "\\" && i + 1 < css.length) {
        out += next;
        i += 2;
        continue;
      }
      if (ch === quote) quote = "";
      i++;
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
      out += ch;
      i++;
      continue;
    }
    if (ch === "/" && next === "*") {
      const end = css.indexOf("*/", i + 2);
      if (end === -1) break;
      i = end + 2;
      continue;
    }
    out += ch;
    i++;
  }
  return out;
}

// Parse top-level CSS nodes (rules, at-rules with blocks, and bare statements like @layer a, b;).
function parseCSSNodes(src) {
  const nodes = [];
  let i = 0;
  const len = src.length;

  while (i < len) {
    while (i < len && /\s/.test(src[i])) i++;
    if (i >= len) break;

    let start = i;
    let quote = "";
    let paren = 0;
    while (i < len) {
      const ch = src[i];
      if (quote) {
        if (ch === "\\") {
          i += 2;
          continue;
        }
        if (ch === quote) quote = "";
        i++;
        continue;
      }
      if (ch === '"' || ch === "'") {
        quote = ch;
        i++;
        continue;
      }
      if (ch === "(") {
        paren++;
        i++;
        continue;
      }
      if (ch === ")") {
        if (paren > 0) paren--;
        i++;
        continue;
      }
      if (paren === 0 && (ch === "{" || ch === ";")) break;
      i++;
    }

    if (i >= len) break;
    const prelude = src.slice(start, i).trim();

    if (src[i] === ";") {
      nodes.push({ type: "stmt", text: prelude + ";" });
      i++;
      continue;
    }

    // Consume balanced { ... } block
    const bodyStart = i + 1;
    let depth = 1;
    i++;
    quote = "";
    while (i < len && depth > 0) {
      const ch = src[i];
      if (quote) {
        if (ch === "\\") {
          i += 2;
          continue;
        }
        if (ch === quote) quote = "";
        i++;
        continue;
      }
      if (ch === '"' || ch === "'") {
        quote = ch;
        i++;
        continue;
      }
      if (ch === "{") depth++;
      else if (ch === "}") depth--;
      i++;
    }
    const body = src.slice(bodyStart, i - 1);
    nodes.push({ type: "block", prelude, body });
  }
  return nodes;
}

function splitSelectors(prelude) {
  const parts = [];
  let start = 0;
  let paren = 0;
  let bracket = 0;
  let quote = "";
  for (let i = 0; i < prelude.length; i++) {
    const ch = prelude[i];
    if (quote) {
      if (ch === "\\") {
        i++;
        continue;
      }
      if (ch === quote) quote = "";
      continue;
    }
    if (ch === '"' || ch === "'") quote = ch;
    else if (ch === "(") paren++;
    else if (ch === ")" && paren > 0) paren--;
    else if (ch === "[") bracket++;
    else if (ch === "]" && bracket > 0) bracket--;
    else if (ch === "," && paren === 0 && bracket === 0) {
      parts.push(prelude.slice(start, i).trim());
      start = i + 1;
    }
  }
  const tail = prelude.slice(start).trim();
  if (tail) parts.push(tail);
  return parts;
}

function splitDeclarations(body) {
  const decls = [];
  let start = 0;
  let paren = 0;
  let quote = "";
  for (let i = 0; i < body.length; i++) {
    const ch = body[i];
    if (quote) {
      if (ch === "\\") {
        i++;
        continue;
      }
      if (ch === quote) quote = "";
      continue;
    }
    if (ch === '"' || ch === "'") quote = ch;
    else if (ch === "(") paren++;
    else if (ch === ")" && paren > 0) paren--;
    else if (ch === ";" && paren === 0) {
      const d = body.slice(start, i).trim();
      if (d) decls.push(d);
      start = i + 1;
    }
  }
  const tail = body.slice(start).trim();
  if (tail) decls.push(tail);
  return decls;
}

function keepSelector(sel, usedClasses, minimalBoot = false) {
  if (minimalBoot) {
    if (/::view-transition|\[data-tone-(?:accent|density|surface|motion)=|@media\s+print/i.test(sel)) {
      return false;
    }
  }
  const matches = sel.match(/\.tone-[a-zA-Z0-9_-]+/g);
  if (!matches) return true;
  return matches.every((m) => usedClasses.has(m.slice(1)));
}

function collectUsedVarsFromText(text, out) {
  for (const m of text.matchAll(/var\(\s*(--[a-zA-Z0-9_-]+)/g)) {
    out.add(m[1]);
  }
}

function collectTokenDefs(nodes, map) {
  for (const n of nodes) {
    if (n.type !== "block") continue;
    if (n.prelude.startsWith("@")) {
      collectTokenDefs(parseCSSNodes(n.body), map);
      continue;
    }
    for (const d of splitDeclarations(n.body)) {
      const colon = d.indexOf(":");
      if (colon === -1) continue;
      const prop = d.slice(0, colon).trim();
      if (!prop.startsWith("--")) continue;
      const val = d.slice(colon + 1).trim();
      if (!map.has(prop)) map.set(prop, []);
      map.get(prop).push(val);
    }
  }
}

function filterRules(nodes, usedClasses, usedVars, keptKeyframes, minimalBoot = false) {
  const out = [];
  for (const n of nodes) {
    if (n.type === "stmt") {
      if (/^@font-face\b/i.test(n.text)) continue;
      out.push(n.text);
      continue;
    }
    if (/^@font-face\b/i.test(n.prelude)) {
      // Single-file MCP App uses offline system fonts (data-tone-font="system")
      continue;
    }
    if (/^@keyframes\b/i.test(n.prelude)) {
      const name = n.prelude.replace(/^@keyframes\s+/i, "").trim();
      if (keptKeyframes === null || keptKeyframes.has(name)) {
        out.push(`${n.prelude}{${n.body}}`);
        collectUsedVarsFromText(n.body, usedVars);
      }
      continue;
    }
    if (n.prelude.startsWith("@")) {
      if (minimalBoot && /^@media\s+print\b/i.test(n.prelude)) continue;
      const inner = filterRules(parseCSSNodes(n.body), usedClasses, usedVars, keptKeyframes, minimalBoot);
      if (inner.length > 0) {
        out.push(`${n.prelude}{${inner.join("")}}`);
      }
      continue;
    }
    const keptSels = splitSelectors(n.prelude).filter((s) => keepSelector(s, usedClasses, minimalBoot));
    if (keptSels.length === 0) continue;
    const body = n.body.trim();
    if (!body) continue;
    out.push(`${keptSels.join(",")}{${body}}`);
    collectUsedVarsFromText(body, usedVars);
  }
  return out;
}

function filterTokensLayer(nodes, usedVars, minimalBoot = false) {
  const out = [];
  for (const n of nodes) {
    if (n.type === "stmt") {
      out.push(n.text);
      continue;
    }
    if (n.prelude.startsWith("@")) {
      const inner = filterTokensLayer(parseCSSNodes(n.body), usedVars, minimalBoot);
      if (inner.length > 0) {
        out.push(`${n.prelude}{${inner.join("")}}`);
      }
      continue;
    }
    if (minimalBoot && /\[data-tone-(?:accent|density|surface|motion)=/i.test(n.prelude)) {
      continue;
    }
    const decls = splitDeclarations(n.body).filter((d) => {
      const colon = d.indexOf(":");
      if (colon === -1) return false;
      const prop = d.slice(0, colon).trim();
      if (prop.startsWith("--")) return usedVars.has(prop);
      return true;
    });
    if (decls.length > 0) {
      out.push(`${n.prelude}{${decls.join(";")}}`);
    }
  }
  return out;
}

function minifyCSS(css) {
  let out = "";
  let quote = "";
  let i = 0;
  const len = css.length;
  while (i < len) {
    const ch = css[i];
    if (quote) {
      out += ch;
      if (ch === "\\" && i + 1 < len) {
        out += css[i + 1];
        i += 2;
        continue;
      }
      if (ch === quote) quote = "";
      i++;
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
      out += ch;
      i++;
      continue;
    }
    if (/\s/.test(ch)) {
      while (i < len && /\s/.test(css[i])) i++;
      const prev = out[out.length - 1] || "";
      const next = css[i] || "";
      // Preserve single space between identifier/value tokens, drop around delimiters
      if (
        prev &&
        next &&
        !"{};:,>~+".includes(prev) &&
        !"{};:,>~+".includes(next) &&
        !(prev === "(" || next === ")")
      ) {
        out += " ";
      }
      continue;
    }
    if (ch === ";" && css[i + 1] === "}") {
      i++;
      continue;
    }
    out += ch;
    i++;
  }
  return out.replace(/;}/g, "}").trim();
}

function treeShakeToneCSS(rawTone, appCSS, mainJS, opts = {}) {
  const shellHTML = opts.shellHTML !== undefined ? opts.shellHTML : SHELL_HTML;
  const minimalBoot = Boolean(opts.minimalBoot);
  const sourceText = `${shellHTML}\n${appCSS}\n${mainJS}`;
  const usedClasses = new Set();
  for (const m of sourceText.matchAll(/\btone-[a-zA-Z0-9_-]+/g)) {
    usedClasses.add(m[0]);
  }

  const stripped = stripCSSComments(rawTone);
  const topNodes = parseCSSNodes(stripped);

  // Collect custom property definitions for transitive var() dependency closure
  const tokenDefs = new Map();
  collectTokenDefs(topNodes, tokenDefs);

  // Pass 1: filter non-token layers to discover referenced animations & CSS vars
  const usedVars = new Set();
  collectUsedVarsFromText(appCSS, usedVars);
  collectUsedVarsFromText(mainJS, usedVars);
  // Seed baseline theme variables read via JS or host context
  usedVars.add("--tone-bg");
  usedVars.add("--tone-ink");
  usedVars.add("--tone-font-sans");

  const nonTokenDraft = [];
  for (const n of topNodes) {
    if (n.type === "block" && n.prelude === "@layer tone.tokens") continue;
    if (n.type === "block" && n.prelude.startsWith("@layer ")) {
      nonTokenDraft.push(...filterRules(parseCSSNodes(n.body), usedClasses, usedVars, null, minimalBoot));
    } else if (n.type === "block") {
      nonTokenDraft.push(...filterRules([n], usedClasses, usedVars, null, minimalBoot));
    }
  }
  const combinedNonToken = `${appCSS}\n${nonTokenDraft.join("")}`;
  const keptKeyframes = new Set();
  for (const m of combinedNonToken.matchAll(/animation(?:-name)?\s*:\s*([^;{}]+)/gi)) {
    for (const tok of m[1].split(/[\s,]+/)) {
      if (tok && /^tone-[a-zA-Z0-9_-]+$/.test(tok)) keptKeyframes.add(tok);
    }
  }

  // Pass 2: rebuild top-level nodes with filtered keyframes and collect exact vars
  const finalVars = new Set(usedVars);
  const rebuilt = [];
  const tokenLayerNodes = [];
  for (const n of topNodes) {
    if (n.type === "stmt") {
      rebuilt.push(n.text);
      continue;
    }
    if (n.prelude === "@layer tone.tokens") {
      tokenLayerNodes.push(n);
      continue;
    }
    if (n.prelude.startsWith("@layer ")) {
      const inner = filterRules(parseCSSNodes(n.body), usedClasses, finalVars, keptKeyframes, minimalBoot);
      if (inner.length > 0) rebuilt.push(`${n.prelude}{${inner.join("")}}`);
      continue;
    }
    const inner = filterRules([n], usedClasses, finalVars, keptKeyframes, minimalBoot);
    if (inner.length > 0) rebuilt.push(...inner);
  }

  // Compute transitive var() closure inside tone.tokens
  const queue = [...finalVars];
  while (queue.length > 0) {
    const v = queue.pop();
    const vals = tokenDefs.get(v);
    if (!vals) continue;
    for (const val of vals) {
      for (const m of val.matchAll(/var\(\s*(--[a-zA-Z0-9_-]+)/g)) {
        if (!finalVars.has(m[1])) {
          finalVars.add(m[1]);
          queue.push(m[1]);
        }
      }
    }
  }

  const out = [];
  for (const n of topNodes) {
    if (n.type === "stmt") {
      out.push(n.text);
      break;
    }
  }
  for (const n of tokenLayerNodes) {
    const inner = filterTokensLayer(parseCSSNodes(n.body), finalVars, minimalBoot);
    if (inner.length > 0) out.push(`${n.prelude}{${inner.join("")}}`);
  }
  for (const chunk of rebuilt) {
    if (chunk.startsWith("@layer ") && chunk.endsWith(";")) continue;
    out.push(chunk);
  }
  return minifyCSS(out.join(""));
}

const pkgVer = (() => {
  try {
    const vgo = readFileSync(resolve(here, "../internal/version/version.go"), "utf-8");
    const m = vgo.match(/Version\s*=\s*"([^"]+)"/);
    if (m && m[1]) return m[1];
  } catch {}
  try {
    return JSON.parse(readFileSync(resolve(here, "package.json"), "utf-8")).version || "0.0.0";
  } catch {}
  return "0.0.0";
})();

const result = await Bun.build({
  entrypoints: [entryJS],
  target: "browser",
  format: "iife",
  minify: true,
  bundle: true,
  define: {
    __AGYMATE_VERSION__: JSON.stringify(pkgVer),
  },
});

if (!result.success) {
  for (const log of result.logs) {
    console.error(log);
  }
  process.exit(1);
}

const jsCode = await result.outputs[0].text();
const mainJSSrc = readFileSync(entryJS, "utf-8");
const toneCSSRaw = readFileSync(toneCSSPath, "utf-8");
const appCSSRaw = readFileSync(cssPath, "utf-8")
  .replace(/^\s*@import\s+["'][^"']+["']\s*;\s*\r?\n?/gm, "")
  .trim();
const toneMin = treeShakeToneCSS(toneCSSRaw, appCSSRaw, mainJSSrc);
const appMin = minifyCSS(stripCSSComments(appCSSRaw));
const cssCode = `${toneMin}${appMin}`;

const safeCSS = cssCode.replace(/<\/style/gi, "<\\/style");
const safeJS = jsCode.replace(/<\/script/gi, "<\\/script");

const html = `<!DOCTYPE html><html lang="zh-CN" data-tone-font="system"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>AgyMate</title><style>${safeCSS}</style></head>${SHELL_HTML}<script>${safeJS}</script></body></html>`;

mkdirSync(dirname(outPath), { recursive: true });
writeFileSync(outPath, html, "utf-8");

// Tree-shake magpie-plugin/page/tone.css from the same single-source frontend/tokens.css
const magpieDir = resolve(here, "../magpie-plugin/page");
const magpieHTML = readFileSync(resolve(magpieDir, "index.html"), "utf-8");
const magpieBoot = readFileSync(resolve(magpieDir, "boot.js"), "utf-8");
const magpieTone = treeShakeToneCSS(toneCSSRaw, magpieHTML, magpieBoot, {
  shellHTML: "",
  minimalBoot: true,
});
const magpieOutPath = resolve(magpieDir, "tone.css");
writeFileSync(
  magpieOutPath,
  `/* AgyMate Magpie Sidecar Tone UI v1.3 (tree-shaken from frontend/tokens.css by mcpapp-ui/build.mjs) */\n${magpieTone}\n`,
  "utf-8"
);

console.log(
  `Built ${outPath} (${Buffer.byteLength(html, "utf-8")} bytes; css=${Buffer.byteLength(
    safeCSS,
    "utf-8"
  )}B from ${Buffer.byteLength(toneCSSRaw, "utf-8")}B tone.css, js=${Buffer.byteLength(
    safeJS,
    "utf-8"
  )}B) + ${magpieOutPath} (${Buffer.byteLength(magpieTone, "utf-8")}B)`
);
