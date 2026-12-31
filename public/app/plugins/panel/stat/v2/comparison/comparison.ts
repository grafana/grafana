import { type FieldDisplay } from '@grafana/data';

import { type StatComparison, type StatComparisonValue, type StatSize, type StatV2Options } from '../types';

export type ComparisonDirection = 'up' | 'down' | 'flat';

export interface ResolvedComparison {
  form: StatComparison;
  value: StatComparisonValue;
}

// Panels saved with the v1 showPercentChange option keep showing a comparison until comparison is set.
export function resolveComparison(options: StatV2Options, size: StatSize): ResolvedComparison {
  const form = options.comparison ?? (options.showPercentChange ? 'full' : 'off');

  return {
    // The full form needs the room only medium and large have.
    form: form === 'full' && size === 'small' ? 'short' : form,
    value: options.comparisonValue ?? 'percent',
  };
}

export function getDirection(change: number): ComparisonDirection {
  if (change > 0) {
    return 'up';
  }
  return change < 0 ? 'down' : 'flat';
}

export interface ComparisonInput {
  /** Percent change, 0 to 100 scale (6.4 means 6.4%). Undefined when it is not defined, for example from a zero start. */
  percentChange?: number;
  /** Signed difference between the last and the first value. It can disagree with the percent change's sign when the first value is negative. */
  absoluteChange?: number;
  /** Formatted magnitude of the absolute change, without a sign. */
  absoluteText?: string;
  /** Formatted first value of the range, the one the change starts from. */
  startText?: string;
  /** Duration of the range the change happens in, for example "7d". */
  durationText?: string;
}

export interface ComparisonContent {
  direction: ComparisonDirection;
  /** Text inside the badge. */
  badgeText: string;
  /** Text beside the badge in the full form, or undefined when there is no basis to show. */
  basisText?: string;
  tooltipLines: string[];
}

export interface StatValue extends FieldDisplay {
  comparison?: { input: ComparisonInput; content: ComparisonContent };
}

function formatPercent(percentChange: number): string {
  return (Math.abs(percentChange) / 100).toLocaleString(undefined, {
    style: 'percent',
    maximumSignificantDigits: 3,
  });
}

export function getComparisonContent(
  input: ComparisonInput,
  valueMode: StatComparisonValue,
  labels: {
    up: string;
    down: string;
    flat: string;
    basis: (duration: string) => string;
    start: (value: string) => string;
  }
): ComparisonContent {
  // The change itself is signed by the difference between the values. The percent sign only agrees with it for a
  // positive start, so the difference leads whenever there is one.
  const direction = getDirection(input.absoluteChange ?? input.percentChange ?? 0);
  const percent = input.percentChange === undefined ? undefined : formatPercent(input.percentChange);
  const sign = { up: '+', down: '-', flat: '' }[direction];
  const absolute = input.absoluteText ? `${sign}${input.absoluteText}` : undefined;

  // Each value stands in for the other when it is missing.
  const mode =
    valueMode !== 'percent' && !absolute ? 'percent' : valueMode === 'percent' && !percent ? 'absolute' : valueMode;
  const badgeText = (() => {
    if (mode === 'absolute') {
      return absolute ?? percent ?? '';
    }
    if (mode === 'both') {
      return percent ? `${absolute} (${percent})` : absolute!;
    }
    return percent ?? '';
  })();

  const change = absolute && percent ? `${input.absoluteText} (${percent})` : (input.absoluteText ?? percent ?? '');
  const tooltipLines = [`${labels[direction]} ${change}`];
  if (input.durationText) {
    tooltipLines.push(labels.basis(input.durationText));
  }
  if (input.startText) {
    tooltipLines.push(labels.start(input.startText));
  }

  return {
    direction,
    badgeText,
    basisText: input.durationText ? labels.basis(input.durationText) : undefined,
    tooltipLines,
  };
}
