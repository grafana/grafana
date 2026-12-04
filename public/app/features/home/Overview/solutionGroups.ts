import { type OverviewSolution, type SolutionOffer } from '../solutions/types';

export type OverviewCard =
  | {
      solution: OverviewSolution;
      kind: 'live';
      needsAttention: boolean;
      refreshing?: boolean;
    }
  | { solution: OverviewSolution; kind: 'offer'; offer: SolutionOffer };

export interface OverviewSolutionGroups {
  attention: OverviewCard[];
  enabled: OverviewCard[];
  available: OverviewCard[];
}

/**
 * Places one solution: live when a datasource proved data (its own attention fact decides the
 * group), otherwise an offer, otherwise hidden. With `offers` off there is no offer to fall back
 * to: a solution with no data to show is hidden. Rejected facts degrade only this solution:
 * datasource and offer read as absent, attention as false. Never rejects. Its facts are memoized
 * on the solution or TTL-cached below it, so a repeat placement within the cache window starts no
 * request.
 */
export async function resolveOverviewCard(solution: OverviewSolution, offers = true): Promise<OverviewCard | null> {
  const datasource = await solution.datasource().catch(() => null);
  if (datasource) {
    const needsAttention = await solution.needsAttention().catch(() => false);
    return { solution, kind: 'live', needsAttention };
  }
  const offer = offers ? await solution.offer().catch(() => null) : null;
  return offer ? { solution, kind: 'offer', offer } : null;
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
