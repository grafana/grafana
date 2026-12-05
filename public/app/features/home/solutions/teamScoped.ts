import { type Solution } from './types';

/**
 * A solution as the homepage shows it under team scope: only while the owners own some of it, and
 * never as an offer to set up. Its signal still tells what the stack holds. Its other facts stay
 * the solution's own: a card reads them only once the solution has a datasource.
 */
export function teamScoped(solution: Solution, owns: () => Promise<boolean>): Solution {
  return {
    ...solution,
    datasource: async () => ((await owns()) ? solution.datasource() : null),
    offer: async () => null,
  };
}
