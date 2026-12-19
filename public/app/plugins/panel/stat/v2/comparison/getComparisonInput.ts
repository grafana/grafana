import {
  type DisplayProcessor,
  type FieldDisplay,
  FieldType,
  formattedValueToString,
  getDisplayProcessor,
  type GrafanaTheme2,
  NullValueMode,
  rangeUtil,
  ReducerID,
  reduceField,
  type TimeRange,
} from '@grafana/data';

import { type ComparisonInput } from './comparison';

// Boolean and date units describe a reading, so a difference between two of them would read as a state or a
// timestamp. Dates are in milliseconds, so their difference is shown as a duration. Booleans get no unit.
function getChangeUnit(unit: string | undefined, type: FieldType): string | undefined {
  if (type === FieldType.time) {
    return 'dtdurationms';
  }
  if (unit?.startsWith('bool')) {
    return undefined;
  }
  if (unit?.startsWith('dateTime') || unit?.startsWith('time:')) {
    return 'dtdurationms';
  }
  return unit;
}

// Looks for two of the samples the reducers compare, which includes nulls when the field treats them as zero.
function hasTwoSamples(values: unknown[], nullValueMode: NullValueMode | undefined): boolean {
  const nullAsZero = nullValueMode === NullValueMode.AsZero;
  const isSample = (v: unknown) => (v == null ? nullAsZero : typeof v === 'number' && !Number.isNaN(v));
  const first = values.findIndex(isSample);
  return first >= 0 && values.some((v, i) => i > first && isSample(v));
}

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
  if (percentChange == null) {
    return undefined;
  }

  // A change from zero is infinite, and from zero to zero it is not a number. Neither has a percent to show, but
  // the absolute change is still valid.
  const input: ComparisonInput = { percentChange: Number.isFinite(percentChange) ? percentChange : undefined };

  const field = value.colIndex != null ? value.view?.dataFrame.fields[value.colIndex] : undefined;
  if (field) {
    // One sample has nothing to compare with, and its change would read as a flat 0%.
    if (!hasTwoSamples(field.values, field.config.nullValueMode)) {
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
      // A time field is always shown as a timestamp, so the difference is formatted as a number field.
      field: {
        ...field,
        type: FieldType.number,
        config: { ...field.config, mappings: undefined, unit: getChangeUnit(field.config.unit, field.type) },
      },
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
