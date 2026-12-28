import { memo, type MouseEventHandler, useMemo } from 'react';

import { type FieldDisplay, FieldType, type PanelProps } from '@grafana/data';
import { BigValueGraphMode } from '@grafana/schema';
import { useTheme2 } from '@grafana/ui';

import { StatChart } from './chart/StatChart';
import { DEFAULT_FIXED_COLOR, resolveColorStyle } from './color/colorStyle';
import { getStatColors } from './color/statColors';
import { ComparisonBadge } from './comparison/ComparisonBadge';
import { getComparisonContent, resolveComparison } from './comparison/comparison';
import { getComparisonColor, getComparisonLabels } from './comparison/comparisonLabels';
import { getComparisonInput } from './comparison/getComparisonInput';
import { resolveLabel } from './label';
import { StatLayout } from './layout/StatLayout';
import { getSeriesLayout } from './layout/seriesLayout';
import { resolveLayout, resolveSize } from './layout/typeSpec';
import { type StatV2Options } from './types';

type PanelInputs = Pick<
  PanelProps<StatV2Options>,
  'options' | 'timeRange' | 'timeZone' | 'replaceVariables' | 'width' | 'height'
>;

export interface StatCardProps extends PanelInputs {
  value: FieldDisplay;
  index: number;
  count: number;
  columns: number;
  onClick?: MouseEventHandler<HTMLElement>;
  className?: string;
}

export const StatCard = memo(
  ({
    value,
    options,
    timeRange,
    timeZone,
    replaceVariables,
    width,
    height,
    index,
    count,
    columns,
    onClick,
    className,
  }: StatCardProps) => {
    const theme = useTheme2();
    const size = resolveSize(options.size);
    const comparison = resolveComparison(options, size);
    const series = getSeriesLayout(size, resolveLayout(size, options.layout), count);

    const sparkline = useMemo(
      () => (value.sparkline?.y.type === FieldType.number ? { ...value.sparkline, timeRange } : undefined),
      [value.sparkline, timeRange]
    );

    const input = useMemo(
      () => (comparison.form === 'off' ? undefined : getComparisonInput(value, theme, timeZone, timeRange)),
      [comparison.form, value, theme, timeZone, timeRange]
    );
    const content = useMemo(
      () => input && getComparisonContent(input, comparison.value, getComparisonLabels()),
      [input, comparison.value]
    );

    const style = resolveColorStyle(options);
    const mappedColor = value.display.color ?? theme.colors.text.primary;
    const fixedColor = theme.visualization.getColorByName(options.fixedColor ?? DEFAULT_FIXED_COLOR);
    const comparisonColor = input
      ? getComparisonColor(
          input.absoluteChange ?? input.percentChange ?? 0,
          options.percentChangeColorMode,
          value,
          theme
        )
      : theme.colors.text.primary;
    const colors = useMemo(
      () => getStatColors(theme, { style, mappedColor, comparisonColor, fixedColor }),
      [theme, style, mappedColor, comparisonColor, fixedColor]
    );

    return (
      <StatLayout
        value={{ ...value.display, title: resolveLabel(options, value.display.title, replaceVariables) }}
        size={size}
        format={series.format}
        chartPlacement={series.chartPlacement}
        divider={{ left: index % columns > 0, top: index >= columns }}
        width={width}
        height={height}
        colors={colors}
        onClick={onClick}
        className={className}
        renderChart={
          sparkline &&
          ((box) => (
            <StatChart
              sparkline={sparkline}
              width={box.width}
              height={box.height}
              color={colors.chart.line}
              areaColor={colors.chart.area}
              areaOpacity={colors.chart.areaOpacity}
              showArea={options.graphMode === BigValueGraphMode.Area}
              showAxes={size === 'large'}
              bleed={box.placement === 'backdrop' || box.placement === 'below-bleed'}
              timeZone={timeZone}
            />
          ))
        }
        comparison={
          content && (
            <ComparisonBadge
              content={content}
              color={comparisonColor}
              appearance={colors.filled ? colors.badge : undefined}
              size={size}
              showBasis={comparison.form === 'full'}
              inline={size !== 'large'}
            />
          )
        }
      />
    );
  }
);
StatCard.displayName = 'StatCard';
