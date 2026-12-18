import { Trans, t } from '@grafana/i18n';
import { Banner, Button } from '@grafana/ui';

export function PluginFilesLoadError() {
  return (
    <Banner
      variant="error"
      title={t('plugins.files-load-error.title', 'Unable to load the plugin files')}
      action={
        <Button icon="repeat" onClick={() => window.location.reload()}>
          <Trans i18nKey="plugins.files-load-error.reload-button">Reload page</Trans>
        </Button>
      }
    >
      <Trans i18nKey="plugins.files-load-error.description">
        This usually happens while Grafana or the plugin is updated. Reload the page. If the problem continues, clear
        the browser cache or contact your Grafana administrator.
      </Trans>
    </Banner>
  );
}
