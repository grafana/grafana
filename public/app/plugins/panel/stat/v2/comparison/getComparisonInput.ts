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
 * Builds the comparison from the field behind a displayed value. It is the change from the first to the last
 * value in the time range, not a comparison with an earlier period. Returns undefined when the value has no
 * change to show, for example for single-row data or when comparing rows.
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

  // A change from zero is infinite, which has no percent to show. Its absolute change is still valid.
  const input: ComparisonInput = { percentChange: Number.isFinite(percentChange) ? percentChange : undefined };

  const field = value.colIndex != null ? value.view?.dataFrame.fields[value.colIndex] : undefined;
  if (field) {
    // One sample has nothing to compare with, and its change would read as a flat 0%.
    if (field.values.filter((v) => typeof v === 'number' && !Number.isNaN(v)).length < 2) {
      return undefined;
    }

    const { firstNotNull: previous, diff } = reduceField({
      field,
      reducers: [ReducerID.firstNotNull, ReducerID.diff],
    });
    const display: DisplayProcessor = field.display ?? getDisplayProcessor({ field, theme, timeZone });
    // A difference is not one of the mapped values, so it is formatted with the unit and decimals only. With a
    // mapping from 0 to 10 to "OK", a change from 20 to 25 would otherwise read "+OK".
    const changeDisplay = getDisplayProcessor({
      field: { ...field, config: { ...field.config, mappings: undefined } },
      theme,
      timeZone,
    });

    if (typeof diff === 'number' && Number.isFinite(diff)) {
      input.absoluteChange = diff;
      input.absoluteText = formattedValueToString(changeDisplay(Math.abs(diff)));
    }
    if (typeof previous === 'number' && Number.isFinite(previous)) {
      input.startText = formattedValueToString(display(previous));
    }
  }

  if (timeRange) {
    const seconds = Math.round((timeRange.to.valueOf() - timeRange.from.valueOf()) / 1000);
    if (seconds > 0) {
      input.durationText = rangeUtil.secondsToHms(seconds);
    }
  }

  return input.percentChange === undefined && input.absoluteChange === undefined ? undefined : input;
}
