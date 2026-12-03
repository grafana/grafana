import { type OverviewSolution, type SolutionOffer } from '../solutions/types';

export type OverviewCard =
  | {
      solution: OverviewSolution;
      kind: 'live';
      needsAttention: boolean;
      /** Outside what the user's teams own: the default view leaves the card out. */
      outsideOwnScope: boolean;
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
 * group), otherwise an offer, otherwise hidden. Rejected facts degrade only this solution:
 * datasource and offer read as absent, attention and outside-own-scope as false. Never rejects.
 * Its facts are memoized on the solution or TTL-cached below it, so a repeat placement within the
 * cache window starts no request.
 */
export async function resolveOverviewCard(solution: OverviewSolution): Promise<OverviewCard | null> {
  const datasource = await solution.datasource().catch(() => null);
  if (datasource) {
    const [needsAttention, outsideOwnScope] = await Promise.all([
      solution.needsAttention().catch(() => false),
      solution.outsideOwnScope?.().catch(() => false) ?? false,
    ]);
    return { solution, kind: 'live', needsAttention, outsideOwnScope };
  }
  const offer = await solution.offer().catch(() => null);
  return offer ? { solution, kind: 'offer', offer } : null;
}

/** The cards of the default view: every card but the live ones outside what the user's teams own. */
export function ownOverviewCards(cards: OverviewCard[]): OverviewCard[] {
  return cards.filter((card) => card.kind !== 'live' || !card.outsideOwnScope);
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
