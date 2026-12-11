import { css } from '@emotion/css';
import * as React from 'react';
import { useLocation } from 'react-router-dom-v5-compat';
import { useMedia } from 'react-use';

import { type GrafanaTheme2, type NavModelItem } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { useFlagGrafanaPluginCatalogDocs } from '@grafana/runtime/internal';
import { Alert, Box, Stack, TabContent, TextLink, useStyles2 } from '@grafana/ui';
import { Page } from 'app/core/components/Page/Page';
import { AppNotificationSeverity } from 'app/types/appNotifications';

import { docsTabAvailable } from '../analytics/main';
import { Loader } from '../components/Loader';
import { PluginDetailsBody } from '../components/PluginDetailsBody';
import { PluginDetailsDisabledError } from '../components/PluginDetailsDisabledError';
import { PluginDetailsPanel } from '../components/PluginDetailsPanel';
import { PluginDetailsSignature } from '../components/PluginDetailsSignature';
import { useDocsVersion } from '../hooks/useDocsVersion';
import { usePluginDetailsTabs } from '../hooks/usePluginDetailsTabs';
import { usePluginPageExtensions } from '../hooks/usePluginPageExtensions';
import { useGetSingle, useFetchStatus, useFetchDetailsStatus, useGetPluginInsights } from '../state/hooks';
import { PluginTabIds } from '../types';

import { PluginDetailsCanvasExternalizationNotice } from './PluginDetailsCanvasExternalizationNotice';
import { PluginDetailsDeprecatedWarning } from './PluginDetailsDeprecatedWarning';
import { PluginDocsProvider } from './PluginDocs/PluginDocsContext';
import { PluginDocsNavBox } from './PluginDocs/PluginDocsNav';
import { getDocsEventBase, takePendingDocsSource } from './PluginDocs/tracking';

export type Props = {
  // The ID of the plugin
  pluginId: string;
  // The navigation ID used for displaying the sidebar navigation
  navId?: string;
  // Can be used to customise the title & subtitle for the not found page
  notFoundNavModel?: NavModelItem;
  // Can be used to customise the content shown when a plugin with the given ID cannot be found
  notFoundComponent?: React.ReactElement;
};

