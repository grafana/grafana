import { PluginExtensionPoints, type DataSourceSettings } from '@grafana/data';
import { selectors as e2eSelectors } from '@grafana/e2e-selectors';
import { t } from '@grafana/i18n';
import { usePluginLinks } from '@grafana/runtime';
import { Alert, Stack, TextLink } from '@grafana/ui';

import { ALLOWED_DATASOURCE_EXTENSION_PLUGINS } from '../constants';

export const readOnlyMessage =
  'This data source was added by config and cannot be modified using the UI. Please contact your server admin to update this data source.';

interface Props {
  /** The provisioned data source; with it, the message points to where an app configures it, if one does. */
  dataSource?: Pick<DataSourceSettings, 'type' | 'uid' | 'name' | 'typeName'>;
}

export function DataSourceReadOnlyMessage({ dataSource }: Props) {
  // An app that configures this data source (as Database configurations does Grafana Cloud's own) adds an action
  // for it; name that place instead of sending people to a server admin they may not have.
  const { links } = usePluginLinks({
    extensionPointId: PluginExtensionPoints.DataSourceConfigActions,
    context: dataSource
      ? {
          dataSource: {
            type: dataSource.type,
            uid: dataSource.uid,
            name: dataSource.name,
            typeName: dataSource.typeName,
          },
        }
      : undefined,
    limitPerPlugin: 1,
  });
  const configuredIn = dataSource
    ? links.flatMap((link) =>
        ALLOWED_DATASOURCE_EXTENSION_PLUGINS.includes(link.pluginId) && link.path ? [{ ...link, path: link.path }] : []
      )
    : [];

  return (
    <Alert
      data-testid={e2eSelectors.pages.DataSource.readOnly}
      severity="info"
      title={t('datasources.data-source-read-only-message.title-provisioned-data-source', 'Provisioned data source')}
    >
      {configuredIn.length ? (
        <Stack direction="column" gap={0.5}>
          <span>
            {t(
              'datasources.data-source-read-only-message.configured-elsewhere',
              'This data source was added by config, so its settings can’t be changed here. They’re managed in:'
            )}
          </span>
          {configuredIn.map((link) => (
            <TextLink key={link.id} href={link.path} inline={false}>
              {link.title}
            </TextLink>
          ))}
        </Stack>
      ) : (
        readOnlyMessage
      )}
    </Alert>
  );
}
