import { css } from '@emotion/css';
import { useEffect, useMemo, useState } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { type SettingsSchema } from '@grafana/runtime/internal';
import { Button, CodeEditor, ErrorBoundaryAlert, Stack, Text, useStyles2 } from '@grafana/ui';
import { MonacoDiffEditor } from 'app/core/components/MonacoDiffEditor/MonacoDiffEditor';

import { useSettingsEditor } from './form/SettingsEditor';
import { SettingsForm } from './form/SettingsForm';
import { type LoadedSettings } from './formState';
import { parseSettingsSchema, type SettingsModel } from './model';
import { isolatePreview, parsePreview } from './previewModel';
import { useBracketHighlighting } from './useBracketHighlighting';

const EMPTY_SETTINGS: LoadedSettings = { jsonData: {}, secureJsonFields: {}, annotations: {} };
const localSource = {
  initial: EMPTY_SETTINGS,
  toSettings: (settings: LoadedSettings) => settings,
  load: async () => EMPTY_SETTINGS,
  save: async (): Promise<LoadedSettings> => {
    throw new Error('Preview cannot save settings');
  },
  describeError: () => '',
};

export function SchemaPlayground({
  item,
  draft,
  onDraftChange,
}: {
  item: SettingsSchema;
  draft: string;
  onDraftChange: (value: string) => void;
}) {
  const styles = useStyles2(getStyles);
  const highlightEditor = useBracketHighlighting(styles.bracketColors, styles.activeBracket);
  const original = useMemo(() => JSON.stringify(item.spec.settings.spec, null, 2), [item]);
  const [preview, setPreview] = useState(() => ({ model: isolatePreview(parseSettingsSchema(item)), revision: 0 }));
  const [error, setError] = useState<string>();
  const [pending, setPending] = useState(false);
  const [showDiff, setShowDiff] = useState(false);
  const [copyStatus, setCopyStatus] = useState('');
  const [beforeReset, setBeforeReset] = useState<string>();
  const changed = draft !== original;

  const changeText = (value: string) => {
    if (value === draft) {
      return;
    }
    onDraftChange(value);
    setPending(true);
    setCopyStatus('');
  };
  const format = () => {
    try {
      changeText(JSON.stringify(JSON.parse(draft), null, 2));
    } catch {
      /* Diagnostics below retain the draft. */
    }
  };
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(draft);
      setCopyStatus(t('unified-settings.preview.copied', 'Schema copied'));
    } catch {
      setCopyStatus(t('unified-settings.preview.copy-failed', 'Could not copy. Select the JSON and copy it manually.'));
    }
  };

  useEffect(() => {
    const timer = window.setTimeout(() => {
      try {
        const model = isolatePreview(parsePreview(draft, item));
        setPreview((previous) => ({ model, revision: previous.revision + 1 }));
        setError(undefined);
      } catch (err) {
        setError(err instanceof Error ? err.message : t('unified-settings.preview.invalid', 'Invalid schema'));
      }
      setPending(false);
    }, 400);
    return () => window.clearTimeout(timer);
  }, [draft, item]);

  return (
    <Stack direction="column" gap={2}>
      <div className={styles.intro}>
        <Text element="h2">{t('unified-settings.preview.title', 'Settings playground')}</Text>
        <Text color="secondary">
          {t(
            'unified-settings.preview.help',
            'Shape the form in JSON. Preview it instantly. Your installed schema and saved settings stay untouched.'
          )}
        </Text>
      </div>
      <div className={styles.toolbar}>
        <Stack gap={1}>
          <Button
            variant="secondary"
            size="sm"
            icon="code-branch"
            aria-pressed={showDiff}
            onClick={() => setShowDiff(!showDiff)}
          >
            {showDiff
              ? t('unified-settings.preview.edit', 'Editor')
              : t('unified-settings.preview.diff', 'Review diff')}
          </Button>
          <Button variant="secondary" size="sm" disabled={pending || Boolean(error)} onClick={format}>
            {t('unified-settings.preview.format', 'Format')}
          </Button>
          <Button variant="secondary" size="sm" disabled={pending || Boolean(error)} onClick={copy}>
            {t('unified-settings.preview.copy', 'Copy definition')}
          </Button>
        </Stack>
        <Stack gap={1}>
          {beforeReset !== undefined && (
            <Button
              variant="secondary"
              size="sm"
              onClick={() => {
                changeText(beforeReset);
                setBeforeReset(undefined);
              }}
            >
              {t('unified-settings.preview.undo-reset', 'Undo reset')}
            </Button>
          )}
          <Button
            variant="secondary"
            size="sm"
            disabled={!changed}
            onClick={() => {
              setBeforeReset(draft);
              changeText(original);
            }}
          >
            {t('unified-settings.preview.reset', 'Reset example')}
          </Button>
        </Stack>
      </div>
      <div className={styles.columns}>
        <section className={styles.column} aria-label={t('unified-settings.preview.schema', 'Settings definition')}>
          <Text element="h3">
            {showDiff
              ? t('unified-settings.preview.diff-title', 'Installed → draft')
              : t('unified-settings.preview.schema', 'Settings definition')}
          </Text>
          <p>
            {t(
              'unified-settings.preview.hint',
              'Editing settings.spec · v0alpha1. Use the editor’s Tab focus mode to navigate out with Tab.'
            )}
          </p>
          <div hidden={showDiff}>
            <CodeEditor
              value={draft}
              language="json"
              height={600}
              showLineNumbers
              showMiniMap={false}
              wordWrap
              onChange={changeText}
              onEditorDidMount={highlightEditor}
              monacoOptions={{
                ariaLabel: t('unified-settings.preview.schema', 'Settings definition'),
                automaticLayout: true,
              }}
            />
          </div>
          {showDiff && (
            <MonacoDiffEditor
              onMount={(editor) => {
                highlightEditor(editor.getOriginalEditor());
                highlightEditor(editor.getModifiedEditor());
              }}
              original={original}
              modified={draft}
              language="json"
              height={600}
              inline
              options={{
                ariaLabel: t('unified-settings.preview.diff-label', 'Schema changes from installed to draft'),
              }}
            />
          )}
          <div role="status" aria-live="polite" aria-atomic="true" className={styles.status}>
            {pending ? (
              t('unified-settings.preview.pending', 'Checking schema…')
            ) : error ? (
              <>
                <strong>{t('unified-settings.preview.retained', 'Showing the last valid preview.')}</strong>
                <pre className={styles.error}>{error}</pre>
              </>
            ) : (
              copyStatus ||
              (changed
                ? t('unified-settings.preview.updated', 'Draft valid · preview updated')
                : t('unified-settings.preview.unchanged', 'Installed schema · no changes'))
            )}
          </div>
        </section>
        <section className={styles.column} aria-label={t('unified-settings.preview.form', 'Form preview')}>
          <Text element="h3">{t('unified-settings.preview.form', 'Form preview')}</Text>
          <p>
            {t(
              'unified-settings.preview.sample',
              'Try the controls with sample values. They reset when the schema changes.'
            )}
          </p>
          <div className={styles.preview}>
            <ErrorBoundaryAlert
              key={preview.revision}
              title={t('unified-settings.preview.render-error', 'This schema could not be displayed')}
            >
              <PreviewForm model={preview.model} />
            </ErrorBoundaryAlert>
          </div>
        </section>
      </div>
      <details className={styles.contract}>
        <summary>{t('unified-settings.preview.contract', 'Schema contract & preview limits')}</summary>
        <p>
          {t(
            'unified-settings.preview.contract-body',
            'Use type, properties, required, default, and bounds for data rules. Use x-grafana-widget, x-grafana-section, and x-grafana-when for presentation. The renderer checks its supported subset; a valid preview does not replace backend validation or schema linting.'
          )}
        </p>
        <p>
          {t(
            'unified-settings.preview.limits',
            'Only settings.spec is editable here. Secret declarations remain those of the installed plugin. Backend actions, live choices, custom plugin components, and managed-setting locks are not exercised. External controls are shown as read-only text. No values or drafts are persisted.'
          )}
        </p>
        <p>
          {t(
            'unified-settings.preview.apply',
            'To adopt a change, copy the schema into settings.spec in your plugin’s schema/v0alpha1.json, then lint, rebuild, and reload the plugin.'
          )}
        </p>
      </details>
    </Stack>
  );
}

