import { css } from '@emotion/css';
import { useEffect, useMemo, useState } from 'react';

import { useAssistant } from '@grafana/assistant';
import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { type SettingsSchema } from '@grafana/runtime/internal';
import { Button, CodeEditor, ErrorBoundaryAlert, Stack, Text, useStyles2 } from '@grafana/ui';
import { MonacoDiffEditor } from 'app/core/components/MonacoDiffEditor/MonacoDiffEditor';

import { type DraftProposal, PlaygroundAssistant } from './PlaygroundAssistant';
import { useSettingsEditor } from './form/SettingsEditor';
import { SettingsForm } from './form/SettingsForm';
import { type LoadedSettings } from './formState';
import { jsonEditorOptions } from './jsonEditorOptions';
import { type SettingsModel } from './model';
import { resolvePreview } from './previewModel';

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
  const { isAvailable: assistantAvailable } = useAssistant();
  const original = useMemo(() => JSON.stringify(item.spec.settings.spec, null, 2), [item]);
  const [preview, setPreview] = useState(() => resolvePreview(draft, item));
  const pending = preview.draft !== draft || preview.item !== item;
  const error = preview.error;
  const [showDiff, setShowDiff] = useState(false);
  const [copyFeedback, setCopyFeedback] = useState<{ draft: string; message: string }>();
  const [beforeReset, setBeforeReset] = useState<string>();
  const [assistant, setAssistant] = useState<{ base: string; item: SettingsSchema; proposal?: DraftProposal }>();
  const activeAssistant = assistant?.base === draft && assistant.item === item ? assistant : undefined;
  const proposal = activeAssistant?.proposal;
  const changed = draft !== original;

  const changeText = (value: string) => {
    if (value !== draft) {
      onDraftChange(value);
      setCopyFeedback(undefined);
      setAssistant(undefined);
    }
  };
  const format = () => {
    try {
      changeText(JSON.stringify(JSON.parse(draft), null, 2));
    } catch {
      /* Diagnostics below retain the draft. */
    }
  };
  const copy = async () => {
    const feedback = { draft, message: '' };
    const showFeedback = (message: string) =>
      setCopyFeedback((current) => (current === feedback ? { ...feedback, message } : current));
    setCopyFeedback(feedback);
    try {
      await navigator.clipboard.writeText(draft);
      showFeedback(t('unified-settings.preview.copied', 'Schema copied'));
    } catch {
      showFeedback(t('unified-settings.preview.copy-failed', 'Could not copy. Select the JSON and copy it manually.'));
    }
  };

  useEffect(() => {
    const timer = pending
      ? window.setTimeout(() => setPreview((previous) => resolvePreview(draft, item, previous)), 400)
      : undefined;
    return () => window.clearTimeout(timer);
  }, [draft, item, pending]);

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
      {proposal ? (
        <Stack gap={1} wrap="wrap">
          <Button
            onClick={() => {
              changeText(proposal.draft);
              setPreview((previous) => resolvePreview(proposal.draft, item, previous));
              setShowDiff(false);
            }}
          >
            {t('unified-settings.assistant.apply', 'Apply to draft')}
          </Button>
          <Button variant="secondary" onClick={() => setAssistant(undefined)}>
            {t('unified-settings.assistant.discard', 'Discard proposal')}
          </Button>
        </Stack>
      ) : (
        <div className={styles.toolbar}>
          <Stack gap={1}>
            <Button
              variant="secondary"
              size="sm"
              icon="code-branch"
              aria-pressed={showDiff}
              onClick={() => setShowDiff((previous) => !previous)}
            >
              {showDiff
                ? t('unified-settings.preview.edit', 'Editor')
                : t('unified-settings.preview.diff', 'Review diff')}
            </Button>
            <Button variant="secondary" size="sm" onClick={format}>
              {t('unified-settings.preview.format', 'Format')}
            </Button>
            <Button variant="secondary" size="sm" onClick={copy}>
              {t('unified-settings.preview.copy', 'Copy definition')}
            </Button>
            {assistantAvailable &&
              !activeAssistant &&
              preview.model.fields.some((field) => field.path.length === 1 && !field.secret) && (
                <Button
                  variant="secondary"
                  size="sm"
                  icon="ai-sparkle"
                  disabled={pending || Boolean(error)}
                  onClick={() => setAssistant({ base: draft, item })}
                >
                  {t('unified-settings.assistant.open', 'Ask Assistant')}
                </Button>
              )}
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
      )}
      {activeAssistant && !proposal && (
        <PlaygroundAssistant
          draft={draft}
          item={item}
          model={preview.model}
          onCancel={() => setAssistant(undefined)}
          onProposal={(proposal) => {
            setAssistant((current) => (current === activeAssistant ? { ...activeAssistant, proposal } : current));
          }}
        />
      )}
      <div className={styles.columns}>
        <section className={styles.column} aria-label={t('unified-settings.preview.schema', 'Settings definition')}>
          <Text element="h3">
            {proposal
              ? t('unified-settings.assistant.diff', 'Draft → Assistant proposal')
              : showDiff
                ? t('unified-settings.preview.diff-title', 'Installed → draft')
                : t('unified-settings.preview.schema', 'Settings definition')}
          </Text>
          <p>
            {t(
              'unified-settings.preview.hint',
              'Editing settings.spec · v0alpha1. Use the editor’s Tab focus mode to navigate out with Tab.'
            )}
          </p>
          <div hidden={showDiff || Boolean(proposal)}>
            <CodeEditor
              value={draft}
              language="json"
              height={600}
              showLineNumbers
              showMiniMap={false}
              wordWrap
              onChange={changeText}
              monacoOptions={{
                ...jsonEditorOptions,
                ariaLabel: t('unified-settings.preview.schema', 'Settings definition'),
                automaticLayout: true,
              }}
            />
          </div>
          {(showDiff || proposal) && (
            <MonacoDiffEditor
              original={proposal ? draft : original}
              modified={proposal?.draft ?? draft}
              language="json"
              height={600}
              inline
              options={{
                ...jsonEditorOptions,
                ariaLabel: proposal
                  ? t('unified-settings.assistant.diff-label', 'Settings definition changes proposed by Assistant')
                  : t('unified-settings.preview.diff-label', 'Schema changes from installed to draft'),
              }}
            />
          )}
          <div role="status" aria-live="polite" aria-atomic="true" className={styles.status}>
            {proposal ? (
              t('unified-settings.assistant.ready', 'Assistant proposal ready for review.')
            ) : pending ? (
              t('unified-settings.preview.pending', 'Checking schema…')
            ) : error ? (
              <>
                <strong>{t('unified-settings.preview.retained', 'Showing the last valid preview.')}</strong>
                <pre className={styles.error}>{error}</pre>
              </>
            ) : changed ? (
              t('unified-settings.preview.updated', 'Draft valid · preview updated')
            ) : (
              t('unified-settings.preview.unchanged', 'Installed schema · no changes')
            )}
            {!proposal && copyFeedback?.draft === draft && copyFeedback.message && <div>{copyFeedback.message}</div>}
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
              key={proposal ? 'proposal' : preview.revision}
              title={t('unified-settings.preview.render-error', 'This schema could not be displayed')}
            >
              <PreviewForm model={proposal?.model ?? preview.model} />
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
