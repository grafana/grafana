import { Navigate, useParams } from 'react-router-dom-v5-compat';
import { useAsync } from 'react-use';

import { locationUtil } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Alert, LoadingPlaceholder } from '@grafana/ui';
import { Page } from 'app/core/components/Page/Page';

import { SchemaSettings } from '../schema';
import { type SettingsDestination } from '../types';

import { EmbeddedConfigPage } from './EmbeddedConfigPage';
import { SettingsPageLayout } from './SettingsPageLayout';
import { loadSettingsSchema } from './api';
import { SCHEMA_PAGE_ID } from './destinations';
import { useSettingsDestinations } from './useSettingsDestinations';

/** `/admin/plugin-settings/:pluginId/:pageId?`: one destination, rendered in the shared frame */
export function SettingsDestinationPage() {
  const { pluginId = '', pageId } = useParams();
  const { loading, destinations } = useSettingsDestinations();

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

  if (destination.source.kind === 'link') {
    return <Navigate replace to={locationUtil.stripBaseFromUrl(destination.source.url)} />;
  }

  return (
    <SettingsPageLayout destination={destination}>
      <DestinationBody destination={destination} />
    </SettingsPageLayout>
  );
}

function DestinationBody({ destination }: { destination: SettingsDestination }) {
  const { source, pluginId } = destination;
  const isSchema = source.kind === 'schema';
  const schema = useAsync(async () => (isSchema ? loadSettingsSchema(pluginId) : undefined), [isSchema, pluginId]);

  if (source.kind === 'configPage') {
    return <EmbeddedConfigPage pluginId={pluginId} configPageId={source.configPageId} />;
  }
  if (schema.loading) {
    return <LoadingPlaceholder text={t('unified-settings.schema-loading', 'Loading settings')} />;
  }
  if (!schema.value) {
    return (
      <Alert severity="error" title={t('unified-settings.schema-unavailable.title', 'Settings unavailable')}>
        {t('unified-settings.schema-unavailable.body', 'The settings schema of this plugin could not be loaded.')}
      </Alert>
    );
  }
  return <SchemaSettings pluginId={pluginId} item={schema.value} />;
}
