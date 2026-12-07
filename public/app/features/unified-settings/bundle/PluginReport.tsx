import { css } from '@emotion/css';
import { useId } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Alert, Badge, Checkbox, Stack, TagList, Text, TextLink, useStyles2 } from '@grafana/ui';

import { getOwn } from '../schema/paths';
import { settingsHubUrl } from '../types';

import { formatSettingValue } from './import';
import { type FieldChange, type PluginImportReport, type PluginImportStatus } from './types';

/** What an import from another stack applies: the ticked plugins and, within them, the ticked changes */
export interface ReportSelection {
  /** Plugins without a checkbox: nothing of them can be applied */
  canSelect: (plugin: PluginImportReport) => boolean;
  isSelected: (pluginId: string) => boolean;
  onSelect: (pluginId: string, selected: boolean) => void;
  isChangeSelected: (pluginId: string, change: FieldChange) => boolean;
  onChangeSelect: (pluginId: string, change: FieldChange, selected: boolean) => void;
  /** Whether Apply writes the plugin: ticked, with a ticked change or a typed secret */
  willApply: (plugin: PluginImportReport) => boolean;
}

export function ImportSummary({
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
    const done = count('applied');
    return (
      <Alert
        severity={failed > 0 ? 'warning' : 'success'}
        title={
          failed > 0
            ? t('unified-settings.bundle.applied-title-failed', '', {
                count: done,
                failed,
                defaultValue_one: 'Applied to {{count}} plugin; {{failed}} failed',
                defaultValue_other: 'Applied to {{count}} plugins; {{failed}} failed',
              })
            : t('unified-settings.bundle.applied-title', '', {
                count: done,
                defaultValue_one: 'Applied to {{count}} plugin',
                defaultValue_other: 'Applied to {{count}} plugins',
              })
        }
      />
    );
  }
  const skipped = count('invalid') + count('load-failed') + count('not-installed');
  return (
    <Alert severity="info" title={t('unified-settings.bundle.dry-run-title', 'Dry run: nothing has been saved')}>
      {t('unified-settings.bundle.dry-run-changes', '', {
        count: changeCount,
        defaultValue_one: '{{count}} change would be applied.',
        defaultValue_other: '{{count}} changes would be applied.',
      })}
      {skipped > 0 &&
        ` ${t('unified-settings.bundle.dry-run-skipped', '', {
          count: skipped,
          defaultValue_one: '{{count}} plugin would be skipped.',
          defaultValue_other: '{{count}} plugins would be skipped.',
        })}`}
    </Alert>
  );
}

/** The secrets an import from another stack asks for: the ones the source had, and the ones required here */
export function secretsToAsk(plugin: PluginImportReport): string[] {
  return [...new Set([...plugin.secretsToEnter, ...plugin.missingSecrets])];
}

