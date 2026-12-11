import { createContext, useContext, useEffect, useMemo, useSyncExternalStore } from 'react';

import { useFlagGrafanaMultiTenantHomepage } from '@grafana/runtime/internal';
import { contextSrv } from 'app/core/services/context_srv';

import { resolveKnowledgeGraphDatasource } from '../knowledgeGraph/knowledgeGraphApi';
import { createTtlCachedValue, PROBE_TTL_MS } from '../solutions/probeUtils';

import { type Owners, ownersFor, resetOwners } from './owners';
import { useViewedTeam } from './useViewedTeam';

/**
 * Whether the homepage keeps to what the viewer's teams own, and whose ownership that is. It does
 * on a stack with a Knowledge Graph to say what they own. `pending` until the stack's data sources
 * have been read: whatever depends on the answer waits for it.
 */
export type TeamScope = { status: 'pending' } | { status: 'off' } | { status: 'on'; owners: Owners };

export const TEAM_SCOPE_PENDING: TeamScope = { status: 'pending' };
export const TEAM_SCOPE_OFF: TeamScope = { status: 'off' };

// The stack's Knowledge Graph datasource, kept past the page that read it: one that mounts again
// has the answer on its first render and repaints nothing. A stack whose data sources cannot be
// listed has no graph to ask, so its homepage shows the whole stack.
const knowledgeGraph = createTtlCachedValue(() => resolveKnowledgeGraphDatasource().catch(() => null), PROBE_TTL_MS);

/**
 * Resolves the team scope of the homepage. For the page alone: it hands the scope to its own hooks
 * and provides it to what it renders, which reads it with {@link useTeamScope}.
 */
export function useResolveTeamScope(): TeamScope {
  // The Knowledge Graph datasource does not serve multi-tenant stacks yet, and a signed-out viewer
  // has no team.
  const multiTenant = useFlagGrafanaMultiTenantHomepage();
  const asked = contextSrv.isSignedIn && !multiTenant;
  const datasource = useSyncExternalStore(knowledgeGraph.subscribe, knowledgeGraph.peek);
  useEffect(() => {
    if (asked) {
      knowledgeGraph.get();
    }
  }, [asked]);

  const team = useViewedTeam();
  // One Owners per datasource and team, so the scope stays the same object until either changes.
  const owners = asked && datasource ? ownersFor(datasource, team) : null;
  const pending = asked && datasource === undefined;
  return useMemo((): TeamScope => {
    if (owners) {
      return { status: 'on', owners };
    }
    return pending ? TEAM_SCOPE_PENDING : TEAM_SCOPE_OFF;
  }, [owners, pending]);
}

const TeamScopeContext = createContext<TeamScope>(TEAM_SCOPE_OFF);

export const TeamScopeProvider = TeamScopeContext.Provider;

/** The team scope of the homepage this renders in; off outside one. */
export function useTeamScope(): TeamScope {
  return useContext(TeamScopeContext);
}

// Reset what the scope and its owners have cached (test seam).
export function resetTeamScope(): void {
  knowledgeGraph.reset();
  resetOwners();
}
