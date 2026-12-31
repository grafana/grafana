import { type Field, FieldType } from '../../../types/dataFrame';
import { type ValueMatcherInfo } from '../../../types/transformations';
import { ValueMatcherID } from '../ids';

import { type RangeValueMatcherOptions } from './types';

function parseBound(bound: unknown): number {
  if (typeof bound === 'number') {
    return bound;
  }

  // Keep legacy parsing for saved bounds that aren't plain decimals, including numeric prefixes.
  if (typeof bound === 'string' && /^[+-]?\d*\.\d+$/.test(bound.trim())) {
    return Number(bound);
  }
  return parseInt(String(bound), 10);
}

const isBetweenValueMatcher: ValueMatcherInfo<RangeValueMatcherOptions> = {
  id: ValueMatcherID.between,
  name: 'Is between',
  description: 'Match when field value is between given option values.',
  get: (options) => {
    const fromVal = parseBound(options.from);
    const toVal = parseBound(options.to);

    return (valueIndex: number, field: Field) => {
      const value = field.values[valueIndex];
      if (options.includeMissing !== undefined && (typeof value !== 'number' || !Number.isFinite(value))) {
        return options.includeMissing;
      }
      if (
        options.allowOpenBounds &&
        options.from === undefined &&
        options.to === undefined &&
        options.includeMissing === true
      ) {
        return false;
      }
      if (isNaN(value)) {
        return false;
      }

      const aboveFrom =
        (options.allowOpenBounds && options.from === undefined) ||
        (options.inclusive ? value >= fromVal : value > fromVal);
      const belowTo =
        (options.allowOpenBounds && options.to === undefined) || (options.inclusive ? value <= toVal : value < toVal);
      return aboveFrom && belowTo;
    };
  },
  getOptionsDisplayText: (options) => {
    if (
      options.allowOpenBounds &&
      options.from === undefined &&
      options.to === undefined &&
      options.includeMissing === true
    ) {
      return 'Matches missing, non-numeric and non-finite values.';
    }
    const from = options.allowOpenBounds && options.from === undefined ? '-∞' : options.from;
    const to = options.allowOpenBounds && options.to === undefined ? '∞' : options.to;
    const inclusive = options.inclusive ? ' (inclusive)' : '';
    const missing =
      options.includeMissing === undefined
        ? ''
        : options.includeMissing
          ? ' Includes missing, non-numeric and non-finite values.'
          : ' Finite numbers only.';
    return `Matches all rows where field value is between ${from} and ${to}${inclusive}.${missing}`;
  },
  isApplicable: (field) => field.type === FieldType.number || field.type === FieldType.time,
  getDefaultOptions: (field) => {
    if (field.type === FieldType.time) {
      return { from: '$__from', to: '$__to' };
    } else {
      return { from: 0, to: 100 };
    }
  },
};

export const getRangeValueMatchers = (): ValueMatcherInfo[] => [isBetweenValueMatcher];
