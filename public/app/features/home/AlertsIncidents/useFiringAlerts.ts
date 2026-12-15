import { skipToken } from '@reduxjs/toolkit/query';
import { useMemo } from 'react';
import { useAsyncRetry } from 'react-use';

import { getBackendSrv } from '@grafana/runtime';
import { useFlagGrafanaMultiTenantHomepage } from '@grafana/runtime/internal';
import { contextSrv } from 'app/core/services/context_srv';
import { canonicalSeverity } from 'app/features/alerting/unified/triage/scene/filters/severity';
import { ALERTMANAGER_NAME_QUERY_KEY, GRAFANA_RULES_SOURCE_NAME } from 'app/features/alerting/unified/utils/constants';
import { ALERTING_PATHS, alertListPageLink } from 'app/features/alerting/unified/utils/navigation';
import { createRelativeUrl } from 'app/features/alerting/unified/utils/url';
import { type AlertmanagerAlert } from 'app/plugins/datasource/alertmanager/types';
import { AccessControlAction } from 'app/types/accessControl';
import { type Team } from 'app/types/teams';

import { type TeamScope } from '../teamScope/teamScope';

import { buildNamespaceMatchers, keepOwnAlerts, ownAlertsFilter, resolveAlertFilter } from './alertFilter';
import { HOME_CARD_MAX_ITEMS } from './constants';
import { type FilterSelection, listScopeOf, resolveFilterScope } from './filterSelection';
import { firingAlertsApi } from './firingAlertsApi';
import { severityLevelRank } from './severity';

/** Canonical severity level for an alert, tolerant of a missing severity label so the card never crashes. */
function alertSeverityLevel(alert: AlertmanagerAlert) {
  return canonicalSeverity(alert.labels.severity ?? '');
}

/** What tells the owners' alerts apart: the names their team label may hold, and the namespaces they own. */
interface AlertOwnership {
  teamNames: string[];
  namespaces: string[];
}

// Stable, so the memo reading it does not rerun on every render.
const NO_OWNERSHIP: AlertOwnership = { teamNames: [], namespaces: [] };

async function fetchUserTeamNames(): Promise<string[]> {
  const result = await getBackendSrv().get<Team[]>('/api/user/teams');
  // A proxy may answer 200 with an HTML page; don't let the row mapping crash on it.
  return Array.isArray(result) ? result.map((team) => team.name) : [];
}

/**
 * Looks up what tells the owners' alerts apart. The signed-in user's own teams go by their Grafana
 * names, which take no graph query: the list waits on one fewer. Viewed as a team, the list is that
 * team's, so the names the graph holds for it stand in.
 *
 * Under team scope a failed lookup rejects: a list that holds only the owners' alerts has none to
 * show for what it could not ask. Otherwise a failed teams fetch toasts like any other API error
 * and leaves no name, so the list falls back to every alert.
 */
async function fetchAlertOwnership(teamScope: TeamScope): Promise<AlertOwnership> {
  if (teamScope.status === 'on') {
    const { owners } = teamScope;
    const [teamNames, namespaces] = await Promise.all([
      owners.team === null ? fetchUserTeamNames() : owners.teamNames(),
      owners.namespaces(),
    ]);
    return { teamNames, namespaces };
  }
  return { teamNames: contextSrv.isSignedIn ? await fetchUserTeamNames().catch(() => []) : [], namespaces: [] };
}

export type FiringAlertsData = ReturnType<typeof useFiringAlerts>;

/**
 * All data fetching and derived state for the homepage Firing alerts view.
 *
 * When `selectedFilter` names a label (from the filter dropdown) it overrides the default filter of
 * the user's own teams. Under team scope the list holds only the alerts that trace to the owners,
 * whatever the selection.
 */
