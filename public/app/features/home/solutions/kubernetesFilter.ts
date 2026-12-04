import * as z from 'zod/mini';

import { type DataSourceInstanceListItem } from '@grafana/data';
import { t } from '@grafana/i18n';

import { knowledgeGraphScopeEnabled, ownedNamespaces } from '../ownedScope';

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
 * The scope the card applies on a datasource. With the Knowledge Graph scope on, the card stays
 * within the namespaces `team` owns (the signed-in user's teams for ''): all of them while no
 * filter applies, and a stored filter narrowed to them. A namespace the filter names outside
 * them is dropped, and a filter left with none keeps them all. With the scope off there is
 * nothing to stay within: a stored filter applies on the datasource it was saved for, and the
 * card shows the whole fleet otherwise.
 */
export function kubernetesScope(
  raw: string,
  team = ''
): (ds: Pick<DataSourceInstanceListItem, 'uid'>) => Promise<KubernetesScope | null> {
  const filter = parseKubernetesFilter(raw);
  return async (ds) => {
    const applied = scopeFor(filter, ds);
    const owned = await ownedNamespaces(team);
    if (owned.length === 0) {
      return applied;
    }
    if (!applied) {
      return { cluster: '', namespaces: owned, nodes: [] };
    }
    const within = new Set(owned);
    const namespaces = applied.namespaces.filter((namespace) => within.has(namespace));
    return { ...applied, namespaces: namespaces.length > 0 ? namespaces : owned };
  };
}

/**
 * Whether the card shows at all. With the Knowledge Graph scope on, only to owners of a
 * namespace: the homepage then shows nothing that no team of the viewer owns.
 */
export function kubernetesShown(team = ''): () => Promise<boolean> {
  return async () => !knowledgeGraphScopeEnabled() || (await ownedNamespaces(team)).length > 0;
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
