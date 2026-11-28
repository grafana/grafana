import { Navigate, useParams } from 'react-router-dom-v5-compat';

import { locationUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Page } from 'app/core/components/Page/Page';

import { SchemaSettings } from '../schema';

import { EmbeddedConfigPage } from './EmbeddedConfigPage';
import { SettingsPageLayout } from './SettingsPageLayout';
import { SCHEMA_PAGE_ID } from './destinations';
import { useSettingsDestinations } from './useSettingsDestinations';

/** `/admin/plugin-settings/:pluginId/:pageId?`: one destination, rendered in the shared frame */
export function SettingsDestinationPage() {
  const { pluginId = '', pageId } = useParams();
  const { loading, destinations, schemas } = useSettingsDestinations();

  if (loading) {
    return (
      <Page navId="cfg" pageNav={{ text: pluginId }}>
        <Page.Contents isLoading>{null}</Page.Contents>
      </Page>
    );
  }

  const destination = destinations.find(
    (candidate) => candidate.pluginId === pluginId && candidate.pageId === (pageId ?? SCHEMA_PAGE_ID)
  );

  if (!destination) {
    return (
      <Page navId="cfg" pageNav={{ text: t('unified-settings.not-found.title', 'Settings not found') }}>
        <Page.Contents>
          {t(
            'unified-settings.not-found.body',
            'No settings page called {{pluginId}} is available. It may not be installed, or you may not have access.',
            { pluginId }
          )}
        </Page.Contents>
      </Page>
    );
  }

  const { source } = destination;
  if (source.kind === 'link') {
    return <Navigate replace to={locationUtil.stripBaseFromUrl(source.url)} />;
  }

  const schema = source.kind === 'schema' ? schemas.find((item) => item.pluginId === pluginId) : undefined;
  return (
    <SettingsPageLayout destination={destination}>
      {source.kind === 'configPage' && <EmbeddedConfigPage pluginId={pluginId} configPageId={source.configPageId} />}
      {schema && <SchemaSettings pluginId={pluginId} item={schema} />}
    </SettingsPageLayout>
  );
}
