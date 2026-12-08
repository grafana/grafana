import { DOCS_INDEX_SLUG, encodeDocSlug } from '@grafana/plugin-docs-parser';

import { PluginTabIds } from '../../types';

export function buildDocsUrl(pathname: string, slug?: string, suffix = ''): string {
  const doc = slug && slug !== DOCS_INDEX_SLUG ? `&doc=${encodeDocSlug(slug)}` : '';
  const normalizedSuffix = suffix.startsWith('?') ? `&${suffix.slice(1)}` : suffix;

  return `${pathname}?page=${PluginTabIds.DOCUMENTATION}${doc}${normalizedSuffix}`;
}

// root-relative paths in docs are written for grafana.com, and must not hit the viewer's own Grafana
export function resolveRootRelativeUrl(url: string): string {
  return url.startsWith('/') && !url.startsWith('//') ? `https://grafana.com${url}` : url;
}

export function getGrafanaComDocsUrl(pluginId: string): string {
  return `https://grafana.com/grafana/plugins/${encodeURIComponent(pluginId)}/docs/`;
}
