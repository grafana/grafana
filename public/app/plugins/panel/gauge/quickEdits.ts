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

/** The gauge options people change most, most changed first. */
export function getGaugeQuickEdits(): Array<PanelQuickEdit<Options>> {
  return [
    thresholdsQuickEdit(['showThresholdMarkers', 'showThresholdLabels']),
    presetsQuickEdit(),
    rangeQuickEdit(),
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
    unitQuickEdit(),
    calculationQuickEdit(),
  ];
}
