import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { type OverviewSolution } from '../solutions/types';

import { type CardPlacement, type OverviewCard, resolveOverviewCard } from './solutionGroups';

export interface OverviewPlacement {
  /** Placed cards in `solutions` order; solutions with neither datasource nor offer are omitted. */
  cards: OverviewCard[];
  /** Solutions whose placement is still resolving. */
  pendingCount: number;
  /** Whether a solution could not say if it has data to show: fewer cards are then no proof of less data. */
  unread: boolean;
}

/**
 * Places each solution independently so a card appears as soon as its own facts settle instead
 * of waiting for the slowest solution. Placement is keyed by solution id and read through the
 * current `solutions`: a recreated array of the same solutions keeps its cards, a solution
 * recreated under the same id (new inputs) reloads in place, and solutions no longer in the set
 * are simply never read. On `hold` nothing is placed yet: every solution counts as pending.
 */
export function useOverviewPlacement(solutions: OverviewSolution[], hold: boolean): OverviewPlacement {
  // Keyed by id, not identity: a solution recreated for new inputs (the Kubernetes filter) reloads
  // in its own slot instead of rejoining the pending skeletons.
  const [placed, setPlaced] = useState(() => new Map<OverviewSolution['id'], CardPlacement>());
  // Newest placement per solution: an older one that settles later must not overwrite it.
  const latest = useRef(new Map<OverviewSolution['id'], Promise<CardPlacement>>());

  const place = useCallback((solution: OverviewSolution) => {
    // A recreated live solution holds its slot as a skeleton while its fresh facts settle; the same
    // object placed again (a recreated solutions array) keeps its card.
    setPlaced((prev) => {
      const card = prev.get(solution.id)?.card;
      return card?.kind === 'live' && card.solution !== solution
        ? new Map(prev).set(solution.id, { card: { ...card, refreshing: true }, unread: false })
        : prev;
    });
    // resolveOverviewCard never rejects.
    const placement = resolveOverviewCard(solution);
    latest.current.set(solution.id, placement);
    placement.then((settled) => {
      if (latest.current.get(solution.id) === placement) {
        setPlaced((prev) => new Map(prev).set(solution.id, settled));
      }
    });
  }, []);

  useEffect(() => {
    if (hold) {
      return;
    }
    for (const solution of solutions) {
      place(solution);
    }
  }, [solutions, place, hold]);

  return useMemo(() => {
    const cards: OverviewCard[] = [];
    let pendingCount = 0;
    let unread = false;
    for (const solution of solutions) {
      const placement = placed.get(solution.id);
      if (!placement) {
        pendingCount++;
        continue;
      }
      if (placement.card) {
        cards.push(placement.card);
      }
      unread ||= placement.unread;
    }
    return { cards, pendingCount, unread };
  }, [solutions, placed]);
}
