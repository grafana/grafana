import { Navigate, useParams } from 'react-router-dom-v5-compat';

import { locationUtil } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import { Box, Text, TextLink } from '@grafana/ui';
import { Page } from 'app/core/components/Page/Page';

import { ResourceSettings } from '../resource';
import { SchemaSettings } from '../schema';
import { ORG_PREFERENCES_DESTINATION_ID, type SettingsDestination } from '../types';

import { EmbeddedConfigPage } from './EmbeddedConfigPage';
import { SettingsPageLayout } from './SettingsPageLayout';
import { SCHEMA_PAGE_ID } from './destinations';
import { useSettingsDestinations } from './useSettingsDestinations';

/** `/admin/plugin-settings/:pluginId/:pageId?`: one destination, rendered in the shared frame */
export function SettingsDestinationPage() {
  const { pluginId = '', pageId } = useParams();
  const destinations = useSettingsDestinations();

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
      {destination.id === ORG_PREFERENCES_DESTINATION_ID && (
        // These preferences replace the legacy Default preferences page, which still holds the organization name
        <Box marginBottom={2}>
          <Text element="p" color="secondary">
            <Trans i18nKey="unified-settings.org-preferences.name-elsewhere">
              The organization name is edited on the <TextLink href="/org">Organization</TextLink> page.
            </Trans>
          </Text>
        </Box>
      )}
      <DestinationBody destination={destination} />
    </SettingsPageLayout>
  );
}

function DestinationBody({ destination: { source, pluginId } }: { destination: SettingsDestination }) {
  switch (source.kind) {
    case 'configPage':
      return <EmbeddedConfigPage pluginId={pluginId} configPageId={source.configPageId} />;
    case 'resource':
      return <ResourceSettings resource={source} />;
    case 'schema':
      return <SchemaSettings pluginId={pluginId} />;
    case 'link':
      return null;
  }
}
