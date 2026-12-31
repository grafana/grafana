import {
  dateMath,
  type DateTime,
  dateTimeFormat,
  dateTimeParse,
  isDateTime,
  systemDateFormats,
  type TimeRange,
  type TimeZone,
} from '@grafana/data';
import { t } from '@grafana/i18n';

export function isValid(value: string, roundUp?: boolean, timeZone?: TimeZone): boolean {
  if (isDateTime(value)) {
    return value.isValid();
  }

  // handles `now` math
  if (dateMath.isMathString(value)) {
    return dateMath.isValid(value);
  }

  const parsed = dateTimeParse(value, { roundUp, timeZone });
  return parsed.isValid();
}

export function isValidTimeRange(range: TimeRange) {
  return dateMath.isValid(range.from) && dateMath.isValid(range.to);
}

const MAX_MS_DISPLAY_SPAN = 60 * 1000;

/**
 * Formats with the system date format, adding milliseconds right after the seconds only when the
 * value has a fraction. dateTimeParse reads a fraction in that position back at full precision.
 *
 * Pass `range` for read-only labels: milliseconds are then also limited to ranges shorter than a
 * minute, because zoom, shift, drag-select and links produce longer ranges with incidental fractions
 * that would only add noise. Editable inputs omit it so the value shown is the value applied.
 */
export function formatWithOptionalMs(
  value: DateTime,
  timeZone?: TimeZone,
  range?: { from: DateTime; to: DateTime }
): string {
  const { fullDate } = systemDateFormats;
  const showMs =
    value.valueOf() % 1000 !== 0 &&
    (!range || Math.abs(range.to.valueOf() - range.from.valueOf()) < MAX_MS_DISPLAY_SPAN) &&
    fullDate.includes('ss') &&
    !fullDate.includes('S');
  return dateTimeFormat(value, { timeZone, format: showMs ? fullDate.replace('ss', 'ss.SSS') : undefined });
}

export function formatElapsedDuration(milliseconds: number): string {
  const days = Math.floor(milliseconds / 86_400_000);
  const hours = Math.floor(milliseconds / 3_600_000) % 24;
  const minutes = Math.floor(milliseconds / 60_000) % 60;
  const seconds = Math.floor(milliseconds / 1000) % 60;
  const millis = milliseconds % 1000;

  return [
    days > 0 &&
      t('time-picker.range-picker.duration-day', '', {
        count: days,
        defaultValue_one: '{{count}} day',
        defaultValue_other: '{{count}} days',
      }),
    hours > 0 &&
      t('time-picker.range-picker.duration-hour', '', {
        count: hours,
        defaultValue_one: '{{count}} hour',
        defaultValue_other: '{{count}} hours',
      }),
    minutes > 0 &&
      t('time-picker.range-picker.duration-minute', '', {
        count: minutes,
        defaultValue_one: '{{count}} minute',
        defaultValue_other: '{{count}} minutes',
      }),
    seconds > 0 &&
      t('time-picker.range-picker.duration-second', '', {
        count: seconds,
        defaultValue_one: '{{count}} second',
        defaultValue_other: '{{count}} seconds',
      }),
    (millis > 0 || milliseconds === 0) &&
      t('time-picker.range-picker.duration-millisecond', '', {
        count: millis,
        defaultValue_one: '{{count}} millisecond',
        defaultValue_other: '{{count}} milliseconds',
      }),
  ]
    .filter(Boolean)
    .join(' ');
}
