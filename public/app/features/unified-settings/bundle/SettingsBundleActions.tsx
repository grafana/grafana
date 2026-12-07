import { useState } from 'react';

import { t } from '@grafana/i18n';
import { Button, Dropdown, Icon, Menu, Stack } from '@grafana/ui';
import { useAppNotification } from 'app/core/copy/appNotification';
import { contextSrv } from 'app/core/services/context_srv';
import { AccessControlAction } from 'app/types/accessControl';

import { CopyDrawer } from './CopyDrawer';
import { ImportDrawer } from './ImportDrawer';
import { exportSettingsBundle } from './export';

/** Export and import of schema-declared plugin settings, for the actions slot of the settings overview */
export function SettingsBundleActions() {
  const notify = useAppNotification();
  const [exporting, setExporting] = useState(false);
  const [importOpen, setImportOpen] = useState(false);
  const [copyOpen, setCopyOpen] = useState(false);
  const canImport = contextSrv.hasPermission(AccessControlAction.PluginsWrite);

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
      {/* The hub reads the first organization's settings, whichever organization is current */}
      {contextSrv.user.orgId === 1 ? (
        <Dropdown
          overlay={
            <Menu ariaLabel={t('unified-settings.bundle.import-menu', 'Import settings')}>
              <Menu.Item
                label={t('unified-settings.bundle.import-from-file', 'From a file…')}
                icon="file-alt"
                onClick={() => setImportOpen(true)}
              />
              <Menu.Item
                label={t('unified-settings.bundle.import-from-stack', 'From another stack…')}
                icon="cloud-download"
                onClick={() => setCopyOpen(true)}
              />
            </Menu>
          }
        >
          <Button variant="secondary" icon="upload" disabled={!canImport} aria-haspopup="menu">
            {t('unified-settings.bundle.import-menu', 'Import settings')}
            <Icon name="angle-down" />
          </Button>
        </Dropdown>
      ) : (
        <Button variant="secondary" icon="upload" disabled={!canImport} onClick={() => setImportOpen(true)}>
          {t('unified-settings.bundle.import', 'Import settings…')}
        </Button>
      )}
      {importOpen && <ImportDrawer onClose={() => setImportOpen(false)} />}
      {copyOpen && <CopyDrawer onClose={() => setCopyOpen(false)} />}
    </Stack>
  );
}
