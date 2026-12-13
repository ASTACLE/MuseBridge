// Design-system guard (DESIGN.md at repo root). Fails the build on
// off-scale values. Baseline exemptions live in design-baseline.json
// with reasons; new violations beyond the baseline fail.
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { fileURLToPath } from "node:url";

const src = fileURLToPath(new URL("../src", import.meta.url));
const baseline = JSON.parse(
  readFileSync(new URL("./design-baseline.json", import.meta.url), "utf8"),
);

const rules = [
  // Arbitrary values / raw colors
  [/\b(?:text|bg|border|ring|fill|stroke|from|to|via|outline|decoration)-\[#[^\]]+\]/g, "arbitrary color, use semantic token"],
  [/\btext-\[\d+(?:px|rem|em)\]/g, "arbitrary font size, use text-xs/sm/base/xl/display"],
  [/\b(?:amber|emerald|violet|rose|cyan|red|green|blue|yellow|orange|zinc|gray|slate|stone|neutral|pink|purple|indigo|teal|lime|sky|fuchsia)-\d{2,3}\b/g, "raw palette color, use semantic token"],
  [/\b(?:bg|text|border|ring|fill|stroke|from|to|via)-(?:white|black)\b/g, "raw white/black, use semantic token (primary-foreground/scrim)"],
  [/\bdark:/g, "handwritten dark: variant, tokens switch theme"],
  [/#[0-9a-fA-F]{3,8}\b/g, "hex color, use semantic token"],
  [/\b(?:rgb|rgba|hsl|hsla|oklch)\(/g, "raw color function in component, use semantic token"],
  // Type scale
  [/\btext-(?:lg|2xl|3xl|4xl|5xl|6xl|7xl|8xl|9xl)\b/g, "font size off scale, use text-xs/sm/base/xl/display"],
  [/\bfont-(?:thin|extralight|light|extrabold|black)\b/g, "font weight off scale, use normal/medium/semibold/bold"],
  // Spacing scale: 0/1/2/3/4/6/8 only (0/4/8/12/16/24/32px)
  [/\b(?:gap-x|gap-y|gap|px|py|pt|pb|pl|pr|p|mx|my|mt|mb|ml|mr|m|space-x|space-y)-(?:0\.5|1\.5|2\.5|3\.5|4\.5|5|7|9|10|11|12|14|16|20|24|28|32|36|40|48|56|64|72|80|96)\b/g, "spacing off scale, use 0/1/2/3/4/6/8 (see baseline for indent/clearance)"],
  // Radius / shadow
  [/\brounded-(?:2xl|3xl|4xl|none)\b/g, "radius off scale, use rounded-sm/md/lg/xl/full"],
  [/\brounded(?=[\s"])/g, "bare rounded off scale, use rounded-md"],
  [/\bshadow-(?:xs|md|lg|xl|2xl|inner)\b/g, "shadow off scale, use shadow-sm/card/panel (shadow-none allowed)"],
  [/\bshadow-\[/g, "arbitrary shadow, use shadow-sm/card/panel"],
  // Motion
  [/\bduration-(?!150\b|200\b)\d+\b/g, "duration off scale, use 150/200"],
  [/\bease-(?:in|out|in-out|linear)\b/g, "easing off scale, use ease-standard"],
  [/\bduration:\s*0\.(?!15\b|2\b|20\b)\d+/g, "motion duration off scale, use 0.15/0.2"],
  // Important modifier on utilities (sonner exempted below)
  [/(?<![\w!])!(?:bg|text|border|ring|p|px|py|pt|pb|pl|pr|m|mx|my|mt|mb|ml|mr|gap|rounded|shadow|font|w|h|size|flex|grid|hidden|block|opacity)-/g, "important utility forbidden (DESIGN.md)"],
];

// Arbitrary-value utilities: only the geometry allowlist may appear.
const arbitraryAllow = new Set(baseline.arbitraryAllow.map((e) => e.token));
const arbitraryRe = /\b[a-z][a-z-]*-\[[^\]\s]+\]/g;
const arbitrarySkip = /^(?:data|has|group-data|peer-data|aria)-/;

const spacingExempt = new Set(
  baseline.spacingExempt.map((e) => `${e.file}:${e.token}`),
);
const fileAllow = [/components\/ui\/sonner\.tsx$/];

let bad = 0;
const buttonCounts = {};
function walk(dir) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) walk(p);
    else if (/\.(tsx|ts|css)$/.test(name)) {
      const rel = relative(src, p).split("\\").join("/");
      const text = readFileSync(p, "utf8");
      // Sole exception: the prefers-reduced-motion kill-switch,
      // which by definition must override every animation.
      const stripped = text.replace(/@media \(prefers-reduced-motion:reduce\)\{[\s\S]*?\n\}/, "");
      if (stripped.includes("!important")) {
        console.log(`${rel}: !important forbidden (DESIGN.md)`); bad++;
      }
      if (name.endsWith(".css")) continue; // token definitions live here
      const buttons = (text.match(/<button[\s>]/g) || []).length;
      if (buttons) buttonCounts[rel] = buttons;
      if (fileAllow.some((re) => re.test(rel))) continue;
      for (const [re, msg] of rules) {
        for (const m of text.matchAll(re)) {
          if (spacingExempt.has(`${rel}:${m[0]}`)) continue;
          const line = text.slice(0, m.index).split("\n").length;
          console.log(`${rel}:${line}: ${m[0]} — ${msg}`); bad++;
        }
      }
      for (const m of text.matchAll(arbitraryRe)) {
        if (arbitrarySkip.test(m[0]) || arbitraryAllow.has(m[0])) continue;
        const line = text.slice(0, m.index).split("\n").length;
        console.log(`${rel}:${line}: ${m[0]} — arbitrary value not in baseline allowlist (DESIGN.md)`); bad++;
      }
    }
  }
}
walk(src);

// Native <button>: baseline count per file; growth fails (use ui Button
// or register the icon/list-row exception in design-baseline.json).
for (const [file, count] of Object.entries(buttonCounts)) {
  const base = baseline.nativeButton[file]?.count ?? 0;
  if (count > base) {
    console.log(`${file}: native <button> x${count} exceeds baseline x${base} — use components/ui Button or register exception with reason`);
    bad++;
  }
}
if (bad) { console.error(`check:design FAILED, ${bad} violation(s)`); process.exit(1); }
console.log("check:design OK");