/** One group per plugin with something to say; the ones already up to date share a line */
export function PluginList({ plugins, selection }: { plugins: PluginImportReport[]; selection?: ReportSelection }) {
  const styles = useStyles2(getStyles);
  const unchanged = plugins.filter(
    (plugin) => plugin.status === 'unchanged' && secretsToAsk(plugin).length === 0 && plugin.managedHere.length === 0
  );
  const shown = plugins.filter((plugin) => !unchanged.includes(plugin));
  return (
    <>
      <ul className={styles.list}>
        {shown.map((plugin) => (
          <PluginEntry
            key={plugin.pluginId}
            plugin={plugin}
            selection={selection?.canSelect(plugin) ? selection : undefined}
          />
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

function PluginEntry({ plugin, selection }: { plugin: PluginImportReport; selection?: ReportSelection }) {
  const styles = useStyles2(getStyles);
  const checkboxId = useId();
  const changeId = (index: number) => `${checkboxId}-${index}`;
  const installed = plugin.status !== 'not-installed';
  const titleOf = (key: string) => getOwn(plugin.fieldTitles, key) ?? key;
  const selected = selection?.isSelected(plugin.pluginId) ?? true;
  const ticked = selected
    ? plugin.changes.filter((change) => selection?.isChangeSelected(plugin.pluginId, change) ?? true).length
    : 0;
  const secrets = secretsToAsk(plugin);
  return (
    <li className={styles.entry}>
      <div className={styles.header}>
        <Stack alignItems="center" gap={1}>
          {selection && (
            <Checkbox
              id={checkboxId}
              value={selected}
              onChange={(event) => selection.onSelect(plugin.pluginId, event.currentTarget.checked)}
            />
          )}
          <Text element="h4" variant="h5">
            {selection ? (
              <label htmlFor={checkboxId} className={styles.label}>
                {plugin.title}
              </label>
            ) : (
              plugin.title
            )}
          </Text>
          {plugin.changes.length > 0 && (
            <Text variant="bodySmall" color="secondary">
              {selection
                ? t('unified-settings.bundle.change-count-ticked', '', {
                    count: plugin.changes.length,
                    ticked,
                    defaultValue_one: '{{ticked}} of {{count}} change',
                    defaultValue_other: '{{ticked}} of {{count}} changes',
                  })
                : t('unified-settings.bundle.change-count', '', {
                    count: plugin.changes.length,
                    defaultValue_one: '{{count}} change',
                    defaultValue_other: '{{count}} changes',
                  })}
            </Text>
          )}
        </Stack>
        {selection && (!selected || (plugin.status === 'ready' && !selection.willApply(plugin))) ? (
          <Badge color="darkgrey" text={t('unified-settings.bundle.status-left-out', 'Not imported')} />
        ) : (
          statusBadge(plugin.status)
        )}
      </div>
      {plugin.status === 'ready' && !plugin.serverChecked && (
        <Text variant="bodySmall" color="secondary">
          {t(
            'unified-settings.bundle.not-server-checked',
            'Checked in the browser only: this Grafana cannot test plugin settings on the server before saving.'
          )}
        </Text>
      )}
      {plugin.changes.length > 0 && (
        <ul className={styles.changes}>
          {plugin.changes.map((change, index) => (
            <li key={change.key} className={styles.change}>
              {selection && (
                <Checkbox
                  id={changeId(index)}
                  className={styles.changeCheckbox}
                  aria-label={t('unified-settings.bundle.import-field', 'Import {{field}} ({{plugin}})', {
                    field: change.label,
                    plugin: plugin.title,
                    interpolation: { escapeValue: false },
                  })}
                  value={selected && selection.isChangeSelected(plugin.pluginId, change)}
                  disabled={!selected}
                  onChange={(event) => selection.onChangeSelect(plugin.pluginId, change, event.currentTarget.checked)}
                />
              )}
              <ChangeRow change={change} labelFor={selection && changeId(index)} />
            </li>
          ))}
        </ul>
      )}
      {plugin.errors.length > 0 && (
        <ul className={styles.errors}>
          {plugin.errors.map((message) => (
            <li key={message}>
              <Text color="error">{message}</Text>
            </li>
          ))}
        </ul>
      )}
      {secrets.length > 0 && (
        <Stack alignItems="center" gap={0.5} wrap="wrap">
          <Text variant="bodySmall">{t('unified-settings.bundle.secrets-to-enter', 'Secrets to enter:')}</Text>
          {secrets.map((key) => (
            <Badge key={key} color="orange" icon="lock" text={titleOf(key)} />
          ))}
        </Stack>
      )}
      {plugin.ignoredKeys.length > 0 && (
        <Text variant="bodySmall" color="secondary">
          {t('unified-settings.bundle.ignored', 'Not imported: {{keys}}', {
            keys: plugin.ignoredKeys.map(titleOf).join(', '),
          })}
        </Text>
      )}
      {plugin.managedHere.length > 0 && (
        <Text variant="bodySmall" color="secondary">
          {t('unified-settings.bundle.managed-here', 'Managed on this stack, left as they are: {{keys}}', {
            keys: plugin.managedHere.map(titleOf).join(', '),
          })}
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

/** `labelFor`: the id of the change's checkbox, when it has one */
function ChangeRow({ change, labelFor }: { change: FieldChange; labelFor?: string }) {
  const styles = useStyles2(getStyles);
  const unset = t('unified-settings.bundle.unset', '(not set)');
  return (
    <div className={styles.changeBody}>
      <Stack alignItems="center" gap={1} wrap="wrap">
        <Text weight="medium">
          {labelFor ? (
            <label htmlFor={labelFor} className={styles.label}>
              {change.label}
            </label>
          ) : (
            change.label
          )}
        </Text>
        <TagList tags={change.tags} className={styles.tags} />
        {change.takesOverFrom && (
          <Badge
            color="orange"
            icon="exchange-alt"
            text={t('unified-settings.bundle.takes-over', 'Takes over from {{manager}}', {
              manager: change.takesOverFrom,
            })}
          />
        )}
      </Stack>
      <span>
        <code className={styles.value}>{change.kind === 'added' ? unset : formatSettingValue(change.before)}</code>
        {' → '}
        <code className={styles.value}>{change.kind === 'removed' ? unset : formatSettingValue(change.after)}</code>
      </span>
    </div>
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
    gap: theme.spacing(1),
    padding: theme.spacing(1.5),
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
  }),
  header: css({
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: theme.spacing(1),
    paddingBottom: theme.spacing(1),
    borderBottom: `1px solid ${theme.colors.border.weak}`,
  }),
  // Indented to the plugin's title, under its checkbox when it has one
  changes: css({
    listStyle: 'none',
    margin: 0,
    padding: theme.spacing(0, 0, 0, 3),
    display: 'flex',
    flexDirection: 'column',
    gap: theme.spacing(1.5),
  }),
  change: css({ display: 'flex', alignItems: 'flex-start', gap: theme.spacing(1) }),
  changeCheckbox: css({ marginTop: theme.spacing(0.25) }),
  changeBody: css({ display: 'flex', flexDirection: 'column', gap: theme.spacing(0.5), minWidth: 0 }),
  errors: css({ margin: 0, paddingLeft: theme.spacing(2) }),
  // Inherits the heading's or the title's type; only the cursor says it toggles the checkbox
  label: css({ margin: 0, font: 'inherit', color: 'inherit', cursor: 'pointer' }),
  tags: css({ justifyContent: 'flex-start' }),
  // Grafana's global `code` style does not wrap; long values would run out of the drawer
  value: css({ whiteSpace: 'normal', overflowWrap: 'anywhere' }),
});
