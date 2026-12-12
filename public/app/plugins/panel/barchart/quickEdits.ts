import { type PanelQuickEdit, presetsQuickEdit, type SelectableValue, thresholdsQuickEdit } from '@grafana/data';
import { t } from '@grafana/i18n';
import { commonOptionsBuilder } from '@grafana/ui';

import { getOrientationOptions, getShowValueOptions } from './options';
import { defaultOptions, type FieldConfig, type Options } from './panelcfg.gen';

/** The bar chart options people change most, most changed first. */
export function getBarChartQuickEdits(): Array<PanelQuickEdit<Options, FieldConfig>> {
  return [
    presetsQuickEdit(),
    {
      id: 'values',
      title: t('barchart.quick-edits.values', 'Values'),
      icon: 'text-fields',
      optionIds: ['showValue', 'text.valueSize'],
      // In the full editor this sits under a Text size heading, which its name relies on.
      labels: { 'text.valueSize': t('barchart.quick-edits.values-size', 'Value size') },
      summary: ({ options }) => ({
        text: getLabel(getShowValueOptions(), options.showValue ?? defaultOptions.showValue),
      }),
    },
    thresholdsQuickEdit(['custom.thresholdsStyle']),
    {
      id: 'x-axis',
      title: t('barchart.quick-edits.x-axis', 'X axis'),
      icon: 'arrows-h',
      optionIds: ['xField', 'xTickLabelRotation', 'xTickLabelSpacing', 'xTickLabelMaxLength'],
    },
    {
      id: 'bars',
      title: t('barchart.quick-edits.bars', 'Bars'),
      icon: 'graph-bar',
      optionIds: ['orientation', 'stacking', 'barWidth', 'groupWidth'],
      summary: ({ options }) => ({
        text: getLabel(getOrientationOptions(), options.orientation ?? defaultOptions.orientation),
      }),
    },
    commonOptionsBuilder.legendQuickEdit(),
    {
      id: 'color',
      title: t('barchart.quick-edits.color', 'Color'),
      icon: 'circle',
      optionIds: ['color', 'custom.fillOpacity', 'custom.gradientMode'],
    },
  ];
}

function getLabel<T>(options: Array<SelectableValue<T>>, value: T): string {
  return options.find((option) => option.value === value)?.label ?? String(value);
}
