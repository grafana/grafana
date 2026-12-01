import { type FieldDisplay, type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { type PercentChangeColorMode } from '@grafana/schema';

import { getPercentChangeColor } from '../BigValue/BigValueLayout';

export function getComparisonLabels() {
  return {
    up: t('stat.comparison.tooltip-up', 'Up'),
    down: t('stat.comparison.tooltip-down', 'Down'),
    flat: t('stat.comparison.tooltip-flat', 'No change'),
    basis: (duration: string) => t('stat.comparison.basis', 'vs previous {{duration}}', { duration }),
  };
}

export function getComparisonColor(
  percentChange: number,
  mode: PercentChangeColorMode | undefined,
  value: FieldDisplay,
  theme: GrafanaTheme2
): string {
  const valueColor = value.display.color ? theme.visualization.getColorByName(value.display.color) : undefined;
  return (
    getPercentChangeColor(percentChange, mode, { color: valueColor }, theme.visualization) ?? theme.colors.text.primary
  );
}
