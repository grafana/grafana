import { lazy, Suspense, useEffect, useRef } from 'react';
import { type Params, useParams } from 'react-router-dom-v5-compat';
import { usePrevious } from 'react-use';

import { PageLayoutType } from '@grafana/data';
import { locationService } from '@grafana/runtime';
import { UrlSyncContextProvider } from '@grafana/scenes';
import { Box } from '@grafana/ui';
import { Page } from 'app/core/components/Page/Page';
import PageLoader from 'app/core/components/PageLoader/PageLoader';
import { type GrafanaRouteComponentProps } from 'app/core/navigation/types';
import {
  DashboardBrandingFooter,
  DashboardBrandingFooterVariant,
} from 'app/features/dashboard/components/PublicDashboard/DashboardBrandingFooter';
import { DashboardPageError } from 'app/features/dashboard/containers/DashboardPageError';
import {
  type DashboardPageRouteParams,
  type DashboardPageRouteSearchParams,
} from 'app/features/dashboard/containers/types';
import { useTemplateDashboardsAvailability } from 'app/features/dashboard/dashgrid/DashboardLibrary/hooks/useTemplateDashboardsAvailability';
import { SCRIPTED_DASHBOARDS_DISABLED_MESSAGE_ID } from 'app/features/dashboard/services/DashboardLoaderSrv';
import { getDashboardSceneProfiler } from 'app/features/dashboard/services/DashboardProfiler';
import { DashboardPreviewBanner } from 'app/features/provisioning/components/Dashboards/DashboardPreviewBanner';
import { OrphanedDashboardBanner } from 'app/features/provisioning/components/Dashboards/OrphanedDashboardBanner';
import { DashboardRoutes } from 'app/types/dashboard';

import { DashboardConversionWarningBanner } from '../components/DashboardConversionWarningBanner';
import { DashboardTemplateEditBanner } from '../components/DashboardTemplateEditBanner';
import { DashboardTemplateSavedBanner } from '../components/DashboardTemplateSavedBanner';
import { DashboardTemplateUseBanner } from '../components/DashboardTemplateUseBanner';
import { ScriptedDashboardDeprecationBanner } from '../components/ScriptedDashboardDeprecationBanner';
import { ScriptedDashboardsDisabledPage } from '../components/ScriptedDashboardsDisabledPage';
import { SuggestedDashboardsBanner } from '../components/SuggestedDashboardsBanner';
import { DashboardLifecycleBanner } from '../lifecycle/DashboardLifecycleBanner';
import { DashboardPrompt } from '../saving/DashboardPrompt';
import { type DashboardScene } from '../scene/DashboardScene';
import { preserveDashboardSceneStateInLocalStorage } from '../utils/dashboardSessionState';
import { useScenesFlickeringFix } from '../utils/utils';

import { getDashboardScenePageStateManager, loadDraftOfTemplate } from './DashboardScenePageStateManager';
import { shouldHideDashboardKioskFooter } from './utils';

// Loaded on demand so the dashboard-library UI stays out of the dashboard page chunk.
const LazyTemplateDashboardModal = lazy(() =>
  import(
    /* webpackChunkName: "dashboard-library" */ 'app/features/dashboard/dashgrid/DashboardLibrary/TemplateDashboardModal'
  ).then((m) => ({ default: m.TemplateDashboardModal }))
);

function TemplateDashboardModal() {
  return (
    <Suspense fallback={null}>
      <LazyTemplateDashboardModal />
    </Suspense>
  );
}

export interface Props extends Omit<
  GrafanaRouteComponentProps<DashboardPageRouteParams, DashboardPageRouteSearchParams>,
  'match'
> {}

/** Whether `location` is a dashboard page showing a draft (pending changes). */
function opensDraft({ pathname, search }: { pathname: string; search: string }) {
  return pathname.startsWith('/d/') && new URLSearchParams(search).has('pendingChanges');
}

