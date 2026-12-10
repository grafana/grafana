import { type FieldDisplay, type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { PercentChangeColorMode } from '@grafana/schema';

export function getComparisonLabels() {
  return {
    up: t('stat.comparison.tooltip-up', 'Up'),
    down: t('stat.comparison.tooltip-down', 'Down'),
    flat: t('stat.comparison.tooltip-flat', 'No change'),
    basis: (duration: string) => t('stat.comparison.basis', 'over {{duration}}', { duration }),
    start: (value: string) => t('stat.comparison.start', 'Starting value: {{value}}', { value }),
  };
}

export function getComparisonColor(
  percentChange: number,
  mode: PercentChangeColorMode | undefined,
  value: FieldDisplay,
  theme: GrafanaTheme2
): string {
  if (mode === PercentChangeColorMode.SameAsValue) {
    return value.display.color ? theme.visualization.getColorByName(value.display.color) : theme.colors.text.primary;
  }

  const improved = percentChange * (mode === PercentChangeColorMode.Inverted ? -1 : 1) > 0;
  return theme.visualization.getColorByName(improved ? 'green' : 'red');
}
