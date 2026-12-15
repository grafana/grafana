import * as z from 'zod/mini';

import { type DataSourceInstanceListItem } from '@grafana/data';
import { t } from '@grafana/i18n';

import { type Owners } from '../teamScope/owners';

import { hasSelection, type KubernetesScope } from './kubernetesData';
import { fetchLabelValues } from './promQuery';
import { DatasourceBoundFilterSchema, parseStoredFilter, scopeFor, TrimmedValues } from './solutionFilter';

const KubernetesFilterSchema = z.extend(DatasourceBoundFilterSchema, {
  cluster: z.string().check(z.trim()),
  namespaces: TrimmedValues,
  nodes: TrimmedValues,
});

export type KubernetesFilter = z.infer<typeof KubernetesFilterSchema>;

/** Stored JSON → filter. Null for a missing/malformed value or an empty selection: both read as nothing stored. */
export function parseKubernetesFilter(raw: string | undefined): KubernetesFilter | null {
  return parseStoredFilter(raw, KubernetesFilterSchema, (filter) => !hasSelection(filter));
}

/**
 * The scope the card applies, given the stored filter that applies on its datasource (null when
 * none does) and the namespaces the owners own. The card stays within owned namespaces: all of
 * them while no filter applies, and a stored filter narrowed to them. A namespace the filter names
 * outside them is dropped, and a filter left with none keeps them all. With no owned namespace
 * there is nothing to stay within: the filter applies as stored, and without one the card shows
 * the whole fleet.
 */
export function withinOwned(applied: KubernetesScope, owned: string[]): KubernetesScope;
export function withinOwned(applied: KubernetesScope | null, owned: string[]): KubernetesScope | null;
export function withinOwned(applied: KubernetesScope | null, owned: string[]): KubernetesScope | null {
  if (owned.length === 0) {
    return applied;
  }
  if (!applied) {
    return { cluster: '', namespaces: owned, nodes: [] };
  }
  const within = new Set(owned);
  const namespaces = applied.namespaces.filter((namespace) => within.has(namespace));
  return { ...applied, namespaces: namespaces.length > 0 ? namespaces : owned };
}

/**
 * The scope the card applies on a datasource: the stored filter where it was saved for that
 * datasource, kept within the namespaces `owners` own when the homepage is kept to them.
 */
export function kubernetesScope(
  raw: string,
  owners: Owners | null
): (ds: Pick<DataSourceInstanceListItem, 'uid'>) => Promise<KubernetesScope | null> {
  const filter = parseKubernetesFilter(raw);
  return async (ds) => withinOwned(scopeFor(filter, ds), owners ? await owners.namespaces() : []);
}

/**
 * Human summary of a scope the card applies, for tooltips: non-empty parts joined with ' · '.
 * Namespaces that are every one the owners own are counted, not listed.
 */
export function summarizeKubernetesScope(scope: KubernetesScope, owned: string[]): string {
  const parts: string[] = [];
  if (scope.cluster) {
    parts.push(
      t('home.solutions.kubernetes.filter.summary-cluster', 'Cluster: {{cluster}}', {
        cluster: scope.cluster,
        interpolation: { escapeValue: false },
      })
    );
  }
  if (scope.namespaces.length > 0) {
    const within = new Set(owned);
    const everyOwned =
      scope.namespaces.length === owned.length && scope.namespaces.every((namespace) => within.has(namespace));
    parts.push(
      everyOwned
        ? t('home.solutions.kubernetes.filter.summary-owned-namespaces', '', {
            count: owned.length,
            defaultValue_one: "your teams' namespace",
            defaultValue_other: "your teams' {{count}} namespaces",
          })
        : t('home.solutions.kubernetes.filter.summary-namespaces', 'Namespaces: {{namespaces}}', {
            namespaces: scope.namespaces.join(', '),
            interpolation: { escapeValue: false },
          })
    );
  }
  if (scope.nodes.length > 0) {
    parts.push(
      t('home.solutions.kubernetes.filter.summary-nodes', 'Nodes: {{nodes}}', {
        nodes: scope.nodes.join(', '),
        interpolation: { escapeValue: false },
      })
    );
  }
  return parts.join(' · ');
}

export type KubernetesScopeLabel = 'cluster' | 'namespace' | 'node';

// Same kube-state-metrics series the card counts; namespaces mirror the datasource probe.
const VALUE_SOURCE_METRIC: Record<KubernetesScopeLabel, string> = {
  cluster: 'kube_node_info',
  namespace: 'kube_namespace_status_phase',
  node: 'kube_node_info',
};

/** Distinct `key` values in `uid` over the last 24h, optionally narrowed to `cluster` ('' = all). */
export function fetchKubernetesLabelValues(uid: string, key: KubernetesScopeLabel, cluster: string): Promise<string[]> {
  return fetchLabelValues(
    uid,
    key,
    VALUE_SOURCE_METRIC[key],
    cluster ? [{ key: 'cluster', operator: '=', value: cluster }] : []
  );
}
