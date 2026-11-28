import { useAsync } from 'react-use';

import { PluginContextProvider } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import { Alert, LoadingPlaceholder } from '@grafana/ui';
import { useQueryParams } from 'app/core/hooks/useQueryParams';
import { loadPlugin } from 'app/features/plugins/utils';

interface Props {
  pluginId: string;
  configPageId: string;
}

/**
 * Hosts a plugin's `addConfigPage` body in the hub, as the plugin's own details page does. The plugin's code
 * loads here, when the page is opened, and not before.
 */
export function EmbeddedConfigPage({ pluginId, configPageId }: Props) {
  const [query] = useQueryParams();
  const { loading, error, value: plugin } = useAsync(() => loadPlugin(pluginId), [pluginId]);

  if (loading) {
    return <LoadingPlaceholder text={t('unified-settings.embedded.loading', 'Loading plugin settings')} />;
  }

  const configPage = plugin?.configPages?.find((page) => page.id === configPageId);
  if (error || !plugin || !configPage) {
    return (
      <Alert
        severity="error"
        title={<Trans i18nKey="unified-settings.embedded.unavailable">Settings unavailable</Trans>}
      >
        <Trans i18nKey="unified-settings.embedded.unavailable-body" values={{ pluginId }}>
          The {'{{pluginId}}'} plugin did not provide this settings page. It may not be installed or enabled.
        </Trans>
      </Alert>
    );
  }

  return (
    <div data-plugin-id={pluginId}>
      <PluginContextProvider meta={plugin.meta}>
        <configPage.body plugin={plugin} query={query} />
      </PluginContextProvider>
    </div>
  );
}
