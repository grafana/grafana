import { DOCS_INDEX_SLUG, encodeDocSlug } from '@grafana/plugin-docs-parser';

import { PluginTabIds } from '../../types';

export function buildDocsUrl(pathname: string, slug?: string, suffix = ''): string {
  const doc = slug && slug !== DOCS_INDEX_SLUG ? `&doc=${encodeDocSlug(slug)}` : '';
  const normalizedSuffix = suffix.startsWith('?') ? `&${suffix.slice(1)}` : suffix;

  return `${pathname}?page=${PluginTabIds.DOCUMENTATION}${doc}${normalizedSuffix}`;
}

export function getGrafanaComDocsUrl(pluginId: string): string {
  return `https://grafana.com/grafana/plugins/${encodeURIComponent(pluginId)}/docs/`;
}
