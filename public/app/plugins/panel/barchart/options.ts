import { type SelectableValue, VizOrientation } from '@grafana/data';
import { t } from '@grafana/i18n';
import { VisibilityMode } from '@grafana/schema';

export function getOrientationOptions(): Array<SelectableValue<VizOrientation>> {
  return [
    { value: VizOrientation.Auto, label: t('barchart.config.orientation-options.label-auto', 'Auto') },
    {
      value: VizOrientation.Horizontal,
      label: t('barchart.config.orientation-options.label-horizontal', 'Horizontal'),
    },
    { value: VizOrientation.Vertical, label: t('barchart.config.orientation-options.label-line-vertical', 'Vertical') },
  ];
}

export function getShowValueOptions(): Array<SelectableValue<VisibilityMode>> {
  return [
    { value: VisibilityMode.Auto, label: t('barchart.config.show-values-options.label-auto', 'Auto') },
    { value: VisibilityMode.Always, label: t('barchart.config.show-values-options.label-always', 'Always') },
    { value: VisibilityMode.Never, label: t('barchart.config.show-values-options.label-never', 'Never') },
  ];
}
