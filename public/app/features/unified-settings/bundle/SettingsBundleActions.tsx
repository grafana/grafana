import { useState } from 'react';

import { t } from '@grafana/i18n';
import { Button, Stack } from '@grafana/ui';
import { useAppNotification } from 'app/core/copy/appNotification';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

import { ImportDrawer } from './ImportDrawer';
import { exportSettingsBundle } from './export';

/** Export and import of schema-declared plugin settings, for the actions slot of the settings overview */
export function SettingsBundleActions() {
  const notify = useAppNotification();
  const [exporting, setExporting] = useState(false);
  const [importOpen, setImportOpen] = useState(false);

  const onExport = async () => {
    setExporting(true);
    try {
      const { bundle, unreadable } = await exportSettingsBundle();
      const count = bundle.items.length;
      if (unreadable.length > 0) {
        notify.warning(
          t('unified-settings.bundle.export-partial', 'Some settings were left out'),
          t('unified-settings.bundle.export-partial-body', 'Could not read the settings of: {{plugins}}', {
            plugins: unreadable.join(', '),
          })
        );
      } else {
        notify.success(
          t('unified-settings.bundle.export-done', 'Settings exported'),
          t('unified-settings.bundle.export-done-body', '', {
            count,
            defaultValue_one: '{{count}} plugin in the file. Secrets are never exported.',
            defaultValue_other: '{{count}} plugins in the file. Secrets are never exported.',
          })
        );
      }
    } catch (error) {
      notify.error(
        t('unified-settings.bundle.export-failed', 'Settings could not be exported'),
        error instanceof Error ? error.message : ''
      );
    } finally {
      setExporting(false);
    }
  };

  return (
    <Stack gap={1}>
      <Button
        variant="secondary"
        icon="download-alt"
        disabled={exporting}
        onClick={onExport}
        tooltip={t(
          'unified-settings.bundle.export-scope',
          'Exports the plugins whose settings form is shown here. Default preferences and pages a plugin renders itself are not included.'
        )}
      >
        {t('unified-settings.bundle.export', 'Export settings')}
      </Button>
      <Button
        variant="secondary"
        icon="upload"
        disabled={!contextSrv.hasPermission(AccessControlAction.PluginsWrite)}
        onClick={() => setImportOpen(true)}
      >
        {t('unified-settings.bundle.import', 'Import settings…')}
      </Button>
      {importOpen && <ImportDrawer onClose={() => setImportOpen(false)} />}
    </Stack>
  );
}
