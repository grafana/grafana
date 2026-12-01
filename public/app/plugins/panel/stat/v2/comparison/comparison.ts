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
  /** Percent change, 0 to 100 scale (6.4 means 6.4%). */
  percentChange: number;
  /** Formatted magnitude of the absolute change, without a sign. */
  absoluteText?: string;
  /** Formatted value of the previous period. */
  previousText?: string;
  /** Duration of the compared period, for example "7d". */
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

function formatPercent(percentChange: number): string {
  return (Math.abs(percentChange) / 100).toLocaleString(undefined, {
    style: 'percent',
    maximumSignificantDigits: 3,
  });
}

export function getComparisonContent(
  input: ComparisonInput,
  valueMode: StatComparisonValue,
  labels: { up: string; down: string; flat: string; basis: (duration: string) => string }
): ComparisonContent {
  const direction = getDirection(input.percentChange);
  const percent = formatPercent(input.percentChange);
  const sign = direction === 'down' ? '-' : '+';
  const absolute = input.absoluteText ? `${sign}${input.absoluteText}` : undefined;

  // Without an absolute change (no previous value to compare) fall back to percent.
  const mode = valueMode !== 'percent' && !absolute ? 'percent' : valueMode;
  const badgeText = mode === 'absolute' ? absolute! : mode === 'both' ? `${absolute} (${percent})` : percent;

  const change = input.absoluteText ? `${input.absoluteText} (${percent})` : percent;
  const tooltipLines = [`${labels[direction]} ${change}`];
  if (input.durationText) {
    const basis = labels.basis(input.durationText);
    tooltipLines.push(input.previousText ? `${basis} (${input.previousText})` : basis);
  }

  return {
    direction,
    badgeText,
    basisText: input.durationText ? labels.basis(input.durationText) : undefined,
    tooltipLines,
  };
}
