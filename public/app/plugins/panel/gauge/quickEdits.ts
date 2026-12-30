import {
  presetsQuickEdit,
  type PanelQuickEdit,
  rangeQuickEdit,
  thresholdsQuickEdit,
  unitQuickEdit,
} from '@grafana/data';
import { t } from '@grafana/i18n';

import { calculationQuickEdit } from '../stat/common';

import { getShapeOptions } from './options';
import { defaultOptions, type Options } from './panelcfg.gen';

/** The gauge options people change most, in the order the built-in panels share; see `setQuickEdits`. */
export function getGaugeQuickEdits(): Array<PanelQuickEdit<Options>> {
  return [
    presetsQuickEdit(),
    thresholdsQuickEdit(['showThresholdMarkers', 'showThresholdLabels']),
    unitQuickEdit(),
    rangeQuickEdit(),
    calculationQuickEdit(),
    {
      id: 'gauge',
      title: t('gauge.quick-edits.gauge', 'Gauge'),
      icon: 'tachometer-fast',
      optionIds: ['shape', 'barWidthFactor', 'sparkline', 'gauge-effects'],
      // The full editor calls the shape Style, which the presets quick edit is already called.
      labels: { shape: t('gauge.quick-edits.gauge-shape', 'Shape') },
      summary: ({ options }) => {
        const shape = options.shape ?? defaultOptions.shape;
        return { text: getShapeOptions().find((option) => option.value === shape)?.label ?? shape };
      },
    },
  ];
}
