import { skipToken } from '@reduxjs/toolkit/query';
import { useMemo } from 'react';
import { useAsync } from 'react-use';

import { isFetchError } from '@grafana/runtime';
import { useFlagGrafanaMultiTenantHomepage } from '@grafana/runtime/internal';
import {
  type IncidentFieldFilter,
  type IncidentFilterOption,
  incidentsApi,
} from 'app/features/alerting/unified/api/incidentsApi';
import { createBridgeURL } from 'app/features/alerting/unified/components/PluginBridge';
import { canAccessPluginPage, usePluginBridge } from 'app/features/alerting/unified/hooks/usePluginBridge';
import { SupportedPlugin } from 'app/features/alerting/unified/types/pluginBridges';

import { ownTeamNames } from '../ownedScope';
import { teamLabelRegex, tolerantTeamsPattern } from '../teamLabel';
import { useTeamScope } from '../useTeamScope';
import { useViewedTeam } from '../useViewedTeam';

import { HOME_CARD_MAX_ITEMS } from './constants';
import { type FilterSelection, resolveFilterScope } from './filterSelection';

export type IncidentsData = ReturnType<typeof useIncidents>;

// The incident labels that name the team an incident belongs to.
const TEAM_LABEL_SLUGS = ['team', 'team_name'];

// Stable empty lists, so the memo reading them does not rerun on every render.
const NO_TEAMS: string[] = [];
const NO_LABELS: IncidentFilterOption[] = [];

/**
 * The values of the org's team labels that name one of `teamNames`, under any labeling
 * convention: what ties an incident to those teams.
 */
function ownTeamLabels(labels: IncidentFilterOption[], teamNames: string[]): IncidentFieldFilter[] {
  const pattern = tolerantTeamsPattern(teamNames);
  if (pattern === null) {
    return [];
  }
  const names = teamLabelRegex(pattern);
  return labels
    .filter(({ slug, value }) => TEAM_LABEL_SLUGS.includes(slug) && names.test(value))
    .map(({ slug, value }) => ({ slug, value }));
}

// A 404 from the Incident backend means this org has no incident record yet (plugin installed but not
// onboarded, or no incident ever created): that's nothing to list, not a failure. Every other error
// (401/403/5xx/network) is genuine and surfaced to the user.
function isLoadError(error: unknown): boolean {
  return !!error && !(isFetchError(error) && error.status === 404);
}

/**
 * All data fetching and derived state for the homepage Active incidents view.
 *
 * When `selectedFilter` names a label value, incidents are filtered to that value; the default
 * scope fetches every active incident. While the homepage keeps to teams the list holds only the
 * incidents a team label ties to the viewer's teams, whatever the selection.
 */
export function useIncidents(selectedFilter: FilterSelection = '') {
  const { installed, loading: probeLoading, settings } = usePluginBridge(SupportedPlugin.Irm);
  // IRM's incidents API is reached through the legacy /api/plugins resources path only; the gate goes
  // once the frontend calls the /apis app resources route instead.
  const unavailable = useFlagGrafanaMultiTenantHomepage();
  const pluginLoading = !unavailable && probeLoading;
  const available = !unavailable && !!installed;
  const pluginId = SupportedPlugin.Irm;

  // Gate incident links like DeclareIncidentButton/InstanceDetailsDrawerTitle do: a user without
  // access to the plugin's incidents page sees titles as plain text, not links that 403 on click.
  const canAccess = settings ? canAccessPluginPage(settings, createBridgeURL(pluginId, '/incidents')) : false;
  // canDeclare gates on the plugin's /incidents/declare write include; the button itself deep-links to
  // /incidents?declare=new (IRM's declare flow), and canAccessPluginPage ignores the query string.
  const canDeclare = settings ? canAccessPluginPage(settings, createBridgeURL(pluginId, '/incidents/declare')) : false;

  // Not known at first, and it decides which incidents to ask for: the list waits for it.
  const teamScope = useTeamScope();
  const ownedOnly = teamScope === true;
  const viewedTeam = useViewedTeam();
  const scoped = available && ownedOnly;
  const { value: teamNames = NO_TEAMS, loading: teamNamesLoading } = useAsync(
    async () => (scoped ? ownTeamNames(viewedTeam) : NO_TEAMS),
    [scoped, viewedTeam]
  );
  // The same request the filter dropdown lists its options from.
  const labels = incidentsApi.useGetIncidentFilterOptionsQuery(scoped ? { pluginId } : skipToken);
  const ownLabels = useMemo(() => ownTeamLabels(labels.data ?? NO_LABELS, teamNames), [labels.data, teamNames]);
  const hasOwnScope = ownLabels.length > 0;
  const ownScopeLoading =
    available && (teamScope === undefined || (ownedOnly && (teamNamesLoading || labels.isLoading)));
  const labelsError = scoped && isLoadError(labels.error);

  const filterScope = resolveFilterScope(selectedFilter);
  // Incident label fields are keyed by slug.
  const filter =
    filterScope.kind === 'label' ? { slug: filterScope.label.key, value: filterScope.label.value } : undefined;

  // Skipped until the plugin probe confirms availability, so the hook can run unconditionally
  // in callers that render even when incidents are unavailable. Skipped as well while no team label
  // names a team of the viewer's: there is then no incident of theirs to ask for.
  const skip = pluginLoading || !available || ownScopeLoading || (ownedOnly && !hasOwnScope);
  // currentData is undefined only until the current filter's list arrives, so a filter switch
  // shows the skeleton while a homepage revisit (refetchOnMountOrArgChange) shows the cached list.
  const { currentData, isFetching, error, refetch } = incidentsApi.useGetActiveIncidentsQuery(
    skip ? skipToken : { pluginId, filter, anyOf: ownedOnly ? ownLabels : undefined },
    {
      refetchOnMountOrArgChange: true,
    }
  );
  const incidents = useMemo(() => currentData?.incidents ?? [], [currentData]);
  // True when the server truncated the result at the query limit, i.e. the real total exceeds count.
  const hasMore = currentData?.hasMore ?? false;

  const loading = pluginLoading || ownScopeLoading || (isFetching && currentData === undefined);
  const count = incidents.length;

  // Most recent incidents first; capped client-side.
  const displayed = useMemo(
    () =>
      [...incidents]
        .sort((a, b) => new Date(b.createdTime).getTime() - new Date(a.createdTime).getTime())
        .slice(0, HOME_CARD_MAX_ITEMS),
    [incidents]
  );

  return {
    pluginId,
    canAccess,
    canDeclare,
    displayed,
    count,
    hasMore,
    // Echoed back so the card can scope its empty message to the picked value.
    filterScope,
    ownedOnly,
    hasOwnScope,
    ownScopeLoading,
    enabled: pluginLoading ? undefined : available,
    loading,
    error: labelsError || isLoadError(error),
    // The incidents are not asked for until their team labels are known, so a failure there is the one to retry.
    refetch: () => (labelsError ? labels.refetch() : refetch()),
  };
}
