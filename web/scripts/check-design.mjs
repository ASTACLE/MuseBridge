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
  // Spacing scale: 0/1/2/3/4/5/6/8 only (0/4/8/12/16/20/24/32px; 5=Muse card padding 20)
  [/\b(?:gap-x|gap-y|gap|px|py|pt|pb|pl|pr|p|mx|my|mt|mb|ml|mr|m|space-x|space-y)-(?:0\.5|1\.5|2\.5|3\.5|4\.5|7|9|10|11|12|14|16|20|24|28|32|36|40|48|56|64|72|80|96)\b/g, "spacing off scale, use 0/1/2/3/4/5/6/8 (see baseline for indent/clearance)"],
  // Radius / shadow
  // Pill system （批5): buttons/inputs/selects/badges/menu items/
  // list rows are rounded-full; rounded-md is retired entirely
  // so the old 8px rectangle cannot creep back.
  [/\brounded-(?:2xl|3xl|4xl|none|md)\b/g, "radius off scale, use rounded-sm(checkbox)/lg(inner block 16)/xl(card 24)/full(pill)"],
  [/\brounded(?=[\s"])/g, "bare rounded off scale, use rounded-full"],
  [/focus-visible:ring-\[3px\]/g, "stacked focus ring, the one global :focus-visible outline is the indicator (DESIGN.md)"],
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

// ---- Contrast gate (WCAG 4.5:1 for text) ----
// Root cause of the dark warn banner being unreadable (1.15:1) and
// light status badges being weak (2.6-3.1:1): tokens existed without
// paired foregrounds and nothing checked the pairs. Every
// text-on-surface pairing the UI uses is listed here; a token edit
// that breaks one fails the build. Status solids (ok/warn/bad) are
// for dots/borders only — text uses *-foreground, enforced below.
function oklchToLinear([L, C, h]) {
  const rad = (h * Math.PI) / 180;
  const a = C * Math.cos(rad), b = C * Math.sin(rad);
  const l = (L + 0.3963377774 * a + 0.2158037573 * b) ** 3;
  const m = (L - 0.1055613458 * a - 0.0638541728 * b) ** 3;
  const s = (L - 0.0894841775 * a - 1.291485548 * b) ** 3;
  return [
    4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  ].map((v) => Math.min(1, Math.max(0, v)));
}
function luminance(oklch) {
  const [r, g, b] = oklchToLinear(oklch);
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}
function contrast(a, b) {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}
const css = readFileSync(join(src, "index.css"), "utf8");
const CONTRAST_PAIRS = [
  ["foreground", "background"], ["foreground", "card"],
  ["foreground", "muted"], ["foreground", "secondary"],
  ["foreground", "accent"], ["foreground", "sidebar"],
  ["foreground", "popover"], ["foreground", "ok-bg"],
  ["foreground", "warn-bg"], ["foreground", "bad-bg"],
  ["card-foreground", "card"], ["popover-foreground", "popover"],
  ["muted-foreground", "background"], ["muted-foreground", "card"],
  ["muted-foreground", "muted"], ["muted-foreground", "sidebar"],
  ["muted-foreground", "popover"], ["muted-foreground", "secondary"],
  ["muted-foreground", "accent"], ["muted-foreground", "warn-bg"],
  ["muted-foreground", "bad-bg"],
  ["primary-foreground", "primary"], ["primary", "background"],
  ["primary", "card"], ["primary", "muted"], ["primary", "secondary"],
  ["primary", "accent"], ["primary", "sidebar"], ["primary", "popover"],
  ["primary", "sidebar-accent"],
  ["destructive-foreground", "destructive"], ["destructive", "card"],
  ["destructive", "background"], ["destructive", "popover"],
  ["secondary-foreground", "secondary"],
  ["secondary-foreground", "background"], ["secondary-foreground", "card"],
  ["accent-foreground", "accent"], ["accent-foreground", "background"],
  ["sidebar-foreground", "sidebar"],
  ["sidebar-foreground", "sidebar-accent"],
  ["sidebar-primary-foreground", "sidebar-primary"],
  ["sidebar-accent-foreground", "sidebar-accent"],
  ["sidebar-accent-foreground", "sidebar"],
  ["ok-foreground", "ok-bg"], ["ok-foreground", "card"],
  ["ok-foreground", "background"], ["ok-foreground", "muted"],
  ["warn-foreground", "warn-bg"], ["warn-foreground", "card"],
  ["warn-foreground", "background"], ["warn-foreground", "muted"],
  ["bad-foreground", "bad-bg"], ["bad-foreground", "card"],
  ["bad-foreground", "background"], ["bad-foreground", "muted"],
  ["bad-foreground", "secondary"],
  ["terminal-fg", "terminal-bg"],
  ["window-close-foreground", "window-close"],
  // Avatar initials (text-base semibold = normal text, 4.5) on tiles.
  ["primary-foreground", "tile-1"], ["primary-foreground", "tile-2"],
  ["primary-foreground", "tile-3"], ["primary-foreground", "tile-4"],
  ["primary-foreground", "tile-5"], ["primary-foreground", "tile-6"],
];
// Non-text (WCAG 1.4.11, 3:1): status dots, focus ring, solid
// status borders on the surfaces they actually sit on. Listed
// separately so the 4.5 text claim stays honest.
const CONTRAST_ICON_PAIRS = [
  ["ok", "card"], ["ok", "background"], ["ok", "secondary"],
  ["warn", "card"], ["warn", "background"], ["warn", "secondary"],
  ["bad", "card"], ["bad", "background"], ["bad", "secondary"],
  ["ring", "background"], ["ring", "card"], ["ring", "sidebar"],
];
for (const theme of ["light", "dark"]) {
  const block = css.match(
    new RegExp(`:root\\[data-theme="${theme}"\\] \\{([\\s\\S]*?)\\n\\}`),
  )?.[1];
  if (!block) { console.log(`index.css: ${theme} token block missing`); bad++; continue; }
  const tokens = {};
  for (const m of block.matchAll(/--([\w-]+):\s*oklch\(([^)]+)\)/g))
    tokens[m[1]] = m[2].trim().split(/\s+/).map(Number);
  for (const [pairs, min] of [[CONTRAST_PAIRS, 4.5], [CONTRAST_ICON_PAIRS, 3]]) {
    for (const [fg, bg] of pairs) {
      if (!tokens[fg] || !tokens[bg]) {
        console.log(`index.css ${theme}: missing token --${tokens[fg] ? bg : fg} for contrast pair ${fg}/${bg}`);
        bad++; continue;
      }
      const ratio = contrast(tokens[fg], tokens[bg]);
      if (ratio < min) {
        console.log(`index.css ${theme}: --${fg} on --${bg} contrast ${ratio.toFixed(2)} < ${min}`);
        bad++;
      }
    }
  }
}
// Status solid as text / solid status background behind text: the
// paired *-bg + *-foreground is the only readable combination.
function walkText(dir) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) walkText(p);
    else if (/\.tsx$/.test(name) && !name.endsWith(".test.tsx")) {
      const rel = relative(src, p).split("\\").join("/");
      const text = readFileSync(p, "utf8");
      for (const m of text.matchAll(/\btext-(ok|warn|bad)(?![-\w])/g)) {
        const line = text.slice(0, m.index).split("\n").length;
        console.log(`${rel}:${line}: ${m[0]} — status solid as text, use text-${m[1]}-foreground`);
        bad++;
      }
      for (const m of text.matchAll(/\bbg-(ok|warn|bad)(?![-\w/])/g)) {
        const lineText = text.slice(text.lastIndexOf("\n", m.index) + 1, text.indexOf("\n", m.index));
        if (/\btext-/.test(lineText)) {
          const line = text.slice(0, m.index).split("\n").length;
          console.log(`${rel}:${line}: bg-${m[1]} behind text — use bg-${m[1]}-bg with text-${m[1]}-foreground`);
          bad++;
        }
      }
    }
  }
}
walkText(src);

