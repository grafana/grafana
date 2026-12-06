const defaultViewMeta = 'meta[name="swagger-default-view"]';

/**
 * The view a standalone swagger server tags the page with, for a URL that names none.
 * Served at a short URL such as /router/status/, the page has no query to say which
 * view it is for.
 */
export function getDefaultView(doc: Document): string | null {
  return doc.querySelector<HTMLMetaElement>(defaultViewMeta)?.content || null;
}

/**
 * The router view to open: the one the URL names (an empty value is the router's
 * default), or else the page's default view. null opens the API navigator.
 */
export function routerViewFor(search: string, defaultView: string | null): string | null {
  return new URLSearchParams(search).get('router') ?? defaultView;
}
