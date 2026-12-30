import { isNumber } from 'lodash';
import { memo, useCallback, type JSX } from 'react';

import {
  type DisplayValueAlignmentFactors,
  type FieldDisplay,
  FieldType,
  formattedValueToString,
  getDisplayValueAlignmentFactors,
  getFieldDisplayValues,
  type NumericRange,
  type PanelProps,
  VizOrientation,
} from '@grafana/data';
import { findNumericFieldMinMax } from '@grafana/data/internal';
import { BigValueGraphMode } from '@grafana/schema';
import { DataLinksContextMenu, useTheme2 } from '@grafana/ui';
import { type DataLinksContextMenuApi } from '@grafana/ui/internal';

import { VizRepeater, type VizRepeaterRenderValueProps } from './VizRepeater/VizRepeater';
import { StatChart } from './chart/StatChart';
import { DEFAULT_FIXED_COLOR, resolveColorStyle } from './color/colorStyle';
import { getStatColors } from './color/statColors';
import { ComparisonBadge } from './comparison/ComparisonBadge';
import { getComparisonContent, resolveComparison } from './comparison/comparison';
import { getComparisonColor, getComparisonLabels } from './comparison/comparisonLabels';
import { getComparisonInput } from './comparison/getComparisonInput';
import { isColorOnly, isNameOnly, resolveLabel } from './label';
import { StatColorCell } from './layout/StatColorCell';
import { type ChartBox, StatLayout } from './layout/StatLayout';
import { getNameAlignmentFactors, getNameRowHeight, isBadgeInHeader } from './layout/nameLayout';
import { COLOR_CELL_GAP, getColorCellOrientation, getSeriesLayout } from './layout/seriesLayout';
import { resolveLayout, resolveSize } from './layout/typeSpec';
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
    const colorOnly = isColorOnly(options);
    const nameOnly = isNameOnly(options);

    const renderComponent = useCallback(
      (
        valueProps: VizRepeaterRenderValueProps<FieldDisplay, DisplayValueAlignmentFactors>,
        menuProps: DataLinksContextMenuApi
      ): JSX.Element => {
        const { value, width, height, index, count, columns, alignmentFactors } = valueProps;
        const { openMenu, targetClassName } = menuProps;
        const isColorCell = colorOnly && value.display.title !== undefined;
        const size = isColorCell ? 'small' : resolveSize(options.size);
        const widestName =
          nameOnly && value.display.title ? resolveLabel(options, alignmentFactors.title, replaceVariables) : undefined;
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

        const change = input && getComparisonContent(input, comparison.value, getComparisonLabels());
        const badge = change && (
          <ComparisonBadge
            content={change}
            color={comparisonColor}
            appearance={colors.filled ? colors.badge : undefined}
            size={size}
            showBasis={comparison.form === 'full'}
            inline={isBadgeInHeader(size, Boolean(widestName))}
          />
        );
        const renderChart =
          sparkline &&
          ((box: ChartBox) => (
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
          ));

        if (isColorCell) {
          const lines = [value.display.title, formattedValueToString(value.display), ...(change?.tooltipLines ?? [])];

          return (
            <StatColorCell
              title={lines.filter(Boolean).join('\n')}
              background={colors.background}
              width={width}
              height={height}
              onClick={openMenu}
              className={targetClassName}
              badge={badge}
              badgeText={change?.badgeText}
              renderChart={renderChart}
            />
          );
        }

        const series = getSeriesLayout(size, resolveLayout(size, options.layout), count);

        return (
          <StatLayout
            value={{ ...value.display, title: resolveLabel(options, value.display.title, replaceVariables) }}
            widestName={widestName}
            size={size}
            format={series.format}
            chartPlacement={series.chartPlacement}
            divider={{ left: index % columns > 0, top: index >= columns }}
            width={width}
            height={height}
            colors={colors}
            onClick={openMenu}
            className={targetClassName}
            renderChart={renderChart}
            comparison={badge}
          />
        );
      },
      [options, colorOnly, nameOnly, theme, timeZone, timeRange, replaceVariables]
    );

    const renderValue = useCallback(
      (valueProps: VizRepeaterRenderValueProps<FieldDisplay, DisplayValueAlignmentFactors>): JSX.Element => {
        const { value } = valueProps;
        const { getLinks, hasLinks } = value;

        if (hasLinks && getLinks) {
          return (
            <DataLinksContextMenu links={getLinks}>
              {(api) => {
                return renderComponent(valueProps, api);
              }}
            </DataLinksContextMenu>
          );
        }

        return renderComponent(valueProps, {});
      },
      [renderComponent]
    );

    const getLayout = useCallback(
      (count: number) => {
        if (colorOnly) {
          return { orientation: getColorCellOrientation(options.orientation, count, width, height) };
        }
        const size = resolveSize(options.size);
        const { orientation, minWidth, minHeight, wrap } = getSeriesLayout(
          size,
          resolveLayout(size, options.layout),
          count
        );
        const hasHistory = !options.reduceOptions.values && data.series.some(({ length }) => length > 1);
        const hasChart = hasHistory && options.graphMode !== BigValueGraphMode.None;
        const hasComparison = hasHistory && resolveComparison(options, size).form !== 'off';
        const compact = nameOnly && (size === 'small' || !hasChart);
        return {
          orientation,
          minVizWidth: minWidth,
          minVizHeight: compact ? getNameRowHeight(size, hasComparison) : minHeight,
          wrap,
        };
      },
      [colorOnly, nameOnly, options, data.series, width, height]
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
        getAlignmentFactors={nameOnly ? getNameAlignmentFactors : getDisplayValueAlignmentFactors}
        renderValue={renderValue}
        width={width}
        height={height}
        source={data}
        itemSpacing={colorOnly ? COLOR_CELL_GAP : 0}
        autoGrid
        renderCounter={renderCounter}
        getLayout={getLayout}
        orientation={VizOrientation.Vertical}
      />
    );
  }
);
StatPanel.displayName = 'StatPanel';
