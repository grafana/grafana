import { css } from '@emotion/css';
import { useEffect, useRef, useState } from 'react';

import { t, Trans } from '@grafana/i18n';
import { Alert, Button, Drawer, Field, Input, LoadingPlaceholder, Stack, Text, useStyles2 } from '@grafana/ui';

import { createRecord, getOwn, isObject, setOwn } from '../schema/paths';

import { ImportSummary, PluginList, type ReportSelection, secretsToAsk } from './PluginReport';
import { isSecureOrLocal } from './SendSettingsPage';
import { BundleFormatError, importSettingsBundle, parseSettingsBundle } from './import';
import {
  BUNDLE_MESSAGE_TYPE,
  SEND_PAGE_PATH,
  type FieldChange,
  type ImportReport,
  type ParsedSettingsBundle,
  type PluginImportReport,
} from './types';

type Stage = 'connect' | 'waiting' | 'preview' | 'done';

interface Props {
  onClose: () => void;
}

/** The other stack's address as typed, sub-path included, on the terms the send page accepts */
function parseStackUrl(value: string): URL | undefined {
  try {
    const url = new URL(value.trim());
    return isSecureOrLocal(url) ? url : undefined;
  } catch {
    return undefined;
  }
}

// `omitted-keys` works on top-level keys, so unticking a nested field skips its whole top-level key
const topKey = (change: FieldChange) => change.key.split('.')[0];

// A plugin id has no `/`, so these keys never name a prototype property
const choiceKey = (pluginId: string, key: string) => `${pluginId}/${key}`;

const canSelect = (plugin: PluginImportReport) =>
  plugin.status === 'ready' || (plugin.status === 'unchanged' && secretsToAsk(plugin).length > 0);

