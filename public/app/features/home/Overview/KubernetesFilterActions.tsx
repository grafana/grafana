import { useMemo } from 'react';
import { Controller, type UseFormReturn } from 'react-hook-form';
import { useAsync } from 'react-use';

import { type DataSourceInstanceListItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Combobox, Field, MultiCombobox } from '@grafana/ui';

import { hasSelection, type KubernetesScope } from '../solutions/kubernetesData';
import {
  fetchKubernetesLabelValues,
  parseKubernetesFilter,
  summarizeKubernetesScope,
  withinOwned,
} from '../solutions/kubernetesFilter';
import { useTeamScope } from '../teamScope/teamScope';

import {
  type CardFilterActionsProps,
  SolutionFilterActions,
  type SolutionFilterSpec,
  toOptions,
} from './SolutionFilterActions';

const NO_SCOPE: KubernetesScope = { cluster: '', namespaces: [], nodes: [] };
// Stable, so the spec built from it is not rebuilt on every render.
const NO_NAMESPACES: string[] = [];

/** Names of the dimensions a scope sets, for analytics; the values are customer data and never leave the browser. */
function customizedDimensions(scope: KubernetesScope): string {
  const dimensions: string[] = [];
  if (scope.cluster !== '') {
    dimensions.push('cluster');
  }
  if (scope.namespaces.length > 0) {
    dimensions.push('namespaces');
  }
  if (scope.nodes.length > 0) {
    dimensions.push('nodes');
  }
  return dimensions.join(',');
}

// What the dialog needs of the card's filter. The card stays within the `owned` namespaces, as its
// queries do, so the gear summarizes what that leaves of a stored filter.
function kubernetesSpec(owned: string[]): SolutionFilterSpec<KubernetesScope> {
  return {
    solution: 'kubernetes',
    parse: parseKubernetesFilter,
    summarize: (filter) => summarizeKubernetesScope(withinOwned(filter, owned), owned),
    defaultValues: (filter) =>
      filter ? { cluster: filter.cluster, namespaces: filter.namespaces, nodes: filter.nodes } : NO_SCOPE,
    hasSelection,
    customized: customizedDimensions,
  };
}

export function KubernetesFilterActions({ datasource }: CardFilterActionsProps) {
  const teamScope = useTeamScope();
  const owners = teamScope.status === 'on' ? teamScope.owners : null;
  // The namespaces the owners own are the card's scope until a filter is stored, and what a stored
  // filter stays within.
  const { value: owned = NO_NAMESPACES } = useAsync(
    async () => (owners ? owners.namespaces() : NO_NAMESPACES),
    [owners]
  );
  const spec = useMemo(() => kubernetesSpec(owned), [owned]);
  const ownedScope = withinOwned(null, owned);
  return (
    <SolutionFilterActions
      spec={spec}
      datasource={datasource}
      openLabel={t('home.solutions.kubernetes.filter.open', 'Filter by cluster, namespace, or node')}
      title={t('home.solutions.kubernetes.filter.title', 'Filter Kubernetes Monitoring')}
      defaultScope={ownedScope && { scope: ownedScope, summary: summarizeKubernetesScope(ownedScope, owned) }}
    >
      {(form) => <KubernetesFilterFields datasource={datasource} form={form} within={ownedScope?.namespaces} />}
    </SolutionFilterActions>
  );
}

interface KubernetesFilterFieldsProps {
  datasource: DataSourceInstanceListItem;
  form: UseFormReturn<KubernetesScope>;
  /** The namespaces the card stays within, when it has an owned scope: the only ones to pick from. */
  within?: string[];
}

function KubernetesFilterFields({ datasource, form: { control, watch }, within }: KubernetesFilterFieldsProps) {
  const cluster = watch('cluster');
  const clusters = useAsync(() => fetchKubernetesLabelValues(datasource.uid, 'cluster', ''), [datasource.uid]);
  // Namespace and node lists follow the chosen cluster ('' = every cluster).
  const namespaces = useAsync(
    () => fetchKubernetesLabelValues(datasource.uid, 'namespace', cluster),
    [datasource.uid, cluster]
  );
  const nodes = useAsync(() => fetchKubernetesLabelValues(datasource.uid, 'node', cluster), [datasource.uid, cluster]);
  // A rejected lookup leaves the value undefined: an empty list, with custom entry still allowed.
  const clusterOptions = useMemo(() => toOptions(clusters.value), [clusters.value]);
  const namespaceOptions = useMemo(
    () => toOptions(within ? namespaces.value?.filter((namespace) => within.includes(namespace)) : namespaces.value),
    [namespaces.value, within]
  );
  const nodeOptions = useMemo(() => toOptions(nodes.value), [nodes.value]);

  return (
    <>
      {/* Each select is locked until its own values arrive; the namespace and node lists reload per cluster. */}
      <Field
        label={t('home.solutions.kubernetes.filter.cluster', 'Cluster')}
        htmlFor="kubernetes-filter-cluster"
        noMargin
      >
        <Controller
          control={control}
          name="cluster"
          render={({ field }) => (
            <Combobox<string>
              id="kubernetes-filter-cluster"
              options={clusterOptions}
              value={field.value || null}
              isClearable
              createCustomValue
              loading={clusters.loading}
              disabled={clusters.loading}
              placeholder={t('home.solutions.kubernetes.filter.all-clusters', 'All clusters')}
              onChange={(option) => field.onChange(option?.value ?? '')}
            />
          )}
        />
      </Field>
      <Field
        label={t('home.solutions.kubernetes.filter.namespaces', 'Namespaces')}
        htmlFor="kubernetes-filter-namespaces"
        noMargin
      >
        <Controller
          control={control}
          name="namespaces"
          render={({ field }) => (
            <MultiCombobox<string>
              id="kubernetes-filter-namespaces"
              options={namespaceOptions}
              value={field.value}
              isClearable
              createCustomValue={!within}
              loading={namespaces.loading}
              disabled={namespaces.loading}
              placeholder={t('home.solutions.kubernetes.filter.all-namespaces', 'All namespaces')}
              onChange={(options) => field.onChange(options.map((o) => o.value))}
            />
          )}
        />
      </Field>
      <Field label={t('home.solutions.kubernetes.filter.nodes', 'Nodes')} htmlFor="kubernetes-filter-nodes" noMargin>
        <Controller
          control={control}
          name="nodes"
          render={({ field }) => (
            <MultiCombobox<string>
              id="kubernetes-filter-nodes"
              options={nodeOptions}
              value={field.value}
              isClearable
              createCustomValue
              loading={nodes.loading}
              disabled={nodes.loading}
              placeholder={t('home.solutions.kubernetes.filter.all-nodes', 'All nodes')}
              onChange={(options) => field.onChange(options.map((o) => o.value))}
            />
          )}
        />
      </Field>
    </>
  );
}
