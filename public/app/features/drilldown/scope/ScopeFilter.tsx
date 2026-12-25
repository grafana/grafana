import { t } from '@grafana/i18n';
import { Combobox, Stack } from '@grafana/ui';

import { type ScopeChoice, scopeOptions } from './scope';

export interface ScopeFilterProps {
  /** Every service the Knowledge Graph returned, which the pickers take their values from. */
  entities: ReadonlyArray<{ env?: string; namespace?: string }>;
  scope: ScopeChoice;
  onChange: (scope: ScopeChoice) => void;
}

const toOptions = (values: string[]) => values.map((value) => ({ label: value, value }));

/** Cluster and namespace pickers. A namespace the chosen cluster does not have is dropped when the cluster changes. */
export function ScopeFilter({ entities, scope, onChange }: ScopeFilterProps) {
  const { clusters, namespaces } = scopeOptions(entities, scope);

  return (
    <Stack direction="row" alignItems="center" gap={1}>
      <Combobox
        isClearable
        width={24}
        aria-label={t('drilldown.scope.cluster', 'Cluster')}
        placeholder={t('drilldown.scope.cluster-placeholder', 'Any cluster')}
        options={toOptions(clusters)}
        value={scope.cluster ?? null}
        onChange={(option) => {
          const cluster = option?.value;
          const keep = scopeOptions(entities, { cluster }).namespaces;
          onChange({
            cluster,
            namespace: scope.namespace !== undefined && keep.includes(scope.namespace) ? scope.namespace : undefined,
          });
        }}
      />
      <Combobox
        isClearable
        width={24}
        aria-label={t('drilldown.scope.namespace', 'Namespace')}
        placeholder={t('drilldown.scope.namespace-placeholder', 'Any namespace')}
        options={toOptions(namespaces)}
        value={scope.namespace ?? null}
        onChange={(option) => onChange({ ...scope, namespace: option?.value })}
      />
    </Stack>
  );
}
