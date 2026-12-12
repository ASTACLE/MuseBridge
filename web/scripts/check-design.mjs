// Design-system guard (DESIGN.md at repo root). Fails on off-scale values.
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { fileURLToPath } from "node:url";

const src = fileURLToPath(new URL("../src", import.meta.url));
const rules = [
  [/text-\[\d+px\]/g, "arbitrary font size, use text-xs/sm/base/xl/display"],
  [/\b(?:amber|emerald|violet|rose|cyan|red|green|blue|yellow|orange|zinc|gray|slate|stone|neutral|pink|purple|indigo|teal|lime|sky|fuchsia)-\d{2,3}\b/g, "raw palette color, use semantic token"],
  [/\bdark:/g, "handwritten dark: variant, tokens switch theme"],
  [/#[0-9a-fA-F]{6}\b/g, "hex color, use semantic token"],
  [/\b(?:gap-x|gap-y|gap|px|py|pt|pb|pl|pr|p|mx|my|mt|mb|ml|mr|m|space-x|space-y)-(?:0\.5|1\.5|2\.5|3\.5)\b/g, "half-step spacing, use 4px multiples"],
  [/\brounded-2xl\b/g, "rounded-2xl off scale, use rounded-xl"],
  [/\brounded(?=[\s"])/g, "bare rounded off scale, use rounded-md"],
  [/\bshadow-(?:xs|md|lg|xl|2xl)\b/g, "shadow off scale, use shadow-sm/card/panel"],
  [/\bshadow-\[/g, "arbitrary shadow, use shadow-sm/card/panel"],
  [/\bduration-(?!150\b|200\b)\d+\b/g, "duration off scale, use 150/200"],
];
const allow = [/components\/ui\/sonner\.tsx$/];
let bad = 0;
function walk(dir) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) walk(p);
    else if (/\.(tsx|css)$/.test(name)) {
      const rel = relative(src, p);
      const text = readFileSync(p, "utf8");
      if (name.endsWith(".css") && text.includes("!important")) {
        console.log(`${rel}: !important forbidden (DESIGN.md)`); bad++;
      }
      if (allow.some((re) => re.test(rel))) continue;
      for (const [re, msg] of rules) {
        for (const m of text.matchAll(re)) {
          const line = text.slice(0, m.index).split("\n").length;
          console.log(`${rel}:${line}: ${m[0]} — ${msg}`); bad++;
        }
      }
    }
  }
}
walk(src);
if (bad) { console.error(`check:design FAILED, ${bad} violation(s)`); process.exit(1); }
console.log("check:design OK");