export function PluginDetailsPage({
  pluginId,
  navId = 'plugins',
  notFoundComponent = <NotFoundPlugin />,
  notFoundNavModel,
}: Props) {
  const location = useLocation();
  const notFoundModel = notFoundNavModel ?? {
    text: t('plugins.plugin-details-page.not-found-model.text.unknown-plugin', 'Unknown plugin'),
    subTitle: t(
      'plugins.plugin-details-page.not-found-model.subTitle.requested-belong-plugin',
      'The requested ID does not belong to any plugin'
    ),
    active: true,
  };
  const queryParams = new URLSearchParams(location.search);
  const plugin = useGetSingle(pluginId); // fetches the plugin settings for this Grafana instance
  useGetPluginInsights(pluginId, plugin?.isInstalled ? plugin?.installedVersion : plugin?.latestVersion);

  const isNarrowScreen = useMedia('(max-width: 600px)');
  const {
    navModel,
    activePageId,
    loading: isLoadingTabs,
  } = usePluginDetailsTabs(plugin, queryParams.get('page'), isNarrowScreen);
  const { actions, info, subtitle } = usePluginPageExtensions(plugin, activePageId);
  const isCatalogDocsEnabled = useFlagGrafanaPluginCatalogDocs();
  const docsVersion = useDocsVersion(plugin);
  const docsTabItem = navModel.children?.find((tab) => tab.id === PluginTabIds.DOCUMENTATION);
  const docsTabReportedFor = React.useRef<string | undefined>(undefined);

  React.useEffect(() => {
    docsTabReportedFor.current = undefined;
  }, [pluginId]);

  React.useEffect(() => {
    if (!plugin || !docsVersion || !docsTabItem || isLoadingTabs || docsTabReportedFor.current === plugin.id) {
      return;
    }
    docsTabReportedFor.current = plugin.id;
    docsTabAvailable({
      ...getDocsEventBase(plugin, docsVersion.version),
      active_tab: activePageId,
      kind: docsVersion.kind === 'newer-only' ? 'newer_only' : 'docs',
    });
  }, [plugin, docsVersion, docsTabItem, isLoadingTabs, activePageId]);

  // a click that left the tab before its page rendered must not label a later page view
  React.useEffect(() => {
    if (activePageId !== PluginTabIds.DOCUMENTATION) {
      takePendingDocsSource();
    }
  }, [activePageId]);
  const { isLoading: isFetchLoading } = useFetchStatus();
  const { isLoading: isFetchDetailsLoading } = useFetchDetailsStatus();
  const styles = useStyles2(getStyles);

  // Gate on `!plugin?.details` so post-action refetches (e.g. fetchDetails after install) keep
  // the page mounted — otherwise the "Refresh the page" notice in PluginActions is lost. Initial
  // fetches still hit the loader because tabs read from plugin.details and would flash empty.
  if (isFetchLoading || (isFetchDetailsLoading && !plugin?.details)) {
    return (
      <Page
        navId={navId}
        pageNav={{
          text: '',
          active: true,
        }}
      >
        <Loader />
      </Page>
    );
  }

  if (!plugin) {
    return (
      <Page navId={navId} pageNav={notFoundModel}>
        {notFoundComponent}
      </Page>
    );
  }

  const isDocsPage = activePageId === PluginTabIds.DOCUMENTATION && isCatalogDocsEnabled && Boolean(docsVersion);
  const docsViewerVersion = isDocsPage && docsVersion?.kind === 'docs' ? docsVersion.version : undefined;
  const docsTab = docsTabItem?.url
    ? { url: docsTabItem.url, active: isDocsPage, hasInAppDocs: docsVersion?.kind === 'docs' }
    : undefined;

  const body = (
    <Stack gap={4} justifyContent="space-between" direction={{ xs: 'column-reverse', sm: 'row' }}>
      <Page.Contents>
        <TabContent className={styles.tabContent}>
          <PluginDetailsSignature plugin={plugin} className={styles.alert} />
          <PluginDetailsDisabledError plugin={plugin} className={styles.alert} />
          <PluginDetailsDeprecatedWarning plugin={plugin} className={styles.alert} />
          <PluginDetailsCanvasExternalizationNotice plugin={plugin} className={styles.alert} />
          <PluginDetailsBody
            queryParams={Object.fromEntries(queryParams)}
            plugin={plugin}
            pageId={activePageId}
            info={info}
            showDetails={isNarrowScreen}
            docsTab={docsTab}
          />
        </TabContent>
      </Page.Contents>
      {!isNarrowScreen &&
        (docsViewerVersion ? (
          <div className={styles.docsNav}>
            <PluginDocsNavBox />
          </div>
        ) : (
          <PluginDetailsPanel pluginExtentionsInfo={info} plugin={plugin} docsTab={docsTab} />
        ))}
    </Stack>
  );

  return (
    <Page navId={navId} pageNav={navModel} actions={actions} subTitle={subtitle}>
      {docsViewerVersion ? (
        <PluginDocsProvider
          pluginId={plugin.id}
          version={docsViewerVersion}
          isInstalled={plugin.isInstalled && Boolean(plugin.installedVersion)}
          tracking={getDocsEventBase(plugin, docsViewerVersion)}
        >
          {body}
        </PluginDocsProvider>
      ) : (
        body
      )}
    </Page>
  );
}

const getStyles = (theme: GrafanaTheme2) => {
  return {
    alert: css({
      marginBottom: theme.spacing(2),
    }),
    subtitle: css({
      display: 'flex',
      flexDirection: 'column',
      gap: theme.spacing(1),
    }),
    // Needed due to block formatting context
    tabContent: css({
      paddingLeft: '5px',
      width: '100%',
      // lets wide content such as docs tables scroll instead of pushing the details panel off screen
      minWidth: 0,
    }),
    docsNav: css({
      position: 'sticky',
      top: theme.spacing(2),
      alignSelf: 'flex-start',
      flexShrink: 0,
      width: '250px',
      maxHeight: `calc(100vh - ${theme.spacing(16)})`,
      overflowY: 'auto',
    }),
  };
};

function NotFoundPlugin() {
  return (
    <Stack justifyContent="center" alignItems="center" height="100%">
      <Box>
        <Alert
          severity={AppNotificationSeverity.Warning}
          title={t('plugins.not-found-plugin.title-plugin-not-found', 'Plugin not found')}
        >
          <Trans i18nKey="plugins.not-found-plugin.body-plugin-not-found">
            That plugin cannot be found. Please check the url is correct or <br />
            go to the <TextLink href="/plugins">plugin catalog</TextLink>.
          </Trans>
        </Alert>
      </Box>
    </Stack>
  );
}
