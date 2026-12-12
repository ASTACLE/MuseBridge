// Session token for /local/v1/ routes: injected by the gateway
// into index.html as a meta tag (see internal/gateway/security.go).
// Wrapping fetch once here covers every scattered /local/ call in
// pages and lib/api without touching each call site.
export function installSessionFetch(): void {
  const token =
    document.querySelector<HTMLMetaElement>('meta[name="mb-session"]')
      ?.content ?? "";
  if (!token) return;
  const orig = window.fetch.bind(window);
  window.fetch = (input: RequestInfo | URL, init?: RequestInit) => {
    const url =
      typeof input === "string"
        ? input
        : input instanceof URL
          ? input.pathname
          : new URL(input.url, window.location.href).pathname;
    if (url.startsWith("/local/")) {
      const headers = new Headers(
        init?.headers ??
          (input instanceof Request ? input.headers : undefined),
      );
      headers.set("X-MB-Session", token);
      return orig(input, { ...init, headers });
    }
    return orig(input, init);
  };
}
