import { isNumber } from 'lodash';
import { memo, useCallback, type JSX } from 'react';

import {
  type FieldDisplay,
  FieldType,
  getFieldDisplayValues,
  type NumericRange,
  type PanelProps,
  VizOrientation,
} from '@grafana/data';
import { findNumericFieldMinMax } from '@grafana/data/internal';
import { BigValueGraphMode } from '@grafana/schema';
import { DataLinksContextMenu, useTheme2 } from '@grafana/ui';
import { type DataLinksContextMenuApi } from '@grafana/ui/internal';

import { SeriesName } from './SeriesName';
import { VizRepeater, type VizRepeaterRenderValueProps } from './VizRepeater/VizRepeater';
import { StatChart } from './chart/StatChart';
import { DEFAULT_FIXED_COLOR, resolveColorStyle } from './color/colorStyle';
import { getStatColors } from './color/statColors';
import { ComparisonBadge } from './comparison/ComparisonBadge';
import { getComparisonContent, resolveComparison } from './comparison/comparison';
import { getComparisonColor, getComparisonLabels } from './comparison/comparisonLabels';
import { getComparisonInput } from './comparison/getComparisonInput';
import { resolveLabel, resolveShowLabel } from './label';
import { StatLayout } from './layout/StatLayout';
import { getSeriesLayout } from './layout/seriesLayout';
import { resolveLayout, resolveSize } from './layout/typeSpec';
import { useMeasureText } from './layout/useMeasureText';
import { type CompactType, fitValueGrid, fitValueType } from './layout/valueFit';
import { type StatV2Options } from './types';

export const StatPanel = memo(
  ({
    timeRange,
    options,
    fieldConfig,
    data,
    replaceVariables,
    timeZone,
    height,
    width,
    renderCounter,
  }: PanelProps<StatV2Options>) => {
    const theme = useTheme2();

    const renderComponent = useCallback(
      (
        valueProps: VizRepeaterRenderValueProps<FieldDisplay, CompactType | undefined>,
        menuProps: DataLinksContextMenuApi,
        seriesName: string | undefined,
        linked: boolean
      ): JSX.Element => {
        const { value, width, height, index, count, columns, alignmentFactors } = valueProps;
        const { openMenu, targetClassName } = menuProps;
        const size = resolveSize(options.size);
        const comparison = resolveComparison(options, size);
        const sparkline = value.sparkline?.y.type === FieldType.number ? { ...value.sparkline, timeRange } : undefined;
        const input = comparison.form === 'off' ? undefined : getComparisonInput(value, theme, timeZone, timeRange);
        const comparisonColor = input
          ? getComparisonColor(
              input.absoluteChange ?? input.percentChange ?? 0,
              options.percentChangeColorMode,
              value,
              theme
            )
          : theme.colors.text.primary;
        const colors = getStatColors(theme, {
          style: resolveColorStyle(options),
          mappedColor: value.display.color ?? theme.colors.text.primary,
          comparisonColor,
          fixedColor: theme.visualization.getColorByName(options.fixedColor ?? DEFAULT_FIXED_COLOR),
        });

        const series = getSeriesLayout(size, resolveLayout(size, options.layout), count);

        return (
          <StatLayout
            value={{ ...value.display, title: resolveLabel(options, value.display.title, replaceVariables) }}
            size={size}
            format={series.format}
            chartPlacement={series.chartPlacement}
            divider={{ left: index % columns > 0, top: index >= columns }}
            width={width}
            height={height}
            compact={alignmentFactors}
            seriesName={seriesName}
            linked={linked}
            colors={colors}
            onClick={openMenu}
            className={targetClassName}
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
              input && (
                <ComparisonBadge
                  content={getComparisonContent(input, comparison.value, getComparisonLabels())}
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
      },
      [options, theme, timeZone, timeRange, replaceVariables]
    );

    const renderValue = useCallback(
      (valueProps: VizRepeaterRenderValueProps<FieldDisplay, CompactType | undefined>): JSX.Element => {
        const { display, hasLinks, getLinks } = valueProps.value;
        const seriesName = resolveLabel(options, display.title, replaceVariables) ?? display.title;
        const links = hasLinks && getLinks ? getLinks() : [];

        return (
          <SeriesName name={seriesName}>
            {links.length > 0 ? (
              <DataLinksContextMenu links={() => links}>
                {(api) => renderComponent(valueProps, api, seriesName, true)}
              </DataLinksContextMenu>
            ) : (
              renderComponent(valueProps, {}, seriesName, false)
            )}
          </SeriesName>
        );
      },
      [renderComponent, options, replaceVariables]
    );

    const showLabel = resolveShowLabel(options);
    const measureText = useMeasureText();

    const getLayout = useCallback(
      (values: FieldDisplay[]) => {
        const size = resolveSize(options.size);
        const { orientation, minWidth, minHeight, wrap } = getSeriesLayout(
          size,
          resolveLayout(size, options.layout),
          values.length
        );
        if (size === 'small' && !showLabel && minWidth) {
          const cell = fitValueGrid(values, size, width, height, minWidth, measureText);
          return { orientation, minVizWidth: cell.minWidth, minVizHeight: cell.minHeight, wrap };
        }
        return { orientation, minVizWidth: minWidth, minVizHeight: minHeight, wrap };
      },
      [options.size, options.layout, showLabel, width, height, measureText]
    );

    const getCompactType = useCallback(
      (values: FieldDisplay[], cellWidth: number, cellHeight: number) =>
        showLabel
          ? undefined
          : fitValueType(theme, values, resolveSize(options.size), cellWidth, cellHeight, measureText),
      [theme, options.size, showLabel, measureText]
    );

    const getValues = useCallback((): FieldDisplay[] => {
      let globalRange: NumericRange | undefined = undefined;

      for (let frame of data.series) {
        for (let field of frame.fields) {
          let { config } = field;
          // mostly copied from fieldOverrides, since they are skipped during streaming
          // Set the Min/Max value automatically
          if (field.type === FieldType.number) {
            if (field.state?.range) {
              continue;
            }
            if (!globalRange && (!isNumber(config.min) || !isNumber(config.max))) {
              globalRange = findNumericFieldMinMax(data.series);
            }
            const min = config.min ?? globalRange!.min;
            const max = config.max ?? globalRange!.max;
            field.state = field.state ?? {};
            field.state.range = { min, max, delta: max! - min! };
          }
        }
      }

      return getFieldDisplayValues({
        fieldConfig,
        reduceOptions: options.reduceOptions,
        replaceVariables,
        theme,
        data: data.series,
        sparkline: options.graphMode !== BigValueGraphMode.None,
        percentChange: resolveComparison(options, resolveSize(options.size)).form !== 'off',
        timeZone,
      });
    }, [data, fieldConfig, theme, options, replaceVariables, timeZone]);

    return (
      <VizRepeater
        getValues={getValues}
        getAlignmentFactors={getCompactType}
        renderValue={renderValue}
        width={width}
        height={height}
        source={data}
        itemSpacing={0}
        renderCounter={renderCounter}
        getLayout={getLayout}
        orientation={VizOrientation.Vertical}
      />
    );
  }
);
StatPanel.displayName = 'StatPanel';
