/**
 * The specs declare paths from the root of the host (`/api`, `/apis`), so when Grafana is served from a
 * sub-path the requests Swagger UI builds from them miss it. The page is served at `<sub-path>/swagger`,
 * which makes its own directory the sub-path.
 */
export function withSubPath(requestUrl: string, pageUrl: string): string {
  const base = new URL('.', pageUrl);
  const url = new URL(requestUrl, pageUrl);

  // Compare hosts, not origins: the v2 spec lists http first, so its requests use http even on an https page.
  if (url.host !== base.host || url.pathname.startsWith(base.pathname)) {
    return requestUrl;
  }

  url.pathname = base.pathname + url.pathname.substring(1);
  return url.href;
}
