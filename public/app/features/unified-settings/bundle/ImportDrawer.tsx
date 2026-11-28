import { css } from '@emotion/css';
import { type FormEvent, useState } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t, Trans } from '@grafana/i18n';
import { Alert, Badge, Button, Drawer, FileUpload, Stack, Text, TextLink, useStyles2 } from '@grafana/ui';

import { settingsHubUrl } from '../types';

import { BundleFormatError, formatSettingValue, importSettingsBundle, parseSettingsBundleText } from './import';
import {
  type FieldChange,
  type ImportReport,
  type PluginImportReport,
  type PluginImportStatus,
  type SettingsBundle,
} from './types';

interface Props {
  onClose: () => void;
}

export function ImportDrawer({ onClose }: Props) {
  const styles = useStyles2(getStyles);
  const [fileName, setFileName] = useState<string>();
  const [bundle, setBundle] = useState<SettingsBundle>();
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
  const unchanged = plugins.filter((plugin) => plugin.status === 'unchanged' && plugin.secretsToEnter.length === 0);
  const shown = plugins.filter((plugin) => !unchanged.includes(plugin));

  return (
    <Drawer title={t('unified-settings.bundle.drawer-title', 'Import settings')} onClose={onClose} size="md">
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

        {report && (
          <>
            <Summary plugins={plugins} applied={applied} changeCount={changeCount} />
            <ul className={styles.list}>
              {shown.map((plugin) => (
                <PluginEntry key={plugin.pluginId} plugin={plugin} />
              ))}
            </ul>
            {unchanged.length > 0 && (
              <Text variant="bodySmall" color="secondary">
                {t('unified-settings.bundle.up-to-date', 'Already up to date: {{plugins}}', {
                  plugins: unchanged.map((plugin) => plugin.title).join(', '),
                })}
              </Text>
            )}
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

function Summary({
  plugins,
  applied,
  changeCount,
}: {
  plugins: PluginImportReport[];
  applied: boolean;
  changeCount: number;
}) {
  const count = (status: PluginImportStatus) => plugins.filter((plugin) => plugin.status === status).length;
  if (applied) {
    const failed = count('failed');
    return (
      <Alert
        severity={failed > 0 ? 'warning' : 'success'}
        title={t('unified-settings.bundle.applied-title', 'Applied to {{applied}} plugin(s), {{failed}} failed', {
          applied: count('applied'),
          failed,
        })}
      />
    );
  }
  const skipped = count('invalid') + count('load-failed') + count('not-installed');
  return (
    <Alert severity="info" title={t('unified-settings.bundle.dry-run-title', 'Dry run: nothing has been saved')}>
      {t(
        'unified-settings.bundle.dry-run-body',
        '{{changes}} change(s) in {{plugins}} plugin(s) would be applied; {{skipped}} plugin(s) would be skipped.',
        { changes: changeCount, plugins: count('ready'), skipped }
      )}
    </Alert>
  );
}

function statusBadge(status: PluginImportStatus) {
  switch (status) {
    case 'ready':
      return <Badge color="blue" text={t('unified-settings.bundle.status-ready', 'Will change')} />;
    case 'applied':
      return <Badge color="green" text={t('unified-settings.bundle.status-applied', 'Applied')} />;
    case 'failed':
      return <Badge color="red" text={t('unified-settings.bundle.status-failed', 'Failed')} />;
    case 'invalid':
      return <Badge color="red" text={t('unified-settings.bundle.status-invalid', 'Skipped: invalid values')} />;
    case 'load-failed':
      return <Badge color="red" text={t('unified-settings.bundle.status-load-failed', 'Skipped: unreadable')} />;
    case 'not-installed':
      return <Badge color="orange" text={t('unified-settings.bundle.status-not-installed', 'Not installed here')} />;
    case 'unchanged':
      return <Badge color="green" text={t('unified-settings.bundle.status-unchanged', 'Up to date')} />;
  }
}

function PluginEntry({ plugin }: { plugin: PluginImportReport }) {
  const styles = useStyles2(getStyles);
  const installed = plugin.status !== 'not-installed';
  return (
    <li className={styles.entry}>
      <Stack alignItems="center" justifyContent="space-between" gap={1}>
        <Text weight="bold">{plugin.title}</Text>
        {statusBadge(plugin.status)}
      </Stack>
      {plugin.sourceVersion && plugin.localVersion && plugin.sourceVersion !== plugin.localVersion && (
        <Text variant="bodySmall" color="secondary">
          {t('unified-settings.bundle.version-differs', 'Exported from version {{source}}, installed here: {{local}}', {
            source: plugin.sourceVersion,
            local: plugin.localVersion,
          })}
        </Text>
      )}
      {plugin.changes.length > 0 && (
        <ul className={styles.changes}>
          {plugin.changes.map((change) => (
            <li key={change.key}>
              <ChangeRow change={change} />
            </li>
          ))}
        </ul>
      )}
      {plugin.errors.length > 0 && (
        <ul className={styles.changes}>
          {plugin.errors.map((message) => (
            <li key={message}>
              <Text color="error">{message}</Text>
            </li>
          ))}
        </ul>
      )}
      {plugin.secretsToEnter.length > 0 && (
        <Stack alignItems="center" gap={0.5} wrap="wrap">
          <Text variant="bodySmall">{t('unified-settings.bundle.secrets-to-enter', 'Secrets to enter:')}</Text>
          {plugin.secretsToEnter.map((key) => (
            <Badge key={key} color="orange" icon="lock" text={key} />
          ))}
        </Stack>
      )}
      {plugin.ignoredKeys.length > 0 && (
        <Text variant="bodySmall" color="secondary">
          {t('unified-settings.bundle.ignored', 'Not imported: {{keys}}', { keys: plugin.ignoredKeys.join(', ') })}
        </Text>
      )}
      {installed && (
        <TextLink href={settingsHubUrl(plugin.pluginId)} inline={false}>
          {t('unified-settings.bundle.open-plugin', 'Open settings')}
        </TextLink>
      )}
    </li>
  );
}

function ChangeRow({ change }: { change: FieldChange }) {
  const styles = useStyles2(getStyles);
  const unset = t('unified-settings.bundle.unset', '(not set)');
  return (
    <span>
      <strong>{change.label}</strong>{' '}
      <code className={styles.value}>{change.kind === 'added' ? unset : formatSettingValue(change.before)}</code>
      {' → '}
      <code className={styles.value}>{change.kind === 'removed' ? unset : formatSettingValue(change.after)}</code>
    </span>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  list: css({
    listStyle: 'none',
    margin: 0,
    padding: 0,
    display: 'flex',
    flexDirection: 'column',
    gap: theme.spacing(1),
  }),
  entry: css({
    display: 'flex',
    flexDirection: 'column',
    gap: theme.spacing(0.5),
    padding: theme.spacing(1.5),
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
  }),
  changes: css({ margin: 0, paddingLeft: theme.spacing(2) }),
  value: css({ wordBreak: 'break-all' }),
});
