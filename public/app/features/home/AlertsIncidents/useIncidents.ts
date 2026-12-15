import { skipToken } from '@reduxjs/toolkit/query';
import { useMemo } from 'react';
import { useAsyncRetry } from 'react-use';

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

import { teamLabelRegex, tolerantTeamsPattern } from '../teamScope/teamLabel';
import { type TeamScope } from '../teamScope/teamScope';

import { HOME_CARD_MAX_ITEMS } from './constants';
import { type FilterSelection, listScopeOf, resolveFilterScope } from './filterSelection';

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
 * scope fetches every active incident. Under team scope the list holds only the incidents a team
 * label ties to the owners, whatever the selection.
 */
export function useIncidents(selectedFilter: FilterSelection, teamScope: TeamScope) {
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

  // Which incidents to ask for depends on the team scope, and under it on the labels that tie an
  // incident to the owners: the list waits for both.
  const owners = available && teamScope.status === 'on' ? teamScope.owners : null;
  const teamNames = useAsyncRetry(async () => (owners ? owners.teamNames() : NO_TEAMS), [owners]);
  // The same request the filter dropdown lists its options from.
  const labels = incidentsApi.useGetIncidentFilterOptionsQuery(owners ? { pluginId } : skipToken);
  const ownLabels = useMemo(
    () => ownTeamLabels(labels.data ?? NO_LABELS, teamNames.value ?? NO_TEAMS),
    [labels.data, teamNames.value]
  );
  const scopeLoading =
    available && (teamScope.status === 'pending' || (owners !== null && (teamNames.loading || labels.isLoading)));
  // A retry keeps the failure it retries until it settles.
  const namesError = owners !== null && !scopeLoading && teamNames.error !== undefined;
  const labelsError = owners !== null && !scopeLoading && isLoadError(labels.error);
  const scopeError = namesError || labelsError;
  // Unknown until the owners' labels are, and for as long as they could not be read.
  const listScope = scopeLoading || scopeError ? undefined : listScopeOf(owners !== null, ownLabels.length > 0);

  const filterScope = resolveFilterScope(selectedFilter, listScope);
  // Incident label fields are keyed by slug.
  const filter =
    filterScope.kind === 'label' ? { slug: filterScope.label.key, value: filterScope.label.value } : undefined;

  // Skipped until the plugin probe confirms availability, so the hook can run unconditionally
  // in callers that render even when incidents are unavailable. Skipped as well while no team label
  // names one of the owners: there is then no incident of theirs to ask for.
  const skip = pluginLoading || !available || scopeLoading || scopeError || listScope === 'nothing-owned';
  // currentData is undefined only until the current filter's list arrives, so a filter switch
  // shows the skeleton while a homepage revisit (refetchOnMountOrArgChange) shows the cached list.
  const { currentData, isFetching, error, refetch } = incidentsApi.useGetActiveIncidentsQuery(
    skip ? skipToken : { pluginId, filter, anyOf: owners ? ownLabels : undefined },
    {
      refetchOnMountOrArgChange: true,
    }
  );
  const incidents = useMemo(() => currentData?.incidents ?? [], [currentData]);
  // True when the server truncated the result at the query limit, i.e. the real total exceeds count.
  const hasMore = currentData?.hasMore ?? false;

  const loading = pluginLoading || scopeLoading || (isFetching && currentData === undefined);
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
    listScope,
    enabled: pluginLoading ? undefined : available,
    loading,
    error: scopeError || isLoadError(error),
    // The incidents are not asked for until the labels that tie them to the owners are known, so a
    // failure there is the one to retry.
    refetch: () => {
      if (namesError) {
        teamNames.retry();
      } else if (labelsError) {
        labels.refetch();
      } else {
        refetch();
      }
    },
  };
}
