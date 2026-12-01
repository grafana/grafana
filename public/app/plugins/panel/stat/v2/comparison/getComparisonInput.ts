import {
  type DisplayProcessor,
  type FieldDisplay,
  formattedValueToString,
  getDisplayProcessor,
  type GrafanaTheme2,
  rangeUtil,
  ReducerID,
  reduceField,
  type TimeRange,
} from '@grafana/data';

import { type ComparisonInput } from './comparison';

/**
 * Builds the comparison from the field behind a displayed value. Returns undefined when the value has no
 * percent change, for example for single-row data or when comparing rows.
 */
export function getComparisonInput(
  value: FieldDisplay,
  theme: GrafanaTheme2,
  timeZone: string | undefined,
  timeRange: TimeRange | undefined
): ComparisonInput | undefined {
  const percentChange = value.display.percentChange;
  if (percentChange == null || Number.isNaN(percentChange)) {
    return undefined;
  }

  const input: ComparisonInput = { percentChange };

  const field = value.colIndex != null ? value.view?.dataFrame.fields[value.colIndex] : undefined;
  if (field) {
    const { firstNotNull: previous, diff } = reduceField({
      field,
      reducers: [ReducerID.firstNotNull, ReducerID.diff],
    });
    const display: DisplayProcessor = field.display ?? getDisplayProcessor({ field, theme, timeZone });

    if (typeof diff === 'number' && Number.isFinite(diff)) {
      input.absoluteText = formattedValueToString(display(Math.abs(diff)));
    }
    if (typeof previous === 'number' && Number.isFinite(previous)) {
      input.previousText = formattedValueToString(display(previous));
    }
  }

  if (timeRange) {
    const seconds = Math.round((timeRange.to.valueOf() - timeRange.from.valueOf()) / 1000);
    if (seconds > 0) {
      input.durationText = rangeUtil.secondsToHms(seconds);
    }
  }

  return input;
}