export function DashboardScenePage({ route, queryParams, location }: Props) {
  const params = useParams();
  const { type, slug, uid } = params;
  // Custom templates also require the dashboardtemplates:read RBAC permission (the API denies
  // listing without it), matching useTemplateDashboardsAvailability's showCustomTemplates.
  const { showCustomTemplates } = useTemplateDashboardsAvailability();
  // Used by /dashboard/provisioning/:slug/preview/* to load dashboards based on their file path in a remote repository
  // Also used by /dashboard/assistant-preview/* to load the assistant preview dashboard
  const path = params['*'];
  const prevMatch = usePrevious({ params, routeName: route.routeName });
  const stateManager = getDashboardScenePageStateManager();
  const { dashboard, isLoading, loadError } = stateManager.useState();
  // After scene migration is complete and we get rid of old dashboard we should refactor dashboardWatcher so this route reload is not need
  const routeReloadCounter = (location.state as any)?.routeReloadCounter;
  // Selects which pending changes the same dashboard previews (see pendingChangePreview.ts).
  const pendingChanges = queryParams.pendingChanges;
  const prevParams = useRef<Params<string>>(params);
  // The template shown while the draft it may have become loads.
  const keptTemplate = useRef<DashboardScene | undefined>(undefined);

  useScenesFlickeringFix();

  useEffect(() => {
    const template = keptTemplate.current;
    keptTemplate.current = undefined;
    if (route.routeName === DashboardRoutes.Normal && type === 'snapshot') {
      stateManager.loadSnapshot(slug!);
    } else {
      const options = {
        uid:
          (route.routeName === DashboardRoutes.Provisioning || route.routeName === DashboardRoutes.AssistantPreview
            ? path
            : uid) ?? '',
        type,
        slug,
        route: route.routeName as DashboardRoutes,
        urlFolderUid: queryParams.folderUid,
        dashboardTemplateUid: queryParams.dashboardTemplateUid,
        editTemplate: queryParams.editTemplate === true,
      };
      if (template && stateManager.state.dashboard === template) {
        loadDraftOfTemplate(stateManager, template, options);
      } else {
        stateManager.loadDashboard(options);
      }
    }

    return () => {
      getDashboardSceneProfiler().cancelProfile();
      preserveDashboardSceneStateInLocalStorage(locationService.getSearch(), uid);
      if (route.routeName === DashboardRoutes.Template && opensDraft(locationService.getLocation())) {
        keptTemplate.current = stateManager.state.dashboard;
      } else {
        stateManager.clearState();
      }
      stateManager.resetActiveManager();
    };

    // removing slug and path (which has slug in it) from dependencies to prevent unmount when data links reference
    //  the same dashboard with no slug in url
    // queryParams.path is used by template dashboards to identify the dashboard file; changing it means a new template was selected
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    stateManager,
    uid,
    route.routeName,
    queryParams.folderUid,
    routeReloadCounter,
    type,
    queryParams.path,
    queryParams.gnetId,
    queryParams.dashboardTemplateUid,
    queryParams.editTemplate,
    pendingChanges,
  ]);

  useEffect(() => {
    // This use effect corrects URL without refresh when navigating to the same dashboard
    //  using data link that has no slug in url
    if (route.routeName === DashboardRoutes.Normal) {
      // correct URL only when there are no new slug
      // if slug is defined and incorrect it will be corrected in stateManager
      if (uid === prevParams.current.uid && prevParams.current.slug && !slug) {
        const correctedUrl = `/d/${uid}/${prevParams.current.slug}`;
        locationService.replace({
          ...locationService.getLocation(),
          pathname: correctedUrl,
        });
      }
    }

    return () => {
      prevParams.current = { uid, slug: !slug ? prevParams.current.slug : slug };
    };
  }, [route, slug, type, uid]);

  if (!dashboard) {
    if (loadError?.messageId === SCRIPTED_DASHBOARDS_DISABLED_MESSAGE_ID) {
      return <ScriptedDashboardsDisabledPage />;
    }

    return loadError ? (
      <DashboardPageError
        error={loadError}
        type={type}
        isProvisioned={route.routeName === DashboardRoutes.Provisioning}
      />
    ) : (
      <Page navId="dashboards/browse" layout={PageLayoutType.Canvas} data-testid={'dashboard-scene-page'}>
        <Box paddingY={4} display="flex" direction="column" alignItems="center">
          {isLoading && <PageLoader />}
        </Box>
      </Page>
    );
  }

  // Do not render anything when transitioning from one dashboard to another
  // A bit tricky for transition to or from Home dashboard that does not have a uid in the url (but could have it in the dashboard model)
  // if prevMatch is undefined we are going from normal route to home route or vice versa
  // A template that opens as a draft stays: it may be the draft (see loadDraftOfTemplate).
  const templateToDraft = prevMatch?.routeName === DashboardRoutes.Template && opensDraft(location);
  if (type !== 'snapshot' && !templateToDraft && (!prevMatch || uid !== prevMatch?.params.uid)) {
    console.log('skipping rendering');
    return null;
  }

  // `locationSearchToObject()` parses `?kiosk` as `true` (boolean param). Some clients can emit `?kiosk=`, which parses as ''.
  const isKioskMode = queryParams.kiosk === '1' || queryParams.kiosk === true || queryParams.kiosk === '';
  const hideFooter = shouldHideDashboardKioskFooter(queryParams.hideLogo);

  return (
    <UrlSyncContextProvider scene={dashboard} updateUrlOnInit={true} createBrowserHistorySteps={true}>
      <DashboardPreviewBanner
        queryParams={queryParams}
        route={route.routeName}
        slug={slug}
        path={path}
        dashboard={dashboard}
      />
      <DashboardConversionWarningBanner dashboard={dashboard} />
      <ScriptedDashboardDeprecationBanner isScripted={type === 'script'} />
      <OrphanedDashboardBanner dashboard={dashboard} />
      <SuggestedDashboardsBanner route={route.routeName} dashboard={dashboard} />
      <DashboardTemplateSavedBanner />
      <DashboardTemplateUseBanner dashboard={dashboard} />
      <DashboardTemplateEditBanner dashboard={dashboard} />
      <DashboardLifecycleBanner dashboard={dashboard} />
      <dashboard.Component model={dashboard} key={dashboard.state.key} />
      <DashboardPrompt dashboard={dashboard} />
      {showCustomTemplates && <TemplateDashboardModal />}
      <DashboardBrandingFooter
        variant={DashboardBrandingFooterVariant.Kiosk}
        paddingX={2}
        useMinHeight={true}
        hide={!isKioskMode || hideFooter}
      />
    </UrlSyncContextProvider>
  );
}

export default DashboardScenePage;
