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
const themeTokens = {};
for (const theme of ["light", "dark"]) {
  const block = css.match(
    new RegExp(`:root\\[data-theme="${theme}"\\] \\{([\\s\\S]*?)\\n\\}`),
  )?.[1];
  if (!block) { console.log(`index.css: ${theme} token block missing`); bad++; continue; }
  const tokens = {};
  for (const m of block.matchAll(/--([\w-]+):\s*oklch\(([^)]+)\)/g))
    tokens[m[1]] = m[2].trim().split(/\s+/).map(Number);
  themeTokens[theme] = tokens;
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

// ---- Accent presets + derived tint contrast ----
// A preset overrides the primary family; re-run every
// primary/ring pairing per preset x theme, plus the derived
// accent-tint mix and user-bubble derivation (
// computed here the same way the browser mixes), so a pretty
// hue that breaks readability fails the build instead of
// shipping. The user bubble MUST stay derived from --primary:
// it was a fixed bridge-blue oklch, so switching to rose left
// the biggest colored surface in the stream blue.
{
  // color-mix(in oklab, ...): rectangular mix, no hue rotation.
  const mixOklch = (a, b, pctA) => {
    const t = pctA / 100;
    const lab = ([l, c, h]) => [l, c * Math.cos(h * Math.PI / 180), c * Math.sin(h * Math.PI / 180)];
    const [la, aa, ba] = lab(a), [lb, ab, bb] = lab(b);
    const l = la * t + lb * (1 - t);
    const x = aa * t + ab * (1 - t), y = ba * t + bb * (1 - t);
    return [l, Math.hypot(x, y), Math.atan2(y, x) * 180 / Math.PI];
  };
  const PRIMARY_PAIRS = CONTRAST_PAIRS.filter(
    ([fg, bg]) => fg.startsWith("primary") || bg === "primary",
  );
  // Presets also override sidebar-primary; its foreground pair
  // must be re-checked per preset too (the primary filter above
  // does not match "sidebar-primary*", so a preset hue could
  // break sidebar-primary-foreground unreadably and pass).
  const SIDEBAR_PRIMARY_PAIRS = CONTRAST_PAIRS.filter(
    ([fg, bg]) => fg.startsWith("sidebar-primary") || bg === "sidebar-primary",
  );
  const RING_PAIRS = CONTRAST_ICON_PAIRS.filter(([fg]) => fg === "ring");
  const presets = new Map(); // name -> {light: tokens, dark: tokens}
  for (const m of css.matchAll(
    /:root\[data-theme="(light|dark)"\]\[data-accent="([\w-]+)"\]\{([^}]*)\}/g,
  )) {
    const [, theme, name, body] = m;
    const over = {};
    for (const t of body.matchAll(/--([\w-]+):\s*oklch\(([^)]+)\)/g))
      over[t[1]] = t[2].trim().split(/\s+/).map(Number);
    if (!presets.has(name)) presets.set(name, {});
    presets.get(name)[theme] = over;
  }
  // theme.tsx menu list and CSS preset blocks must agree.
  const themeTsx = readFileSync(join(src, "theme.tsx"), "utf8");
  const accentBlock = themeTsx.slice(
    themeTsx.indexOf("ACCENT_PRESETS"),
    themeTsx.indexOf("] as const;", themeTsx.indexOf("ACCENT_PRESETS")),
  );
  const menuPresets = [...accentBlock.matchAll(/\{ value: "([\w-]+)", label:/g)]
    .map((m) => m[1]);
  for (const name of menuPresets) {
    if (name !== "bridge" && !presets.has(name)) {
      console.log(`theme.tsx: accent preset "${name}" has no token block in index.css`);
      bad++;
    }
  }
  for (const name of presets.keys()) {
    if (!menuPresets.includes(name)) {
      console.log(`index.css: accent preset "${name}" is not in the theme.tsx menu`);
      bad++;
    }
  }
  // User-bubble lightness/chroma are parsed from index.css,
  // never hand-copied here, and a fixed-color bubble fails.
  const bubbleLC = {};
  for (const theme of ["light", "dark"]) {
    const m = css.match(new RegExp(
      `:root\\[data-theme="${theme}"\\]\\{--user-bubble:oklch\\(from var\\(--primary\\) ([\\d.]+) ([\\d.]+) h\\)\\}`,
    ));
    if (!m) {
      console.log(`index.css ${theme}: --user-bubble must derive hue from --primary via oklch(from ...) (fixed tint stays bridge-blue under other presets)`);
      bad++;
    } else bubbleLC[theme] = [Number(m[1]), Number(m[2])];
  }
  if (/--user-bubble:\s*oklch\((?!from)/.test(css)) {
    console.log("index.css: --user-bubble fixed oklch forbidden, derive from --primary");
    bad++;
  }
  const checkTint = (label, theme, tokens) => {
    const tint = mixOklch(tokens.primary, tokens.card, 12);
    const tintFg = mixOklch(tokens.primary, tokens.foreground, 78);
    const ratio = contrast(tintFg, tint);
    if (ratio < 4.5) {
      console.log(`index.css ${label}: accent-tint-foreground on accent-tint contrast ${ratio.toFixed(2)} < 4.5`);
      bad++;
    }
    if (bubbleLC[theme]) {
      const bubble = [bubbleLC[theme][0], bubbleLC[theme][1], tokens.primary[2]];
      const bubbleRatio = contrast(tokens.foreground, bubble);
      if (bubbleRatio < 4.5) {
        console.log(`index.css ${label}: foreground on user-bubble contrast ${bubbleRatio.toFixed(2)} < 4.5`);
        bad++;
      }
    }
  };
  for (const theme of ["light", "dark"]) {
    if (themeTokens[theme]) checkTint(`${theme} bridge`, theme, themeTokens[theme]);
  }
  for (const [name, byTheme] of presets) {
    for (const theme of ["light", "dark"]) {
      const over = byTheme[theme];
      if (!over) {
        console.log(`index.css: accent preset "${name}" missing ${theme} block`);
        bad++; continue;
      }
      const tokens = { ...themeTokens[theme], ...over };
      for (const [pairs, min] of [[PRIMARY_PAIRS, 4.5], [SIDEBAR_PRIMARY_PAIRS, 4.5], [RING_PAIRS, 3]]) {
        for (const [fg, bg] of pairs) {
          const ratio = contrast(tokens[fg], tokens[bg]);
          if (ratio < min) {
            console.log(`index.css ${theme} accent=${name}: --${fg} on --${bg} contrast ${ratio.toFixed(2)} < ${min}`);
            bad++;
          }
        }
      }
      checkTint(`${theme} accent=${name}`, theme, tokens);
      // Menu swatch dot must equal the preset's light primary.
      if (theme === "light") {
        const sw = css.match(new RegExp(
          `\\.mb-accent-swatch\\[data-swatch="${name}"\\]\\{background:oklch\\(([^)]+)\\)\\}`,
        ));
        const want = over.primary.join(" ");
        if (!sw || sw[1].trim() !== want) {
          console.log(`index.css: accent swatch "${name}" must equal its light --primary oklch(${want})`);
          bad++;
        }
      }
    }
  }
  const bridgeSw = css.match(
    /\.mb-accent-swatch\[data-swatch="bridge"\]\{background:oklch\(([^)]+)\)\}/,
  );
  if (!bridgeSw || bridgeSw[1].trim() !== themeTokens.light.primary.join(" ")) {
    console.log("index.css: accent swatch \"bridge\" must equal light --primary");
    bad++;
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
  [".mb-main-nav{flex-direction:row", "narrow main nav capsule container missing"],
  ["border-radius:999px;background:var(--float-surface)", "narrow main nav must be a filled pill container on the float surface"],
  [".mb-nav-indicator{display:block;position:absolute;inset:0;border-radius:999px;background:var(--accent)}", "selected nav item must carry ONE shared sliding indicator pill"],
  [".mb-nav-item:active{transform:scale(.97)}", "nav press must stay restrained 97% (94% read as coarse)"],
  ["--capsule-height:48px", "capsule height token must stay Muse-web 48px"],
  ["--capsule-btn:36px", "capsule button token must stay 36px"],
  [".mb-capsule-bar{height:var(--capsule-height);background:var(--float-surface)", "correction capsule must use capsule tokens"],
  [".mb-jump-pill{height:var(--capsule-btn);background:var(--accent-tint);color:var(--accent-tint-foreground);box-shadow:var(--shadow-float)}", "jump pill must be accent-tint on the shared float shadow"],
  ["--shadow-float: 0 1px 2px rgba(30, 35, 45, 0.04),\n    0 8px 24px -12px rgba(30, 35, 45, 0.12);", "float shadow must stay Muse-web light (one soft diffuse layer)"],
]) {
  if (!css.includes(needle)) { console.log(`index.css: ${msg}`); bad++; }
}
if (/\.mb-nav-active svg\{fill:/.test(css)) { console.log("index.css: nav icon must never be force-filled (stroke icon turns into black blob)"); bad++; }
{
  const approvals = readFileSync(join(src, "components/approvals-panel.tsx"), "utf8");
  if (!approvals.includes("rounded-xl bg-card p-5 shadow-panel"))
    { console.log("approvals-panel.tsx: approval card must be borderless rounded-xl bg-card p-5 (Muse card)"); bad++; }
  if (!approvals.includes('data-mb-approval-title=""'))
    { console.log("approvals-panel.tsx: approval title row marker missing (geometry asserts no badge squeeze)"); bad++; }
}

// ---- Breakpoint single source (lib/breakpoints.ts) ----
// Root cause of the old drift: 400/480/560/767 lived in CSS
// @media, 767 again as a JS matchMedia literal, 640/1024 only as
// Tailwind's unwritten defaults, and 560/768 again in
// geometry.mjs — any one could move alone. breakpoints.ts is now
// the one source; CSS/Tailwind/geometry copies are validated
// against it here, and new hand-copied literals fail the build.
{
  const bpText = readFileSync(join(src, "lib/breakpoints.ts"), "utf8");
  const bp = {};
  for (const m of bpText.matchAll(/^\s{2}(\w+):\s*(\d+),$/gm)) bp[m[1]] = Number(m[2]);
  for (const k of ["capsuleClock", "windowControls", "planElapsed", "titlebarCompact", "sm", "shell", "lg"])
    if (!bp[k]) { console.log(`breakpoints.ts: missing ${k}`); bad++; }
  // Tailwind @theme breakpoints must equal sm/shell(md)/lg.
  for (const [name, want] of [["sm", bp.sm], ["md", bp.shell], ["lg", bp.lg]]) {
    const m = css.match(new RegExp(`--breakpoint-${name}:\\s*(\\d+)px`));
    if (!m || Number(m[1]) !== want) {
      console.log(`index.css: --breakpoint-${name} must be ${want}px (lib/breakpoints.ts)`);
      bad++;
    }
  }
  // Every @media width in index.css must be a named threshold:
  // max-width queries use the three compact thresholds or
  // shell-1 (narrow shell); min-width queries use sm/shell/lg.
  const maxAllowed = new Set([bp.capsuleClock, bp.windowControls, bp.planElapsed, bp.titlebarCompact, bp.shell - 1]);
  const minAllowed = new Set([bp.sm, bp.shell, bp.lg]);
  for (const m of css.matchAll(/@media \((max|min)-width:(\d+)px\)/g)) {
    const ok = m[1] === "max" ? maxAllowed.has(Number(m[2])) : minAllowed.has(Number(m[2]));
    if (!ok) {
      console.log(`index.css: @media (${m[1]}-width:${m[2]}px) is not a lib/breakpoints.ts threshold — add it there first, named`);
      bad++;
    }
  }
  // No hand-copied width literals in src: matchMedia width
  // queries and innerWidth comparisons go through breakpoints.ts;
  // arbitrary breakpoint variants and xl:/2xl: (1280/1536, not in
  // the source) are banned outright.
  for (const name of readdirSync(src, { recursive: true })) {
    const rel = String(name).split("\\").join("/");
    if (!/\.(tsx|ts)$/.test(rel) || rel === "lib/breakpoints.ts") continue;
    const text = readFileSync(join(src, rel), "utf8");
    for (const [re, msg] of [
      [/matchMedia\(\s*["'`][^"'`]*\b(?:max|min)-width:\s*\d+px/g, "matchMedia width literal — import the query from lib/breakpoints.ts"],
      [/innerWidth\s*(?:<|<=|>|>=|===?|!==?)\s*\d+/g, "innerWidth compared to a literal — compare against BREAKPOINTS"],
      [/\b(?:min|max)-\[\d+px\]:/g, "arbitrary breakpoint variant — use sm:/md:/lg: from lib/breakpoints.ts"],
      [/\b(?:xl|2xl):/g, "xl:/2xl: breakpoint is not in lib/breakpoints.ts — add it there first, named"],
    ]) {
      for (const m of text.matchAll(re)) {
        const line = text.slice(0, m.index).split("\n").length;
        console.log(`${rel}:${line}: ${m[0]} — ${msg}`); bad++;
      }
    }
  }
  // geometry.mjs derives its thresholds from breakpoints.ts; a
  // comparison against a copied literal there fails here too.
  const geo = readFileSync(new URL("./geometry.mjs", import.meta.url), "utf8");
  if (!geo.includes("lib/breakpoints.ts")) {
    console.log("geometry.mjs: must derive breakpoint thresholds from lib/breakpoints.ts"); bad++;
  }
  for (const m of geo.matchAll(/(?:<|<=|>|>=|===?)\s*(?:400|480|560|640|767|768|1024)\b/g)) {
    console.log(`geometry.mjs: threshold literal "${m[0]}" — use the BREAKPOINTS value parsed from lib/breakpoints.ts`);
    bad++;
  }
  // One main nav in the DOM: App renders it once (grid area
  // "nav"); a second copy hidden per width is the regression
  // this replaced.
  const app = readFileSync(join(src, "App.tsx"), "utf8");
  const navCount = (app.match(/aria-label="主导航"/g) || []).length;
  if (navCount !== 1) {
    console.log(`App.tsx: main nav rendered ${navCount} times, must be exactly 1 (responsive single DOM)`);
    bad++;
  }
  // NavButton's accessible name must carry the waiting count
  // (badge is visual-only otherwise).
  if (!app.includes("个任务等待你确认") || !/aria-label=\{label\}/.test(app)) {
    console.log("App.tsx: NavButton aria-label must include the waiting-task count");
    bad++;
  }
  if (/mb-bottom-nav|\.mb-sidebar(?![\w-])|"mb-sidebar[\s"]/.test(app + css)) {
    console.log("App.tsx/index.css: mb-bottom-nav/mb-sidebar are retired — the one nav is .mb-main-nav");
    bad++;
  }
}
if (bad) { console.error(`check:design FAILED, ${bad} violation(s)`); process.exit(1); }
console.log("check:design OK");
