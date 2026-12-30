import { type SelectableValue } from '@grafana/data';
import { t } from '@grafana/i18n';

import { type Options } from './panelcfg.gen';

export function getShapeOptions(): Array<SelectableValue<Options['shape']>> {
  return [
    { value: 'circle', label: t('gauge.config.shape-circle', 'Circle'), icon: 'circle' },
    { value: 'gauge', label: t('gauge.config.shape-gauge', 'Arc'), icon: 'tachometer-empty' },
  ];
}