// Pill primitives must stay pill: the shared button/input/select/
// badge/menu/list-row components carry rounded-full themselves, so
// no caller can reintroduce a rectangular control by omission.
for (const f of ["components/ui/button.tsx", "components/ui/input.tsx",
  "components/ui/select.tsx", "components/ui/badge.tsx",
  "components/ui/dropdown-menu.tsx", "components/ui/list-row.tsx",
  "components/ui/tooltip.tsx"]) {
  const text = readFileSync(join(src, f), "utf8");
  if (!text.includes("rounded-full")) {
    console.log(`${f}: pill primitive lost rounded-full (DESIGN.md 药丸定版）`); bad++;
  }
}
// Pulse only for truly running/loading: waiting/paused are stopped
// states and must not pulse. Allowlist is the three places that
// encode a live state; anywhere else animate-pulse fails.
const PULSE_ALLOW = new Set(["lib/task-status.ts", "components/status-dot.tsx", "components/task-stream.tsx", "components/ui/skeleton.tsx"]);
function walkPulse(dir) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) walkPulse(p);
    else if (/\.(tsx|ts)$/.test(name) && !name.endsWith(".test.ts") && !name.endsWith(".test.tsx")) {
      const rel = relative(src, p).split("\\").join("/");
      if (PULSE_ALLOW.has(rel)) continue;
      if (readFileSync(p, "utf8").includes("animate-pulse")) {
        console.log(`${rel}: animate-pulse outside live-state allowlist (DESIGN.md 脉冲只留真运行）`); bad++;
      }
    }
  }
}
walkPulse(src);
// Danger-button caliber (批3 unified, review minor): entry buttons
// that only OPEN a confirm are outline light-red
// (variant="destructive-outline"); the solid red
// variant="destructive" is reserved for the confirm dialog's
// final button, so a stray solid red entry cannot creep back.
for (const name of readdirSync(src, { recursive: true })) {
  const rel = String(name).split("\\").join("/");
  if (!rel.endsWith(".tsx") || rel.endsWith(".test.tsx")) continue;
  if (rel === "components/confirm-dialog.tsx") continue;
  const text = readFileSync(join(src, rel), "utf8");
  if (/variant=(?:"destructive"|\{[^}]*"destructive")/.test(text)) {
    console.log(`${rel}: solid destructive outside confirm dialog — entry buttons use variant="destructive-outline"`);
    bad++;
  }
}
// Muse alignment locks (2026-12-14 Xiaowen annotated screenshot):
// card radius ~20 / inner block ~14, bottom nav is ONE pill
// container with a selected pill inside (never bare icons on a
// hairline), approval card is borderless p-6 with the title on
// its own row. These regressed once by drift; assert the shapes.
for (const [needle, msg] of [
  ["--radius-xl: 1.5rem", "card radius must stay 24px (Muse mobile card)"],
  ["--radius-lg: 1rem", "inner-block radius must stay 16px"],
  [".mb-bottom-nav{display:flex", "bottom nav capsule container missing"],
  ["border-radius:999px;background:color-mix(in oklch,var(--card)", "bottom nav must be a filled pill container"],
  [".mb-bottom-indicator{position:absolute;inset:0;border-radius:999px;background:var(--accent)}", "selected bottom item must carry ONE shared sliding indicator pill"],
  [".mb-bottom-item:active{transform:scale(.97)}", "bottom press must stay restrained 97% (94% read as coarse)"],
]) {
  if (!css.includes(needle)) { console.log(`index.css: ${msg}`); bad++; }
}
if (/\.mb-bottom-active svg\{fill:/.test(css)) { console.log("index.css: bottom icon must never be force-filled (stroke icon turns into black blob)"); bad++; }
{
  const approvals = readFileSync(join(src, "components/approvals-panel.tsx"), "utf8");
  if (!approvals.includes("rounded-xl bg-card p-5 shadow-panel"))
    { console.log("approvals-panel.tsx: approval card must be borderless rounded-xl bg-card p-5 (Muse card)"); bad++; }
  if (!approvals.includes('data-mb-approval-title=""'))
    { console.log("approvals-panel.tsx: approval title row marker missing (geometry asserts no badge squeeze)"); bad++; }
}
if (bad) { console.error(`check:design FAILED, ${bad} violation(s)`); process.exit(1); }
console.log("check:design OK");
