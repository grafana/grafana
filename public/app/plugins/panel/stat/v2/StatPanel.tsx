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

import { StatCard } from './StatCard';
import { VizRepeater, type VizRepeaterRenderValueProps } from './VizRepeater/VizRepeater';
import { resolveComparison } from './comparison/comparison';
import { getSeriesLayout } from './layout/seriesLayout';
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
    const { series } = data;

    const renderValue = useCallback(
      ({ value, width, height, index, count, columns }: VizRepeaterRenderValueProps<FieldDisplay>): JSX.Element => {
        const renderCard = ({ openMenu, targetClassName }: DataLinksContextMenuApi) => (
          <StatCard
            value={value}
            options={options}
            timeRange={timeRange}
            timeZone={timeZone}
            replaceVariables={replaceVariables}
            width={width}
            height={height}
            index={index}
            count={count}
            columns={columns}
            onClick={openMenu}
            className={targetClassName}
          />
        );

        if (value.hasLinks && value.getLinks) {
          return <DataLinksContextMenu links={value.getLinks}>{renderCard}</DataLinksContextMenu>;
        }

        return renderCard({});
      },
      [options, timeRange, timeZone, replaceVariables]
    );

    const getLayout = useCallback(
      (count: number) => {
        const size = resolveSize(options.size);
        const { orientation, minWidth, minHeight, wrap } = getSeriesLayout(
          size,
          resolveLayout(size, options.layout),
          count
        );
        return { orientation, minVizWidth: minWidth, minVizHeight: minHeight, wrap };
      },
      [options.size, options.layout]
    );

    const getValues = useCallback((): FieldDisplay[] => {
      let globalRange: NumericRange | undefined = undefined;

      for (let frame of series) {
        for (let field of frame.fields) {
          let { config } = field;
          // mostly copied from fieldOverrides, since they are skipped during streaming
          // Set the Min/Max value automatically
          if (field.type === FieldType.number) {
            if (field.state?.range) {
              continue;
            }
            if (!globalRange && (!isNumber(config.min) || !isNumber(config.max))) {
              globalRange = findNumericFieldMinMax(series);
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
        data: series,
        sparkline: options.graphMode !== BigValueGraphMode.None,
        percentChange: resolveComparison(options, resolveSize(options.size)).form !== 'off',
        timeZone,
      });
    }, [series, fieldConfig, theme, options, replaceVariables, timeZone]);

    return (
      <VizRepeater
        getValues={getValues}
        renderValue={renderValue}
        width={width}
        height={height}
        source={series}
        itemSpacing={0}
        renderCounter={renderCounter}
        getLayout={getLayout}
        orientation={VizOrientation.Vertical}
      />
    );
  }
);
StatPanel.displayName = 'StatPanel';
