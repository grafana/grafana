import { type SelectableValue } from '@grafana/data';
import { t } from '@grafana/i18n';
import { BarGaugeDisplayMode, BigValueTextMode } from '@grafana/schema';

export function getDisplayModeOptions(): Array<SelectableValue<BarGaugeDisplayMode>> {
  return [
    { value: BarGaugeDisplayMode.Gradient, label: t('bargauge.display-mode-options.label-gradient', 'Gradient') },
    { value: BarGaugeDisplayMode.Lcd, label: t('bargauge.display-mode-options.label-retro', 'Retro LCD') },
    { value: BarGaugeDisplayMode.Basic, label: t('bargauge.display-mode-options.label-basic', 'Basic') },
  ];
}

export function getTextModeOptions(): Array<SelectableValue<BigValueTextMode>> {
  return [
    { value: BigValueTextMode.Auto, label: t('bargauge.text-mode-options.label-auto', 'Auto') },
    {
      value: BigValueTextMode.ValueAndName,
      label: t('bargauge.text-mode-options.label-value-and-name', 'Value and name'),
    },
    { value: BigValueTextMode.Value, label: t('bargauge.text-mode-options.label-value', 'Value') },
    { value: BigValueTextMode.Name, label: t('bargauge.text-mode-options.label-name', 'Name') },
    { value: BigValueTextMode.None, label: t('bargauge.text-mode-options.label-none', 'None') },
  ];
}
