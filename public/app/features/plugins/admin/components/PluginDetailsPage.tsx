import { css } from '@emotion/css';
import * as React from 'react';
import { useLocation } from 'react-router-dom-v5-compat';
import { useAsync, useMedia } from 'react-use';

import { type GrafanaTheme2, type NavModelItem, type PluginMeta } from '@grafana/data';
import { Trans, t } from '@grafana/i18n';
import { getBackendSrv, useAppPluginInstalled } from '@grafana/runtime';
import { Alert, Box, LinkButton, Stack, TabContent, TextLink, useStyles2 } from '@grafana/ui';
import { Page } from 'app/core/components/Page/Page';
import { AppNotificationSeverity } from 'app/types/appNotifications';
import { useSelector } from 'app/types/store';

import { Loader } from '../components/Loader';
import { PluginDetailsBody } from '../components/PluginDetailsBody';
import { PluginDetailsDisabledError } from '../components/PluginDetailsDisabledError';
import { PluginDetailsPanel } from '../components/PluginDetailsPanel';
import { PluginDetailsSignature } from '../components/PluginDetailsSignature';
import { usePluginDetailsTabs } from '../hooks/usePluginDetailsTabs';
import { usePluginPageExtensions } from '../hooks/usePluginPageExtensions';
import { useGetSingle, useFetchStatus, useFetchDetailsStatus, useGetPluginInsights } from '../state/hooks';

import { PluginDetailsCanvasExternalizationNotice } from './PluginDetailsCanvasExternalizationNotice';
import { PluginDetailsDeprecatedWarning } from './PluginDetailsDeprecatedWarning';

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
  const { navModel, activePageId } = usePluginDetailsTabs(plugin, queryParams.get('page'), isNarrowScreen);
  const { actions, info, subtitle } = usePluginPageExtensions(plugin);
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
    const notFound = (
      <Page navId={navId} pageNav={notFoundModel}>
        {notFoundComponent}
      </Page>
    );
    return notFoundNavModel ? (
      notFound
    ) : (
      <InstalledAppOrNotFound pluginId={pluginId} navId={navId} notFound={notFound} />
    );
  }

  return (
    <Page navId={navId} pageNav={navModel} actions={actions} subTitle={subtitle}>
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
            />
          </TabContent>
        </Page.Contents>
        {!isNarrowScreen && <PluginDetailsPanel pluginExtentionsInfo={info} plugin={plugin} />}
      </Stack>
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
    }),
  };
};

// An installed app's name: its menu entry's, or else the name its settings give (some apps sit in the
// menu under other entries). Fetched only for an app the catalog doesn't list.
function useInstalledAppName(pluginId: string, enabled: boolean): string {
  const navText = useSelector((state) => state.navIndex[`plugin-page-${pluginId}`]?.text);
  const { value: settingsName } = useAsync(async () => {
    if (!enabled || navText) {
      return undefined;
    }
    const settings = await getBackendSrv().get<PluginMeta>(`/api/plugins/${pluginId}/settings`, undefined, undefined, {
      showErrorAlert: false,
    });
    return settings.name;
  }, [pluginId, enabled, navText]);
  return navText ?? settingsName ?? pluginId;
}

// The catalog has no entry for this plugin. A stack can keep an installed app out of its catalog
// (plugin_catalog_hidden_plugins), as Grafana Cloud does with its own apps: then say so and open the
// app, instead of saying the plugin doesn't exist. Asked only here, so a listed plugin's page doesn't
// wait on it.
function InstalledAppOrNotFound({
  pluginId,
  navId,
  notFound,
}: {
  pluginId: string;
  navId: string | undefined;
  notFound: React.ReactNode;
}) {
  const { loading, value: isInstalled } = useAppPluginInstalled(pluginId);
  const appName = useInstalledAppName(pluginId, isInstalled === true);
  if (loading) {
    return (
      <Page navId={navId} pageNav={{ text: '', active: true }}>
        <Loader />
      </Page>
    );
  }
  if (!isInstalled) {
    return notFound;
  }
  return (
    <Page navId={navId} pageNav={{ text: appName, active: true }}>
      <AppNotInCatalog pluginId={pluginId} appName={appName} />
    </Page>
  );
}

function AppNotInCatalog({ pluginId, appName }: { pluginId: string; appName: string }) {
  return (
    <Alert
      severity="info"
      title={t('plugins.app-not-in-catalog.title', "{{appName}} isn't listed in the plugin catalog", {
        appName,
      })}
    >
      <Stack direction="column" alignItems="flex-start" gap={2}>
        {t(
          'plugins.app-not-in-catalog.body',
          "It's installed on this stack, but the catalog has no details page for it."
        )}
        <LinkButton href={`/a/${pluginId}`} variant="secondary">
          {t('plugins.app-not-in-catalog.open', 'Open {{appName}}', { appName })}
        </LinkButton>
      </Stack>
    </Alert>
  );
}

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
