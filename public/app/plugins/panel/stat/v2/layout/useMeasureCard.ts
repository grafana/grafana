import { memoizeOne } from 'memoize-one';
import { useMemo } from 'react';

import { useTheme2 } from '@grafana/ui';

import { getBadgeSize } from '../comparison/ComparisonBadge';
import { resolveComparison, type StatValue } from '../comparison/comparison';
import { type StatV2Options } from '../types';

import { resolveSize } from './typeSpec';
import { useMeasureWidest } from './useMeasureWidest';
import { type CardContent } from './valueFit';

export function useMeasureCard(options: StatV2Options): (values: StatValue[]) => CardContent {
  const theme = useTheme2();
  const measureWidest = useMeasureWidest();

  return useMemo(
    () =>
      memoizeOne((values: StatValue[]) => {
        const size = resolveSize(options.size);
        const showBasis = resolveComparison(options, size).form === 'full';
        const badges = values.flatMap(({ comparison }) => comparison?.content.badgeText ?? []);
        return {
          theme,
          size,
          text: measureWidest(values.map(({ display }) => (display.prefix ?? '') + display.text)),
          unit: measureWidest(values.map(({ display }) => display.suffix?.trim() ?? '')),
          badge: badges.length ? getBadgeSize(theme, size, badges, showBasis, measureWidest) : undefined,
        };
      }),
    [options, theme, measureWidest]
  );
}
