import { type OverviewSolution, type SolutionOffer } from '../solutions/types';

export type OverviewCard =
  | { solution: OverviewSolution; kind: 'live'; needsAttention: boolean; refreshing?: boolean }
  | { solution: OverviewSolution; kind: 'offer'; offer: SolutionOffer };

export interface OverviewSolutionGroups {
  attention: OverviewCard[];
  enabled: OverviewCard[];
  available: OverviewCard[];
}

/** Where the Overview places one solution. */
export interface CardPlacement {
  /** Its card; null when it has neither data to show nor an offer to make. */
  card: OverviewCard | null;
  /**
   * Whether the solution could not say if it has data to show: its datasource fact rejected. Its
   * having no card is then no proof that it has nothing.
   */
  unread: boolean;
}

/**
 * Places one solution: live when a datasource proved data (its own attention fact decides the
 * group), otherwise an offer, otherwise hidden. Rejected facts degrade only this solution:
 * datasource and offer read as absent, attention as false; a rejected datasource also marks the
 * placement unread. Never rejects. Its facts are memoized on the solution or TTL-cached below it,
 * so a repeat placement within the cache window starts no request.
 */
export async function resolveOverviewCard(solution: OverviewSolution): Promise<CardPlacement> {
  let unread = false;
  const datasource = await solution.datasource().catch(() => {
    unread = true;
    return null;
  });
  if (datasource) {
    const needsAttention = await solution.needsAttention().catch(() => false);
    return { card: { solution, kind: 'live', needsAttention }, unread };
  }
  const offer = await solution.offer().catch(() => null);
  return { card: offer ? { solution, kind: 'offer', offer } : null, unread };
}

export function groupOverviewCards(cards: OverviewCard[]): OverviewSolutionGroups {
  const groups: OverviewSolutionGroups = { attention: [], enabled: [], available: [] };
  for (const card of cards) {
    if (card.kind === 'offer') {
      groups.available.push(card);
    } else if (card.needsAttention) {
      groups.attention.push(card);
    } else {
      groups.enabled.push(card);
    }
  }
  return groups;
}
