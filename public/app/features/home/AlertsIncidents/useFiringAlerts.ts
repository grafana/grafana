import { skipToken } from '@reduxjs/toolkit/query';
import { useMemo } from 'react';
import { useAsync } from 'react-use';

import { escapeRegex } from '@grafana/data';
import { getBackendSrv } from '@grafana/runtime';
import { useFlagGrafanaMultiTenantHomepage } from '@grafana/runtime/internal';
import { contextSrv } from 'app/core/services/context_srv';
import { canonicalSeverity } from 'app/features/alerting/unified/triage/scene/filters/severity';
import { matcherToMatcherField } from 'app/features/alerting/unified/utils/alertmanager';
import { ALERTMANAGER_NAME_QUERY_KEY, GRAFANA_RULES_SOURCE_NAME } from 'app/features/alerting/unified/utils/constants';
import { encodeMatcher } from 'app/features/alerting/unified/utils/matchers';
import { ALERTING_PATHS, alertListPageLink } from 'app/features/alerting/unified/utils/navigation';
import { createRelativeUrl } from 'app/features/alerting/unified/utils/url';
import { type AlertmanagerAlert, type Matcher } from 'app/plugins/datasource/alertmanager/types';
import { AccessControlAction } from 'app/types/accessControl';
import { type Team } from 'app/types/teams';

import { ownedNamespaces, ownTeamNames } from '../ownedScope';
import { teamLabelRegex, tolerantTeamsPattern } from '../teamLabel';
import { useTeamScope } from '../useTeamScope';
import { useViewedTeam } from '../useViewedTeam';

import { HOME_CARD_MAX_ITEMS } from './constants';
import { type FilterScope, type FilterSelection, resolveFilterScope } from './filterSelection';
import { firingAlertsApi } from './firingAlertsApi';
import { severityLevelRank } from './severity';

/** Canonical severity level for an alert, tolerant of a missing severity label so the card never crashes. */
function alertSeverityLevel(alert: AlertmanagerAlert) {
  return canonicalSeverity(alert.labels.severity ?? '');
}

// Alertmanager takes matchers only in the query string. A matcher of up to this many encoded
// characters keeps the request line well under proxy limits like nginx's 8 KiB default.
const MAX_SERVER_FILTER_LENGTH = 4096;

function fitsRequestLine(matcher: Matcher): boolean {
  return encodeURIComponent(encodeMatcher(matcherToMatcherField(matcher))).length <= MAX_SERVER_FILTER_LENGTH;
}

/**
 * Each entry of `requests` is the matchers of one request, and the alerts shown are the ones any
 * of them returns. `clientTeamPattern`, when set, is matched against each fetched alert's team label.
 */
type AlertFilter = { requests: Matcher[][]; clientTeamPattern?: string };

// One request without a matcher: every firing alert.
const EVERY_ALERT: Matcher[][] = [[]];

// Alertmanager ANDs the matchers of a request, so matchers that widen each other each go in a
// request of their own. With nothing to match, the one request is for every alert.
function requestPerMatcher(matchers: Matcher[]): Matcher[][] {
  return matchers.length > 0 ? matchers.map((matcher) => [matcher]) : EVERY_ALERT;
}

/**
 * One regex matcher for the namespaces the user's teams own, split wherever it would outgrow the
 * request line: fetching every alert to filter in the browser is megabytes on a large stack.
 */
function buildNamespaceMatchers(namespaces: string[]): Matcher[] {
  const toMatcher = (names: string[]): Matcher => ({
    name: 'namespace',
    value: names.map(escapeRegex).join('|'),
    isRegex: true,
    isEqual: true,
  });
  const matchers: Matcher[] = [];
  let chunk: string[] = [];
  for (const namespace of namespaces) {
    if (chunk.length > 0 && !fitsRequestLine(toMatcher([...chunk, namespace]))) {
      matchers.push(toMatcher(chunk));
      chunk = [];
    }
    chunk.push(namespace);
  }
  return chunk.length > 0 ? [...matchers, toMatcher(chunk)] : matchers;
}

