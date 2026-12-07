import { type FormEvent, useState } from 'react';

import { t, Trans } from '@grafana/i18n';
import { Alert, Button, Drawer, FileUpload, Stack, Text } from '@grafana/ui';

import { ImportSummary, PluginList } from './PluginReport';
import { BundleFormatError, importSettingsBundle, parseSettingsBundleText } from './import';
import { type ImportReport, type ParsedSettingsBundle } from './types';

interface Props {
  onClose: () => void;
}

export function ImportDrawer({ onClose }: Props) {
  const [fileName, setFileName] = useState<string>();
  const [bundle, setBundle] = useState<ParsedSettingsBundle>();
  const [report, setReport] = useState<ImportReport>();
  const [fileError, setFileError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [applied, setApplied] = useState(false);

  const onFile = async (event: FormEvent<HTMLInputElement>) => {
    const file = event.currentTarget.files?.[0];
    if (!file) {
      return;
    }
    setFileName(file.name);
    setBundle(undefined);
    setReport(undefined);
    setFileError(undefined);
    setApplied(false);
    setBusy(true);
    try {
      const parsed = parseSettingsBundleText(await file.text());
      setBundle(parsed);
      setReport(await importSettingsBundle(parsed, { dryRun: true }));
    } catch (error) {
      setFileError(
        error instanceof BundleFormatError
          ? error.message
          : t('unified-settings.bundle.file-unreadable', 'This file could not be read.')
      );
    } finally {
      setBusy(false);
    }
  };

  const onApply = async () => {
    if (!bundle) {
      return;
    }
    setBusy(true);
    try {
      setReport(await importSettingsBundle(bundle, { dryRun: false }));
      setApplied(true);
    } finally {
      setBusy(false);
    }
  };

  const plugins = report?.plugins ?? [];
  const ready = plugins.filter((plugin) => plugin.status === 'ready');
  const changeCount = ready.reduce((sum, plugin) => sum + plugin.changes.length, 0);

  return (
    <Drawer title={t('unified-settings.bundle.drawer-title', 'Import from a file')} onClose={onClose} size="md">
      <Stack direction="column" gap={2}>
        <Text color="secondary">
          <Trans i18nKey="unified-settings.bundle.drawer-intro">
            Choose a file exported from another stack. You see what would change first; nothing is saved until you
            apply. Secrets are never part of the file.
          </Trans>
        </Text>
        <Stack alignItems="center" gap={1}>
          <FileUpload accept=".json,application/json" onFileUpload={onFile}>
            {t('unified-settings.bundle.choose-file', 'Choose file')}
          </FileUpload>
          {fileName && <Text variant="bodySmall">{fileName}</Text>}
        </Stack>

        {fileError && (
          <Alert severity="error" title={t('unified-settings.bundle.file-error', 'This file cannot be imported')}>
            {fileError}
          </Alert>
        )}

        {report?.loadError && (
          <Alert
            severity="error"
            title={t('unified-settings.bundle.load-error-title', 'The file cannot be compared with this stack')}
          >
            {report.loadError}
          </Alert>
        )}

        {report && !report.loadError && (
          <>
            <ImportSummary plugins={plugins} applied={applied} changeCount={changeCount} />
            <PluginList plugins={plugins} />
          </>
        )}

        <Stack gap={1}>
          {!applied && (
            <Button disabled={busy || !!fileError || changeCount === 0} onClick={onApply}>
              {t('unified-settings.bundle.apply', '', {
                count: changeCount,
                defaultValue_one: 'Apply {{count}} change',
                defaultValue_other: 'Apply {{count}} changes',
              })}
            </Button>
          )}
          <Button variant="secondary" onClick={onClose}>
            {applied ? t('unified-settings.bundle.done', 'Close') : t('unified-settings.bundle.cancel', 'Cancel')}
          </Button>
        </Stack>
      </Stack>
    </Drawer>
  );
}
