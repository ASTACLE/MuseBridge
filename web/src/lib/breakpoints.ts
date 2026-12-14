/* Breakpoints: the ONE source of truth for every width at which
 * the shell changes shape.
 *
 * Root cause of the drift this replaces: the same thresholds were
 * hand-copied into index.css @media blocks (400/480/560/767), a JS
 * matchMedia literal in App.tsx (767), Tailwind's implicit sm/lg
 * defaults (640/1024, nowhere written down), and geometry.mjs
 * comparisons (560/768) — five places that could each move alone
 * and silently desync (e.g. JS folding the sidebar at a width
 * where CSS still showed the bottom nav).
 *
 * CSS cannot read a TS constant in @media, and Tailwind reads its
 * breakpoints from @theme, so the values still appear in
 * index.css — but scripts/check-design.mjs parses THIS file and
 * fails the build if index.css @theme/@media, any matchMedia /
 * innerWidth literal in src, or geometry.mjs thresholds disagree
 * with it. Change a width here and the gate names every copy that
 * must move with it.
 *
 * Semantics (all px, viewport width):
 * - capsuleClock: at or below, correction-capsule clock text
 *   hides so the input keeps usable width (max-width query).
 * - windowControls: at or below, minimize/maximize yield so the
 *   close button is never pushed offscreen (max-width query).
 * - planElapsed: at or below, the plan elapsed clock hides.
 * - titlebarCompact: at or below, connection labels collapse to
 *   dots and the title-bar cluster shrinks to 28px buttons.
 * - sm: Tailwind sm: variant starts (min-width query).
 * - shell: the narrow/wide shell split. Narrow is shell - 1 and
 *   below (bottom capsule nav); wide is shell and above (sidebar).
 *   Also Tailwind's md: start, so md: variants and the shell
 *   switch at the same width.
 * - lg: Tailwind lg: variant starts (min-width query). */
export const BREAKPOINTS = {
  capsuleClock: 360,
  windowControls: 400,
  planElapsed: 480,
  titlebarCompact: 560,
  sm: 640,
  shell: 768,
  lg: 1024,
} as const;

export type BreakpointName = keyof typeof BREAKPOINTS;

/** Media query matching the narrow shell (bottom capsule nav). */
export const NARROW_SHELL_QUERY = `(max-width: ${BREAKPOINTS.shell - 1}px)`;
