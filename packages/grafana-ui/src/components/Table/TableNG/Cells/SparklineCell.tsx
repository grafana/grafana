import { css } from '@emotion/css';
import { memoize } from 'micro-memoize';
import * as React from 'react';

import { type FieldConfig, getMinMaxAndDelta, type Field, FieldType, isDataFrameWithValue } from '@grafana/data';
import { t } from '@grafana/i18n';
import {
  BarAlignment,
  GraphDrawStyle,
  type GraphFieldConfig,
  GraphGradientMode,
  LineInterpolation,
  type TableSparklineCellOptions,
  TableCellDisplayMode,
  VisibilityMode,
} from '@grafana/schema';

import { measureText } from '../../../../utils/measureText';
import { FormattedValueDisplay } from '../../../FormattedValueDisplay/FormattedValueDisplay';
import { Sparkline } from '../../../Sparkline/Sparkline';
import { prepareSparklineValue } from '../../TableCellInspectorFormatters';
import { MaybeWrapWithLink } from '../components/MaybeWrapWithLink';
import { isTableCellStylesKeyEqual } from '../styles';
import { type SparklineCellProps, type TableCellStyles } from '../types';
import { getAlignmentFactor, getCellOptions, getSparklineRangeForScope } from '../utils';

const defaultSparklineCellConfig: TableSparklineCellOptions = {
  type: TableCellDisplayMode.Sparkline,
  drawStyle: GraphDrawStyle.Line,
  lineInterpolation: LineInterpolation.Smooth,
  lineWidth: 1,
  fillOpacity: 17,
  gradientMode: GraphGradientMode.Hue,
  pointSize: 2,
  barAlignment: BarAlignment.Center,
  showPoints: VisibilityMode.Never,
  hideValue: false,
};

export const SparklineCell = (props: SparklineCellProps) => {
  const { field, frame, value, theme, timeRange, rowIdx, width, onTimeRangeSelected } = props;
  const sparkline = prepareSparklineValue(value, field);

  if (!sparkline) {
    return (
      <MaybeWrapWithLink field={field} rowIdx={rowIdx}>
        {field.config.noValue || t('grafana-ui.table.sparkline.no-data', 'no data')}
      </MaybeWrapWithLink>
    );
  }

  // Get the step from the first two values to null-fill the x-axis based on timerange
  if (sparkline.x && !sparkline.x.config.interval && sparkline.x.values.length > 1) {
    sparkline.x.config.interval = sparkline.x.values[1] - sparkline.x.values[0];
  }

  // Remove non-finite values, e.g: NaN, +/-Infinity
  sparkline.y.values = sparkline.y.values.map((v) => {
    if (!Number.isFinite(v)) {
      return null;
    } else {
      return v;
    }
  });

  const cellOptions = getTableSparklineCellOptions(field);

  // A shared range draws sparklines on the same scale so they can be compared. Field min/max keeps meaning
  // "share the column" for panels saved before the range scope option existed.
  const rangeScope = cellOptions.rangeScope ?? (field.config.fieldMinMax ? 'column' : 'cell');
  const range = getSparklineRangeForScope(rangeScope, field, frame, rowIdx) || getMinMaxAndDelta(sparkline.y);
  sparkline.y.config.min = range.min;
  sparkline.y.config.max = range.max;
  sparkline.y.state = { range };
  sparkline.timeRange = timeRange;

  const config: FieldConfig<GraphFieldConfig> = {
    color: field.config.color,
    thresholds: field.config.thresholds,
    custom: {
      ...defaultSparklineCellConfig,
      ...cellOptions,
    },
  };

  const hideValue = cellOptions.hideValue;
  let valueWidth = 0;
  let valueElement: React.ReactNode = null;
  if (!hideValue) {
    const newValue = isDataFrameWithValue(value) ? value.value : null;
    const displayValue = field.display!(newValue);
    const alignmentFactor = getAlignmentFactor(field, displayValue, rowIdx!);

    valueWidth =
      measureText(`${alignmentFactor.prefix ?? ''}${alignmentFactor.text}${alignmentFactor.suffix ?? ''}`, 16).width +
      theme.spacing.gridSize;

    valueElement = <FormattedValueDisplay style={{ width: valueWidth }} value={displayValue} />;
  }

  // Links and actions wrap the cell in an anchor (see MaybeWrapWithLink), so
  // dragging would follow the link or open the actions menu instead of
  // selecting a range.
  const isWrappedInAnchor = (field.config.links?.length ?? 0) + (field.config.actions?.length ?? 0) > 0;
  const canSelectTimeRange = cellOptions.selectTimeRange && sparkline.x?.type === FieldType.time && !isWrappedInAnchor;

  return (
    <MaybeWrapWithLink field={field} rowIdx={rowIdx}>
      {valueElement}
      <Sparkline
        width={width - valueWidth}
        height={25}
        sparkline={sparkline}
        config={config}
        theme={theme}
        showTooltip={cellOptions.showTooltip}
        onRangeSelected={canSelectTimeRange ? onTimeRangeSelected : undefined}
      />
    </MaybeWrapWithLink>
  );
};

function getTableSparklineCellOptions(field: Field): TableSparklineCellOptions {
  let options = getCellOptions(field);
  if (options.type === TableCellDisplayMode.Auto) {
    options = { ...options, type: TableCellDisplayMode.Sparkline };
  }
  if (options.type === TableCellDisplayMode.Sparkline) {
    return options;
  }
  throw new Error(`Expected options type ${TableCellDisplayMode.Sparkline} but got ${options.type}`);
}

export const getStyles: TableCellStyles = memoize(
  (theme, { textAlign }) =>
    css({
      '&, & > a': {
        width: '100%',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'space-between',
        gap: theme.spacing(1),
        ...(textAlign === 'right' && { flexDirection: 'row-reverse' }),
      },
    }),
  { isKeyEqual: isTableCellStylesKeyEqual }
);
