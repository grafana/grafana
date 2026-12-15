import { useState } from 'react';
import Skeleton from 'react-loading-skeleton';
import { useAsync } from 'react-use';

import { Stack } from '@grafana/ui';

import { type SignalStatus } from '../solutions/solutionState';
import { type Solution, type SolutionId } from '../solutions/types';

import { ExistingSolutionCard } from './ExistingSolutionCard';
import { NoDataCard } from './NoDataCard';

/** The solutions with data to show, and the one the existing-solution card displays. */
export interface ExistingSolutions {
  /** True until the facts that choose the card have settled. */
  loading: boolean;
  /** Solutions with data to show, in the order they were given. */
  existing: Solution[];
  /** The solution displayed: the one picked, else the first. Undefined when none exists. */
  selected: Solution | undefined;
  select: (id: SolutionId) => void;
  /** Every solution's settled signal; they decide the no-data copy. */
  signals: SignalStatus[];
}

/**
 * Finds which of `solutions` have data to show, and tracks the one displayed. While `enabled` is
 * off it asks the solutions nothing and stays loading.
 */
export function useExistingSolutions(solutions: Solution[], enabled: boolean): ExistingSolutions {
  const [selectedId, select] = useState<SolutionId>();
  // Wait only for the facts that choose the card and its no-data copy.
  const resolved = useAsync(
    async () =>
      enabled
        ? Promise.all(
            solutions.map(async (solution) => {
              const signal = await solution.signal().catch(() => 'unknown' as const);
              // A solution the stack has data for may hold none for this viewer. Only an active one is
              // asked: an inactive solution's datasource must not hold the card back.
              const shown = signal === 'active' && (await solution.datasource().catch(() => null)) !== null;
              return { solution, signal, shown };
            })
          )
        : undefined,
    [solutions, enabled]
  );
  const existing = (resolved.value ?? []).filter(({ shown }) => shown).map(({ solution }) => solution);
  return {
    loading: resolved.value === undefined,
    existing,
    selected: existing.find((item) => item.id === selectedId) ?? existing[0],
    select,
    signals: (resolved.value ?? []).map(({ signal }) => signal),
  };
}

/** The card beside the recommendations: the selected solution, or what stands in while there is none. */
export function RecommendationExisting({ loading, existing, selected, select, signals }: ExistingSolutions) {
  if (loading) {
    return <RecommendationExistingSkeleton />;
  }

  if (!selected) {
    // NoDataCard's hard claim is only true when every core signal settled inactive. Anything
    // inconclusive gets neutral copy so the card never overclaims.
    const variant = signals.length > 0 && signals.every((v) => v === 'inactive') ? 'empty' : 'unknown';
    return <NoDataCard variant={variant} />;
  }

  return <ExistingSolutionCard key={selected.id} existing={existing} selected={selected} onSelect={select} />;
}

/**
 * Mirrors the card body while the solution lookups load, so the first paint never shows a solution a resolving
 * fetch would replace; the region skeleton reuses it to hold the same height.
 */
export function RecommendationExistingSkeleton() {
  return (
    <Stack
      direction="column"
      justifyContent="space-between"
      gap={2}
      flex={1}
      data-testid="recommendation-existing-skeleton"
    >
      <Stack direction="column" gap={1.5}>
        <Skeleton width={240} height={30} />
        <Stack direction="row" alignItems="center" gap={1.5}>
          <Skeleton width={44} height={44} />
          <Skeleton width={200} height={24} />
        </Stack>
      </Stack>

      <Stack direction="column" gap={0}>
        <Skeleton width={140} height={35} />
        <Skeleton width={100} height={20} />
      </Stack>

      <Stack direction="row" alignItems="center">
        <Skeleton width={170} height={32} />
      </Stack>
    </Stack>
  );
}
