import * as z from 'zod/mini';

import { type DataSourceInstanceListItem } from '@grafana/data';
import { t } from '@grafana/i18n';

import { ownedNamespaces, ownsNoNamespace } from '../ownedScope';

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
 * The namespaces the owners own, as the card's scope while no filter is stored; null when the
 * Knowledge Graph reports none. The owners are `team`, the team the homepage is viewed as, or
 * for '' the signed-in user's teams.
 */
export async function ownedKubernetesScope(team = ''): Promise<KubernetesScope | null> {
  const namespaces = await ownedNamespaces(team);
  return namespaces.length > 0 ? { cluster: '', namespaces, nodes: [] } : null;
}

/**
 * The scope the card applies on a datasource: a stored filter on the datasource it was saved for,
 * and the namespaces `team` owns while none is stored (the signed-in user's teams for ''). Clearing
 * a filter stores nothing, so the card goes back to those namespaces: the homepage never widens
 * past what a team owns, and the whole fleet is a visit to the Kubernetes app.
 */
export function kubernetesScope(
  raw: string,
  team = ''
): (ds: Pick<DataSourceInstanceListItem, 'uid'>) => Promise<KubernetesScope | null> {
  const filter = parseKubernetesFilter(raw);
  return filter ? async (ds) => scopeFor(filter, ds) : () => ownedKubernetesScope(team);
}

/**
 * Whether the card falls outside what the owners own: no filter is stored for it, and the
 * Knowledge Graph says `team` (the signed-in user's teams for '') owns no namespace. A stored
 * filter is the user's own pick of what the card shows, so it stays theirs.
 */
export function kubernetesOutsideOwnScope(raw: string, team = ''): () => Promise<boolean> {
  return parseKubernetesFilter(raw) ? async () => false : () => ownsNoNamespace(team);
}

/** Human summary for tooltips: non-empty parts joined with ' · '. */
export function summarizeKubernetesFilter(filter: KubernetesFilter): string {
  const parts: string[] = [];
  if (filter.cluster) {
    parts.push(
      t('home.solutions.kubernetes.filter.summary-cluster', 'Cluster: {{cluster}}', {
        cluster: filter.cluster,
        interpolation: { escapeValue: false },
      })
    );
  }
  if (filter.namespaces.length > 0) {
    parts.push(
      t('home.solutions.kubernetes.filter.summary-namespaces', 'Namespaces: {{namespaces}}', {
        namespaces: filter.namespaces.join(', '),
        interpolation: { escapeValue: false },
      })
    );
  }
  if (filter.nodes.length > 0) {
    parts.push(
      t('home.solutions.kubernetes.filter.summary-nodes', 'Nodes: {{nodes}}', {
        nodes: filter.nodes.join(', '),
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
