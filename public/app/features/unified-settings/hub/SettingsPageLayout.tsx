import { type ReactNode } from 'react';

import { type NavModelItem } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Badge, LinkButton, Stack } from '@grafana/ui';
import { Page } from 'app/core/components/Page/Page';

import { type SettingsDestination } from '../types';

import { destinationUrl } from './destinations';
import { hubNavId } from './navNodes';

interface Props {
  destination: SettingsDestination;
  children: ReactNode;
}

/**
 * The frame every hub page shares, whatever it renders inside: title and description from the destination,
 * the owning plugin, and where the plugin's own pages are. A destination's nav id is the page's, so the
 * section nav marks it current.
 */
export function SettingsPageLayout({ destination, children }: Props) {
  const pageNav: NavModelItem = {
    id: hubNavId(destination),
    text: destination.title,
    subTitle: destination.description,
    icon: destination.icon,
    url: destinationUrl(destination),
  };

  return (
    <Page
      navId="cfg"
      pageNav={pageNav}
      actions={
        <Stack gap={1} alignItems="center">
          {destination.managedByCloud && (
            <Badge
              color="blue"
              icon="cloud"
              text={t('unified-settings.layout.managed-badge', 'Managed by Grafana Cloud')}
            />
          )}
          <LinkButton variant="secondary" fill="outline" icon="info-circle" href={`/plugins/${destination.pluginId}`}>
            {t('unified-settings.layout.plugin-details', 'Plugin details')}
          </LinkButton>
        </Stack>
      }
    >
      <Page.Contents>{children}</Page.Contents>
    </Page>
  );
}