// No request at all: no alert can be the user's own.
const NO_ALERTS: Matcher[][] = [];

/**
 * The user's own alerts: those labelled with one of their teams, and those in a namespace their
 * teams own. With neither to match by that is every alert, unless `ownedOnly`: then it is none.
 */
function buildOwnScopeFilter(teamNames: string[], namespaceMatchers: Matcher[], ownedOnly: boolean): AlertFilter {
  const pattern = tolerantTeamsPattern(teamNames);
  if (pattern === null) {
    return {
      requests: ownedOnly && namespaceMatchers.length === 0 ? NO_ALERTS : requestPerMatcher(namespaceMatchers),
    };
  }
  // (?i) (a Go RE2 inline flag): the label's casing is as unpredictable as its separators.
  const teamMatcher = { name: 'team', value: `(?i)${pattern}`, isRegex: true, isEqual: true };
  // Past the limit the own-teams filter runs in the browser, on a request for every alert; that
  // request already holds the alerts in owned namespaces.
  return fitsRequestLine(teamMatcher)
    ? { requests: requestPerMatcher([teamMatcher, ...namespaceMatchers]) }
    : { requests: EVERY_ALERT, clientTeamPattern: pattern };
}

/**
 * How to filter for the current dropdown selection:
 * an explicit "All" pick means no filter at all, a picked label wins next,
 * and with no selection we fall back to the user's own teams and the namespaces
 * those teams own, when they have any. With `ownedOnly` no selection reaches past the user's own
 * alerts: "All" is those, and a picked label narrows them.
 */
function resolveAlertFilter(
  scope: FilterScope,
  userTeamNames: string[],
  namespaceMatchers: Matcher[],
  ownedOnly: boolean
): AlertFilter {
  // The `team` alert label is free-form — typically some slugged or re-cased variant
  // of the Grafana team name — so the own-teams default matches tolerantly.
  const own = () => buildOwnScopeFilter(userTeamNames, namespaceMatchers, ownedOnly);
  switch (scope.kind) {
    case 'all':
      return ownedOnly ? own() : { requests: EVERY_ALERT };
    case 'label': {
      // Picks are labels set on real rules, so they're matched exactly.
      const picked = { name: scope.label.key, value: scope.label.value, isRegex: false, isEqual: true };
      if (!ownedOnly) {
        return { requests: [[picked]] };
      }
      // Alertmanager ANDs the matchers of a request, so the pick joins each request for the user's own.
      const { requests, clientTeamPattern } = own();
      return { requests: requests.map((matchers) => [...matchers, picked]), clientTeamPattern };
    }
    case 'default':
      return own();
  }
}

export type FiringAlertsData = ReturnType<typeof useFiringAlerts>;

// Stable empty lists, so the memos reading the owned scope do not rerun on every render.
const NO_NAMESPACES: string[] = [];
const NO_TEAMS: string[] = [];

/**
 * All data fetching and derived state for the homepage Firing alerts view.
 *
 * When `selectedFilter` names a label (from the filter dropdown) it overrides the default
 * filter of the user's own teams.
 */