export function useFiringAlerts(selectedFilter: FilterSelection, teamScope: TeamScope) {
  // The hook gates its own fetching so it's safe to call unconditionally, e.g. from the tabs component
  // when only incidents are available. Alert instances (/api/alertmanager) and user teams (/api/user/teams)
  // have no /apis equivalent yet, so on a multi-tenant stack the view has nothing to show and is hidden
  // like a missing plugin.
  const multiTenant = useFlagGrafanaMultiTenantHomepage();
  const enabled = !multiTenant && contextSrv.hasPermission(AccessControlAction.AlertingInstanceRead);

  // Whose alerts to ask for depends on the team scope: the list waits for it.
  const scopeKnown = teamScope.status !== 'pending';
  const exclusive = teamScope.status === 'on';

  // Looked up once per scope: teams change at login granularity.
  const ownership = useAsyncRetry(
    async () => (enabled && scopeKnown ? fetchAlertOwnership(teamScope) : NO_OWNERSHIP),
    [enabled, scopeKnown, teamScope]
  );
  const ownershipLoading = !scopeKnown || ownership.loading;
  // A retry keeps the failure it retries until it settles.
  const ownershipError = ownershipLoading ? undefined : ownership.error;
  const { teamNames, namespaces } = ownership.value ?? NO_OWNERSHIP;
  // Splitting a long namespace list encodes it again for each namespace, too much to redo on every render.
  const own = useMemo(() => ownAlertsFilter(teamNames, buildNamespaceMatchers(namespaces)), [teamNames, namespaces]);

  // Unknown until the lookup settles, and for as long as it has failed. Owned namespaces make the
  // default scope the owners' own even without a team name.
  const listScope =
    ownershipLoading || ownershipError
      ? undefined
      : listScopeOf(exclusive, teamNames.length > 0 || namespaces.length > 0);
  const filterScope = resolveFilterScope(selectedFilter, listScope);
  // No memo needed: RTK Query serializes query args, and the client pattern is a string compared by value.
  const { requests, clientTeamPattern } = resolveAlertFilter(filterScope, own, exclusive);

  // currentData is undefined until the current scope's alerts arrive, so another scope's alerts are
  // never counted as this one's. Without a request there is no alert to ask for: nothing traces to
  // the owners.
  const {
    currentData: fetchedAlerts,
    isFetching: alertsLoading,
    error: alertsError,
    refetch: refetchAlerts,
  } = firingAlertsApi.useGetHomeFiringAlertsQuery(
    !enabled || ownershipLoading || ownershipError || requests.length === 0 ? skipToken : { requests }
  );

  const alerts = useMemo(
    () =>
      fetchedAlerts && clientTeamPattern ? keepOwnAlerts(fetchedAlerts, clientTeamPattern, namespaces) : fetchedAlerts,
    [fetchedAlerts, clientTeamPattern, namespaces]
  );

  // enabled && ... so the useAsync microtask tick doesn't report loading for gated users
  const loading = enabled && (ownershipLoading || alertsLoading);

  // Severity and timestamp are derived once per alert so the sort comparator,
  // the header's severity counts, and the rows don't recompute them.
  const { visibleAlerts, criticalCount, highCount } = useMemo(() => {
    let criticalCount = 0;
    let highCount = 0;
    const decorated = (alerts ?? []).map((alert) => {
      const level = alertSeverityLevel(alert);
      if (level === 'critical') {
        criticalCount++;
      } else if (level === 'major') {
        highCount++;
      }
      return { alert, level, rank: severityLevelRank(level), startedAt: new Date(alert.startsAt).getTime() };
    });
    // Most severe first, most recent first within the same severity
    decorated.sort((a, b) => b.rank - a.rank || b.startedAt - a.startedAt);
    // Cap the rendered rows; counts above are over every alert so the header pills stay accurate.
    return { visibleAlerts: decorated.slice(0, HOME_CARD_MAX_ITEMS), criticalCount, highCount };
  }, [alerts]);

  const canCreate = contextSrv.hasPermission(AccessControlAction.AlertingRuleCreate);
  const count = alerts?.length ?? 0;
  const hasAlerts = count > 0;

  // Built at render time, not module scope: createRelativeUrl reads config.appSubUrl on call,
  // and LinkButton emits a plain <a href> with no router to prepend the sub path for us.
  const newRuleHref = createRelativeUrl('/alerting/new/alerting');
  const viewAllHref = hasAlerts
    ? createRelativeUrl(ALERTING_PATHS.ALERT_GROUPS, { [ALERTMANAGER_NAME_QUERY_KEY]: GRAFANA_RULES_SOURCE_NAME })
    : alertListPageLink({ search: `source:${GRAFANA_RULES_SOURCE_NAME}` });

  return {
    visibleAlerts,
    count,
    criticalCount,
    highCount,
    hasAlerts,
    listScope,
    // Echoed back so the card can scope its empty message to the picked label.
    filterScope,
    enabled,
    loading,
    error: ownershipError ?? alertsError,
    // The alerts are not asked for until it is known whose they are, so a failure there is the one to retry.
    refetch: () => (ownershipError ? ownership.retry() : refetchAlerts()),
    canCreate,
    newRuleHref,
    viewAllHref,
  };
}
