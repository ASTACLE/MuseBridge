/* The one way a caught value becomes display text. catch binds
 * unknown (anything can be thrown); pages used to force-cast
 * (e as Error).message in 21 places, which lies when a non-Error
 * is thrown and hides that lie from the compiler. Narrow here,
 * once: Error with a message wins, then the caller's fallback,
 * then String(e) so nothing renders as a blank failure.
 * Lives apart from lib/api so low-level hooks/components can use
 * it without depending on the whole API module. */
export function errorText(e: unknown, fallback?: string): string {
  if (e instanceof Error && e.message) return e.message;
  return fallback ?? String(e);
}
