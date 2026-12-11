import { t } from '@grafana/i18n';

import { type StepMeta } from './stepPlan';

/** The name of a step: what it changes from the full label set. */
export function stepName(meta: StepMeta): string {
  switch (meta.kind) {
    case 'rename':
      return t('drilldown.steps.name-rename', 'Use {{field}} for {{label}}', {
        field: meta.field ?? '',
        label: meta.role ?? '',
        interpolation: { escapeValue: false },
      });
    case 'drop':
      return t('drilldown.steps.name-drop', 'Without {{keys}}', {
        keys: meta.dropped.map((filter) => filter.key).join(', '),
        interpolation: { escapeValue: false },
      });
    case 'identity':
      return t('drilldown.steps.name-identity', 'Service identity');
    case 'workload':
      return t('drilldown.steps.name-workload', 'Workload log stream');
    default:
      return t('drilldown.steps.name-full', 'Full label set');
  }
}