function PreviewForm({ model }: { model: SettingsModel }) {
  const editor = useSettingsEditor(model, localSource);
  return (
    <SettingsForm
      model={model}
      openSections={editor.openSections}
      onToggleSection={editor.toggleSection}
      ctx={{ ...editor, actionResults: {}, hasStatusField: false, runAction: () => {} }}
    />
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  bracketColors: ['yellow', 'purple', 'blue', 'orange', 'green'].map((color) =>
    css({ color: `${theme.visualization.getColorByName(color)} !important` })
  ),
  activeBracket: css({
    outline: `1px solid ${theme.colors.text.secondary}`,
    backgroundColor: theme.colors.action.hover,
    borderRadius: theme.shape.radius.default,
  }),
  intro: css({ display: 'flex', flexDirection: 'column', gap: theme.spacing(1) }),
  toolbar: css({ display: 'flex', justifyContent: 'space-between', flexWrap: 'wrap', gap: theme.spacing(1) }),
  preview: css({
    height: 600,
    overflow: 'auto',
    padding: theme.spacing(2),
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
  }),
  contract: css({
    borderTop: `1px solid ${theme.colors.border.weak}`,
    paddingTop: theme.spacing(2),
    color: theme.colors.text.secondary,
    '& summary': { cursor: 'pointer' },
  }),
  columns: css({
    display: 'grid',
    gridTemplateColumns: 'repeat(auto-fit, minmax(min(100%, 380px), 1fr))',
    gap: theme.spacing(3),
    width: '100%',
  }),
  column: css({ minWidth: 0 }),
  status: css({ marginTop: theme.spacing(1) }),
  error: css({ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', color: theme.colors.error.text }),
});
