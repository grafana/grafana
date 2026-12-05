import { Suspense, useEffect, useRef } from 'react';

import { OrgRole, PluginExtensionPoints } from '@grafana/data';
import { renderLimitedComponents, usePluginComponents } from '@grafana/runtime';
import { ErrorBoundaryAlert, Stack } from '@grafana/ui';
import { SETUPGUIDE_APP_ID } from 'app/core/appPluginIds';
import { useStoredString } from 'app/core/hooks/useStored';
import { contextSrv } from 'app/core/services/context_srv';

import { AlertIncidentTabs, type AlertIncidentSwitchHandle } from './AlertsIncidents/AlertIncidentTabs';
import { ALERTS_FILTER_STORAGE_KEY, INCIDENTS_FILTER_STORAGE_KEY } from './AlertsIncidents/filterSelection';
import { useFiringAlerts } from './AlertsIncidents/useFiringAlerts';
import { useIncidents } from './AlertsIncidents/useIncidents';
import { AssistantInputSlot } from './AssistantInputSlot';
import { DashboardTabs } from './DashboardTabs/DashboardTabs';
import { HeaderActions } from './HeaderActions';
import { HomeGrid } from './HomeGrid';
import { HomePageFrame } from './HomePageFrame';
import { Overview } from './Overview/Overview';
import { Recommendations } from './Recommendations/Recommendations';
import { homepageViewed } from './analytics/main';
import { ViewedTeamPicker } from './teamScope/ViewedTeamPicker';
import { TeamScopeProvider, useResolveTeamScope } from './teamScope/teamScope';
import { useHomepageSolutions } from './useHomepageSolutions';

/**
 * Each section owns its loading state, so the shell paints at once. The setup-guide sections come last: arriving
 * late moves nothing above them.
 */
export default function HomePage() {
  // On a stack with a Knowledge Graph the homepage keeps to what the viewer's teams own. Resolved
  // once, here: the hooks below take the scope, and what the page renders reads it from context.
  const teamScope = useResolveTeamScope();
  const solutions = useHomepageSolutions(teamScope);
  // Onboarding for org members; anonymous or no-org users can't act on it, so skip the sections and their probes.
  const showSolutions = contextSrv.isSignedIn && contextSrv.user.orgRole !== OrgRole.None;

  const { components: extraComponents } = usePluginComponents({
    extensionPointId: PluginExtensionPoints.HomepageExtra,
  });

  // Persisted filter scopes, one per view; each also drives that view's header pill.
  const [alertsFilter, setAlertsFilter] = useStoredString(ALERTS_FILTER_STORAGE_KEY, '');
  const [incidentsFilter, setIncidentsFilter] = useStoredString(INCIDENTS_FILTER_STORAGE_KEY, '');
  const alertsData = useFiringAlerts(alertsFilter, teamScope);
  const incidentsData = useIncidents(incidentsFilter, teamScope);
  const alertIncidentRef = useRef<AlertIncidentSwitchHandle | null>(null);

  // Once per mount, StrictMode replays included. HomeRoute mounts this only when the unified homepage renders.
  const hasTrackedView = useRef(false);
  useEffect(() => {
    if (!hasTrackedView.current) {
      hasTrackedView.current = true;
      homepageViewed();
    }
  }, []);

  return (
    <TeamScopeProvider value={teamScope}>
      <HomePageFrame
        actions={
          <>
            <ViewedTeamPicker />
            <HeaderActions alertsData={alertsData} incidentsData={incidentsData} alertIncidentRef={alertIncidentRef} />
          </>
        }
      >
        <Stack direction="column" gap={2}>
          <AssistantInputSlot />

          <HomeGrid columns={2} gap={2}>
            <ErrorBoundaryAlert boundaryName="home-dashboard-tabs">
              <DashboardTabs />
            </ErrorBoundaryAlert>
            <ErrorBoundaryAlert boundaryName="home-alerts-incidents">
              <AlertIncidentTabs
                alertsData={alertsData}
                incidentsData={incidentsData}
                alertsFilter={alertsFilter}
                onAlertsFilterChange={setAlertsFilter}
                incidentsFilter={incidentsFilter}
                onIncidentsFilterChange={setIncidentsFilter}
                switchRef={alertIncidentRef}
              />
            </ErrorBoundaryAlert>
          </HomeGrid>

          {showSolutions && (
            <>
              <ErrorBoundaryAlert boundaryName="home-recommendations">
                <Recommendations solutions={solutions} />
              </ErrorBoundaryAlert>
              <ErrorBoundaryAlert boundaryName="home-overview">
                <Overview solutions={solutions.overview} />
              </ErrorBoundaryAlert>
            </>
          )}

          {/* SetupGuide injects assorted sections for Cloud users. */}
          <Suspense fallback={null}>
            {renderLimitedComponents({ props: {}, components: extraComponents, pluginId: SETUPGUIDE_APP_ID })}
          </Suspense>
        </Stack>
      </HomePageFrame>
    </TeamScopeProvider>
  );
}