/** Imports the plugin settings of another stack into this one. The send page there posts them to this drawer. */
export function CopyDrawer({ onClose }: Props) {
  const styles = useStyles2(getStyles);
  const [stage, setStage] = useState<Stage>('connect');
  const [address, setAddress] = useState('');
  const [error, setError] = useState<string>();
  const [bundle, setBundle] = useState<ParsedSettingsBundle>();
  const [preview, setPreview] = useState<ImportReport>();
  const [result, setResult] = useState<ImportReport>();
  const [skippedPlugins, setSkippedPlugins] = useState<string[]>([]);
  const [skippedKeys, setSkippedKeys] = useState<string[]>([]);
  // The only place typed secrets live; they go when the drawer closes
  const [secrets, setSecrets] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [stackUrl, setStackUrl] = useState<URL>();
  const popup = useRef<Window | null>(null);
  const body = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (stage !== 'waiting' || !stackUrl) {
      return;
    }
    // The browser brings this window back when the pop-up closes; focus goes to the drawer within it
    const settle = () => {
      popup.current = null;
      body.current?.focus();
    };
    const onMessage = async (event: MessageEvent) => {
      if (event.source !== popup.current || !isObject(event.data) || event.data.type !== BUNDLE_MESSAGE_TYPE) {
        return;
      }
      // The pop-up ended up on another address, after a redirect for example: what it sent is not read, and the
      // window goes, so it keeps no handle on this one
      if (event.origin !== stackUrl.origin) {
        popup.current?.close();
        settle();
        setError(
          t(
            'unified-settings.copy.other-origin',
            'The pop-up was on {{origin}} instead of {{expected}}, so nothing was read. Check the address and connect again.',
            { origin: event.origin, expected: stackUrl.origin, interpolation: { escapeValue: false } }
          )
        );
        setStage('connect');
        return;
      }
      settle();
      setStage('preview');
      setBusy(true);
      try {
        // Only what a file could hold: a posted message also carries BigInt and cycles, which the preview cannot show
        const parsed = parseSettingsBundle(JSON.parse(JSON.stringify(event.data.bundle)));
        setBundle(parsed);
        setPreview(await importSettingsBundle(parsed, { dryRun: true, secrets: {} }));
      } catch (error) {
        setError(
          error instanceof BundleFormatError
            ? error.message
            : t('unified-settings.copy.unreadable', 'The settings that arrived could not be read.')
        );
        setStage('connect');
      } finally {
        setBusy(false);
      }
    };
    // The pop-up closes right after it posts, so a close only counts once its message had time to arrive
    let closed = false;
    const timer = setInterval(() => {
      if (!popup.current?.closed) {
        return;
      }
      if (closed) {
        settle();
        setError(
          t(
            'unified-settings.copy.closed',
            'The pop-up closed before the other stack sent its settings. Connect again, or export a file there and import it.'
          )
        );
        setStage('connect');
      }
      closed = true;
    }, 500);
    window.addEventListener('message', onMessage);
    return () => {
      window.removeEventListener('message', onMessage);
      clearInterval(timer);
      // Still open only when the drawer goes away while waiting; its Send would post to nobody
      popup.current?.close();
    };
  }, [stage, stackUrl]);

  const onConnect = () => {
    const url = parseStackUrl(address);
    if (!url) {
      setError(
        t('unified-settings.copy.invalid-address', 'Enter the full address of the other stack, starting with https://')
      );
      return;
    }
    const sendUrl = `${url.origin}${url.pathname.replace(/\/+$/, '')}${SEND_PAGE_PATH}?to=${encodeURIComponent(window.location.origin)}`;
    // Opened in the click itself, so that browsers let it through
    popup.current = window.open(sendUrl, '_blank', 'popup,width=720,height=800');
    if (!popup.current) {
      setError(
        t(
          'unified-settings.copy.blocked',
          'The browser blocked the pop-up. Allow pop-ups for this site and connect again, or export a file there and import it.'
        )
      );
      return;
    }
    setStackUrl(url);
    setError(undefined);
    setStage('waiting');
  };

  const onCancelWait = () => {
    popup.current?.close();
    popup.current = null;
    setStage('connect');
    // The Cancel button goes with the waiting stage
    body.current?.focus();
  };

  const isSelected = (pluginId: string) => !skippedPlugins.includes(pluginId);
  const isChangeSelected = (pluginId: string, change: FieldChange) =>
    !skippedKeys.includes(choiceKey(pluginId, topKey(change)));
  const hasTyped = (plugin: PluginImportReport, key: string) => Boolean(secrets[choiceKey(plugin.pluginId, key)]);
  const ticked = (plugin: PluginImportReport) =>
    plugin.changes.filter((change) => isChangeSelected(plugin.pluginId, change));
  // What Apply writes: a ticked plugin with a ticked change or a typed secret
  const willApply = (plugin: PluginImportReport) =>
    canSelect(plugin) &&
    isSelected(plugin.pluginId) &&
    (ticked(plugin).length > 0 || secretsToAsk(plugin).some((key) => hasTyped(plugin, key)));

  const selection: ReportSelection = {
    canSelect,
    isSelected,
    onSelect: (pluginId, selected) =>
      setSkippedPlugins((skipped) => (selected ? skipped.filter((id) => id !== pluginId) : [...skipped, pluginId])),
    isChangeSelected,
    onChangeSelect: (pluginId, change, selected) => {
      const key = choiceKey(pluginId, topKey(change));
      setSkippedKeys((skipped) => (selected ? skipped.filter((other) => other !== key) : [...skipped, key]));
    },
    willApply,
  };

  const plugins = preview?.plugins ?? [];
  const chosen = plugins.filter((plugin) => canSelect(plugin) && isSelected(plugin.pluginId));
  const writing = plugins.filter(willApply);
  const asked = chosen.flatMap((plugin) =>
    secretsToAsk(plugin).map((key) => ({ plugin, key, required: plugin.missingSecrets.includes(key) }))
  );
  const changeCount = chosen.reduce(
    (sum, plugin) => sum + ticked(plugin).length,
    asked.filter(({ plugin, key }) => hasTyped(plugin, key)).length
  );
  // Only a plugin that gets written needs its required secrets
  const missing = asked.filter(
    ({ plugin, key, required }) => required && !hasTyped(plugin, key) && writing.includes(plugin)
  );

  const apply = async (pluginIds: string[]) => {
    if (!bundle || !stackUrl) {
      return;
    }
    const typed = createRecord<Record<string, string>>();
    const omitted = createRecord<string[]>();
    for (const plugin of plugins.filter((report) => pluginIds.includes(report.pluginId))) {
      const values = createRecord<string>();
      for (const key of secretsToAsk(plugin)) {
        const value = secrets[choiceKey(plugin.pluginId, key)];
        if (value) {
          setOwn(values, key, value);
        }
      }
      setOwn(typed, plugin.pluginId, values);
      setOwn(
        omitted,
        plugin.pluginId,
        plugin.changes.filter((change) => !selection.isChangeSelected(plugin.pluginId, change)).map(topKey)
      );
    }
    setBusy(true);
    try {
      const report = await importSettingsBundle(
        {
          plugins: bundle.plugins
            .filter((plugin) => pluginIds.includes(plugin.pluginId))
            .map((plugin) => ({
              ...plugin,
              omittedKeys: [...plugin.omittedKeys, ...(getOwn(omitted, plugin.pluginId) ?? [])],
            })),
        },
        {
          dryRun: false,
          secrets: typed,
          message: t('unified-settings.copy.note', 'Imported from {{host}}', { host: stackUrl.host }),
        }
      );
      // A retry replaces only the plugins it ran again
      setResult((previous) =>
        previous
          ? {
              ...report,
              plugins: previous.plugins.map(
                (plugin) => report.plugins.find((retried) => retried.pluginId === plugin.pluginId) ?? plugin
              ),
            }
          : report
      );
      setStage('done');
      // The Apply button goes with the preview
      body.current?.focus();
    } finally {
      setBusy(false);
    }
  };

  const failed = (result?.plugins ?? [])
    .filter((plugin) => plugin.status === 'failed')
    .map((plugin) => plugin.pluginId);

  return (
    <Drawer title={t('unified-settings.copy.title', 'Import from another stack')} onClose={onClose} size="md">
      <div ref={body} tabIndex={-1} className={styles.body}>
        <Stack direction="column" gap={2}>
          {stage === 'connect' && (
            <>
              <Text color="secondary">
                <Trans i18nKey="unified-settings.copy.intro">
                  Opens the other stack in a pop-up, where you sign in and send its plugin settings here. You see what
                  would change first; nothing is saved until you apply. Secrets are never sent: you enter them here.
                </Trans>
              </Text>
              <Field
                noMargin
                label={t('unified-settings.copy.address', 'Address of the other stack')}
                description={t(
                  'unified-settings.copy.address-description',
                  'Include the sub-path when Grafana is served from one.'
                )}
              >
                <Input
                  id="copy-stack-address"
                  value={address}
                  placeholder={t('unified-settings.copy.address-placeholder', 'https://example.grafana.net')}
                  onChange={(event) => setAddress(event.currentTarget.value)}
                />
              </Field>
              {error && (
                <Alert severity="error" title={t('unified-settings.copy.error-title', 'Nothing was imported')}>
                  {error}
                </Alert>
              )}
              <Stack gap={1}>
                <Button disabled={!address.trim()} onClick={onConnect}>
                  {t('unified-settings.copy.connect', 'Connect')}
                </Button>
                <Button variant="secondary" onClick={onClose}>
                  {t('unified-settings.copy.cancel', 'Cancel')}
                </Button>
              </Stack>
            </>
          )}

          {stage === 'waiting' && (
            <>
              <Alert
                severity="info"
                title={t('unified-settings.copy.waiting-title', 'Waiting for {{host}}', { host: stackUrl?.host })}
              >
                {t('unified-settings.copy.waiting', 'Sign in to the other stack in the pop-up and send its settings.')}
              </Alert>
              <Stack>
                <Button variant="secondary" onClick={onCancelWait}>
                  {t('unified-settings.copy.cancel', 'Cancel')}
                </Button>
              </Stack>
            </>
          )}

          {stage === 'preview' && (
            <>
              {busy && !preview && (
                <LoadingPlaceholder text={t('unified-settings.copy.comparing', 'Comparing with this stack')} />
              )}
              {preview?.loadError && (
                <Alert
                  severity="error"
                  title={t('unified-settings.copy.load-error-title', 'The settings cannot be compared with this stack')}
                >
                  {preview.loadError}
                </Alert>
              )}
              {preview && !preview.loadError && (
                <>
                  <ImportSummary plugins={plugins} applied={false} changeCount={changeCount} />
                  <PluginList plugins={plugins} selection={selection} />
                </>
              )}
              {asked.length > 0 && (
                <Stack direction="column" gap={1}>
                  <Text element="h4" variant="h5">
                    {t('unified-settings.copy.secrets', 'Secrets')}
                  </Text>
                  <Text color="secondary" variant="bodySmall">
                    {t(
                      'unified-settings.copy.secrets-intro',
                      'Secret values are never sent. Enter the ones this stack should store; an optional one left empty stays unset.'
                    )}
                  </Text>
                  {asked.map(({ plugin, key, required }, index) => (
                    <Field
                      noMargin
                      key={choiceKey(plugin.pluginId, key)}
                      label={t('unified-settings.copy.secret-label', '{{plugin}} · {{field}}', {
                        plugin: plugin.title,
                        field: getOwn(plugin.fieldTitles, key) ?? key,
                        interpolation: { escapeValue: false },
                      })}
                      required={required}
                    >
                      <Input
                        id={`copy-secret-${index}`}
                        type="password"
                        autoComplete="new-password"
                        value={secrets[choiceKey(plugin.pluginId, key)] ?? ''}
                        onChange={(event) => {
                          const value = event.currentTarget.value;
                          setSecrets((typed) => ({ ...typed, [choiceKey(plugin.pluginId, key)]: value }));
                        }}
                      />
                    </Field>
                  ))}
                </Stack>
              )}
              {missing.length > 0 && (
                <Text color="secondary" variant="bodySmall">
                  {t('unified-settings.copy.missing', 'Enter the required secrets, or untick their plugins.')}
                </Text>
              )}
              <Stack gap={1}>
                <Button
                  disabled={busy || changeCount === 0 || missing.length > 0}
                  onClick={() => apply(writing.map((plugin) => plugin.pluginId))}
                >
                  {t('unified-settings.copy.apply', '', {
                    count: changeCount,
                    defaultValue_one: 'Apply {{count}} change',
                    defaultValue_other: 'Apply {{count}} changes',
                  })}
                </Button>
                <Button variant="secondary" onClick={onClose}>
                  {t('unified-settings.copy.cancel', 'Cancel')}
                </Button>
              </Stack>
            </>
          )}

          {stage === 'done' && result && (
            <>
              {result.loadError && (
                <Alert
                  severity="error"
                  title={t('unified-settings.copy.load-error-title', 'The settings cannot be compared with this stack')}
                >
                  {result.loadError}
                </Alert>
              )}
              {result.plugins.length > 0 && (
                <>
                  <ImportSummary plugins={result.plugins} applied changeCount={0} />
                  <PluginList plugins={result.plugins} />
                </>
              )}
              <Stack gap={1}>
                {failed.length > 0 && (
                  <Button disabled={busy} onClick={() => apply(failed)}>
                    {t('unified-settings.copy.retry', 'Retry failed')}
                  </Button>
                )}
                <Button variant="secondary" onClick={onClose}>
                  {t('unified-settings.copy.close', 'Close')}
                </Button>
              </Stack>
            </>
          )}
        </Stack>
      </div>
    </Drawer>
  );
}

const getStyles = () => ({
  // Takes focus back from the pop-up; it is not a control, so it shows no ring
  body: css({ outline: 'none' }),
});