export function useFiringAlerts(selectedFilter: FilterSelection = '') {
  // The hook gates its own fetching so it's safe to call unconditionally, e.g. from the tabs component
  // when only incidents are available. Alert instances (/api/alertmanager) and user teams (/api/user/teams)
  // have no /apis equivalent yet, so on a multi-tenant stack the view has nothing to show and is hidden
  // like a missing plugin.
  const multiTenant = useFlagGrafanaMultiTenantHomepage();
  const enabled = !multiTenant && contextSrv.hasPermission(AccessControlAction.AlertingInstanceRead);

  // While the homepage keeps to teams, the list holds only the alerts that trace to the user's
  // teams. That is not known at first, and decides whose alerts to ask for: the list waits for it.
  const teamScope = useTeamScope();
  const scopeKnown = teamScope !== undefined;
  const ownedOnly = teamScope === true;
  const viewedTeam = useViewedTeam();

  // Fetched once per viewed team: teams change at login granularity. A failed fetch toasts like any other
  // API error and leaves the names undefined, so the view falls back to all org alerts unfiltered.
  const shouldLoadTeams = enabled && contextSrv.isSignedIn;

  const { value: teamNames = NO_TEAMS, loading: teamsLoading } = useAsync(async (): Promise<string[]> => {
    if (!shouldLoadTeams) {
      return NO_TEAMS;
    }
    // Viewed as a team, the list is that team's: its names stand in for the user's own teams.
    if (viewedTeam !== '') {
      return ownTeamNames(viewedTeam);
    }
    const result = await getBackendSrv().get<Team[]>('/api/user/teams');
    // A proxy may answer 200 with an HTML page; don't let the row mapping crash on it.
    return Array.isArray(result) ? result.map((team) => team.name) : NO_TEAMS;
  }, [shouldLoadTeams, viewedTeam]);

  // Namespaces the viewed team owns, or the user's teams, per the Knowledge Graph; none on a stack without one.
  const { value: namespaces = NO_NAMESPACES, loading: namespacesLoading } = useAsync(
    async () => (enabled ? ownedNamespaces(viewedTeam) : NO_NAMESPACES),
    [enabled, viewedTeam]
  );
  // Splitting a long list encodes it again for each namespace, too much to redo on every render.
  const namespaceMatchers = useMemo(() => buildNamespaceMatchers(namespaces), [namespaces]);

  // Owned namespaces make the default scope the user's own even without a Grafana team.
  const hasOwnScope = teamNames.length > 0 || namespaces.length > 0;
  // Whether the default scope is the user's own is unknown until both lookups settle.
  const ownScopeLoading = !scopeKnown || teamsLoading || namespacesLoading;

  const filterScope = resolveFilterScope(selectedFilter);
  // No memo needed: RTK Query serializes query args, and the client pattern is a string compared by value.
  const { requests, clientTeamPattern } = resolveAlertFilter(filterScope, teamNames, namespaceMatchers, ownedOnly);
  // The default scope needs the owned namespaces before its requests can be built; on an owned-only
  // list every scope does.
  const filterLoading =
    !scopeKnown || teamsLoading || ((ownedOnly || filterScope.kind === 'default') && namespacesLoading);

  // currentData is undefined until the current scope's alerts arrive, so another scope's alerts are
  // never counted as this one's. Without a request there is no alert to ask for: nothing traces to
  // the user's teams.
  const {
    currentData: fetchedAlerts,
    isFetching: alertsLoading,
    error,
    refetch,
  } = firingAlertsApi.useGetHomeFiringAlertsQuery(
    !enabled || filterLoading || requests.length === 0 ? skipToken : { requests }
  );

  const alerts = useMemo(() => {
    if (!fetchedAlerts || !clientTeamPattern) {
      return fetchedAlerts;
    }
    const teamRegex = teamLabelRegex(clientTeamPattern);
    // The request for every alert returns the ones in owned namespaces too, so they are kept here.
    const owned = new Set(namespaces);
    return fetchedAlerts.filter(
      (alert) => teamRegex.test(alert.labels.team ?? '') || owned.has(alert.labels.namespace ?? '')
    );
  }, [fetchedAlerts, clientTeamPattern, namespaces]);

  // enabled && ... so the useAsync microtask tick doesn't report loading for gated users
  const loading = enabled && (filterLoading || alertsLoading);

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
    hasOwnScope,
    ownScopeLoading: enabled && ownScopeLoading,
    ownedOnly,
    // Echoed back so the card can scope its empty message to the picked label.
    filterScope,
    enabled,
    loading,
    error,
    refetch,
    canCreate,
    newRuleHref,
    viewAllHref,
  };
}
