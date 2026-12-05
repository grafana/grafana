import { useCallback } from 'react';
import { useSearchParams } from 'react-router-dom-v5-compat';

// The query parameter naming the team the homepage is viewed as; in the URL so the view can be linked to.
const VIEWED_TEAM_PARAM = 'team';

/** The name of the team the homepage is viewed as; null for the signed-in user's own teams. */
export function useViewedTeam(): string | null {
  const [searchParams] = useSearchParams();
  return searchParams.get(VIEWED_TEAM_PARAM) || null;
}

/** Views the homepage as `team`; null goes back to the signed-in user's own teams. */
export function useViewHomepageAs(): (team: string | null) => void {
  const [, setSearchParams] = useSearchParams();
  return useCallback(
    (team: string | null) =>
      setSearchParams((current) => {
        const next = new URLSearchParams(current);
        if (team === null) {
          next.delete(VIEWED_TEAM_PARAM);
        } else {
          next.set(VIEWED_TEAM_PARAM, team);
        }
        return next;
      }),
    [setSearchParams]
  );
}
