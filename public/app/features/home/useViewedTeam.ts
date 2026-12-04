import { useSyncExternalStore } from 'react';

import { locationService } from '@grafana/runtime';

import { knowledgeGraphScopeEnabled } from './ownedScope';

/** The query parameter naming the team the homepage is viewed as; in the URL so the view can be linked to. */
export const VIEWED_TEAM_PARAM = 'team';

function subscribe(onChange: () => void): () => void {
  return locationService.getHistory().listen(onChange);
}

function readViewedTeam(): string {
  const team = locationService.getSearchObject()[VIEWED_TEAM_PARAM];
  return typeof team === 'string' ? team : '';
}

/**
 * The name of the team the homepage is viewed as, in place of the signed-in user's own teams: ''
 * for the user's own, and always while the Knowledge Graph scope is off. Read from the location
 * service, not the router, so any hook of the page can ask.
 */
export function useViewedTeam(): string {
  const team = useSyncExternalStore(subscribe, readViewedTeam);
  return knowledgeGraphScopeEnabled() ? team : '';
}

/** Views the homepage as `team`; '' goes back to the signed-in user's own teams. */
export function viewHomepageAs(team: string): void {
  locationService.partial({ [VIEWED_TEAM_PARAM]: team === '' ? null : team });
}
