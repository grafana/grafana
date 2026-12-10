import { t } from '@grafana/i18n';
import { Alert, TextLink } from '@grafana/ui';

import { type DocsVersion } from '../../hooks/useDocsVersion';

type Props = DocsVersion & {
  pluginId: string;
};

export function PluginDocsTab({ kind, pluginId }: Props) {
  if (kind !== 'newer-only') {
    return null;
  }

  return (
    <Alert
      severity="info"
      title={t('plugins.plugin-docs.newer-only.title', 'Documentation is available for a newer version of this plugin')}
    >
      <TextLink href={`https://grafana.com/grafana/plugins/${encodeURIComponent(pluginId)}/`} external>
        {t('plugins.plugin-docs.newer-only.link', 'View the documentation on grafana.com')}
      </TextLink>
    </Alert>
  );
}
