import { type PanelQuickEdit, presetsQuickEdit, thresholdsQuickEdit, VizOrientation } from '@grafana/data';
import { t } from '@grafana/i18n';
import { VisibilityMode } from '@grafana/schema';
import { commonOptionsBuilder } from '@grafana/ui';

import { type FieldConfig, type Options } from './panelcfg.gen';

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
      summary: ({ options }) => ({ text: getShowValueLabel(options.showValue) }),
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
      summary: ({ options }) => ({ text: getOrientationLabel(options.orientation) }),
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

function getShowValueLabel(mode: VisibilityMode | undefined): string {
  switch (mode) {
    case VisibilityMode.Always:
      return t('barchart.config.show-values-options.label-always', 'Always');
    case VisibilityMode.Never:
      return t('barchart.config.show-values-options.label-never', 'Never');
    default:
      return t('barchart.config.show-values-options.label-auto', 'Auto');
  }
}

function getOrientationLabel(orientation: VizOrientation | undefined): string {
  switch (orientation) {
    case VizOrientation.Horizontal:
      return t('barchart.config.orientation-options.label-horizontal', 'Horizontal');
    case VizOrientation.Vertical:
      return t('barchart.config.orientation-options.label-line-vertical', 'Vertical');
    default:
      return t('barchart.config.orientation-options.label-auto', 'Auto');
  }
}
