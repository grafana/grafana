import { isEqual } from 'lodash';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useAsync, useAsyncRetry } from 'react-use';

import { t } from '@grafana/i18n';
import { isFetchError, logWarning } from '@grafana/runtime';
import {
  getPluginSettingsObject,
  loadSettingsSchema,
  type SettingsSchema,
  updatePluginSettingsObject,
} from '@grafana/runtime/internal';
import { Alert, Button, LoadingPlaceholder, Stack } from '@grafana/ui';

import { SchemaPlayground } from './SchemaPlayground';
import { SettingsEditorForm, type SettingsEditorSource, useSettingsEditor } from './form/SettingsEditor';
import { runSettingsAction, type ActionResult } from './form/actions';
import { fromSettingsObject, type LoadedSettings, type SettingsPayload } from './formState';
import { SettingsHistory } from './history/SettingsHistory';
import { parseSettingsSchema, type SettingsAction, type SettingsModel } from './model';
import { getIn, getOwn, type Values } from './paths';

async function loadSettings(pluginId: string): Promise<LoadedSettings> {
  return fromSettingsObject(await getPluginSettingsObject(pluginId));
}

/**
 * The body of a schema-declared settings page: loads the plugin's SettingsSchema and the current values, renders
 * the form the schema describes and saves it through the plugin settings API. The hub supplies the page chrome,
 * title and description.
 */
export function SchemaSettings({ pluginId }: { pluginId: string }) {
  const schema = useAsync(() => loadSettingsSchema(pluginId), [pluginId]);

  if (schema.loading) {
    return <LoadingPlaceholder text={t('unified-settings.page.schema-loading', 'Loading settings…')} />;
  }
  if (!schema.value) {
    return (
      <Alert severity="error" title={t('unified-settings.page.schema-unavailable-title', 'Settings unavailable')}>
        {t('unified-settings.page.schema-unavailable-body', 'The settings schema of this plugin could not be loaded.')}
      </Alert>
    );
  }
  return <SchemaForm pluginId={pluginId} item={schema.value} />;
}

function SchemaForm({ pluginId, item }: { pluginId: string; item: SettingsSchema }) {
  const model = useMemo(() => parseSettingsSchema(item), [item]);

  useEffect(() => {
    if (model.issues.length > 0) {
      // Plugin authors read these in the console; users cannot act on them
      logWarning('Unified settings: schema has issues', {
        pluginId,
        issues: model.issues.map((issue) => `${issue.path}: ${issue.message}`).join('\n'),
      });
    }
  }, [model, pluginId]);

  if (model.fields.length === 0) {
    // A schema that lost every field to problems is not the same as a plugin with nothing to configure
    return model.issues.length > 0 ? (
      <Alert
        severity="warning"
        title={t('unified-settings.page.unusable-title', 'The settings schema of this plugin could not be used')}
      >
        {t(
          'unified-settings.page.unusable-body',
          'None of the settings it declares could be shown. Ask the plugin author to check its settings schema.'
        )}
      </Alert>
    ) : (
      <Alert severity="info" title={t('unified-settings.page.empty-title', 'Nothing to configure')}>
        {t('unified-settings.page.empty-body', 'This plugin does not declare any settings that can be shown here.')}
      </Alert>
    );
  }
  return <LoadedSettingsPage pluginId={pluginId} model={model} item={item} />;
}

/** `getPluginSettings` wraps most failures in an Error whose cause is the fetch error */
function describeLoadError(err: unknown): string {
  const cause = err instanceof Error && err.cause ? err.cause : err;
  if (isFetchError(cause)) {
    if (cause.status === 401 || cause.status === 403) {
      return t('unified-settings.page.load-denied', 'You do not have access to the settings of this plugin.');
    }
    if (cause.status === 404) {
      return t('unified-settings.page.load-missing', 'This plugin is not installed or not enabled.');
    }
    if (typeof cause.data?.message === 'string') {
      return cause.data.message;
    }
  }
  return err instanceof Error && err.message
    ? err.message
    : t('unified-settings.page.load-unknown', 'Check your connection and try again.');
}

function LoadedSettingsPage({
  pluginId,
  model,
  item,
}: {
  pluginId: string;
  model: SettingsModel;
  item: SettingsSchema;
}) {
  const state = useAsyncRetry(() => loadSettings(pluginId), [pluginId]);

  if (state.loading) {
    return <LoadingPlaceholder text={t('unified-settings.page.loading', 'Loading settings…')} />;
  }
  if (state.error || !state.value) {
    return (
      <Alert severity="error" title={t('unified-settings.page.load-failed', 'Settings could not be loaded')}>
        <Stack direction="column" alignItems="flex-start" gap={1}>
          <span>{describeLoadError(state.error)}</span>
          <Button type="button" variant="secondary" onClick={state.retry}>
            {t('unified-settings.page.retry', 'Try again')}
          </Button>
        </Stack>
      </Alert>
    );
  }
  return <SchemaEditor key={pluginId} model={model} pluginId={pluginId} initial={state.value} item={item} />;
}

interface EditorProps {
  item: SettingsSchema;
  model: SettingsModel;
  pluginId: string;
  initial: LoadedSettings;
}

interface PostSaveResult {
  action: SettingsAction;
  result: ActionResult;
}

const asSettings = (loaded: LoadedSettings) => loaded;

function SchemaEditor({ model, pluginId, initial, item }: EditorProps) {
  const [previewing, setPreviewing] = useState(false);
  const [previewDraft, setPreviewDraft] = useState(() => JSON.stringify(item.spec.settings.spec, null, 2));
  const [actionResults, setActionResults] = useState<Record<string, ActionResult>>({});
  const [statusActionId, setStatusActionId] = useState<string | undefined>();
  const [postSave, setPostSave] = useState<PostSaveResult | undefined>();
  const [needsReload, setNeedsReload] = useState(false);

  const runAction = useCallback(
    async (action: SettingsAction, unsaved: boolean): Promise<ActionResult> => {
      setActionResults((results) => ({ ...results, [action.id]: { status: 'running' } }));
      if (action.resultTo === 'status') {
        setStatusActionId(action.id);
      }
      const result = await runSettingsAction(pluginId, action, unsaved);
      setActionResults((results) => ({ ...results, [action.id]: result }));
      return result;
    },
    [pluginId]
  );

  const source: SettingsEditorSource<LoadedSettings> = {
    initial,
    toSettings: asSettings,
    load: () => loadSettings(pluginId),
    save: async (loaded: LoadedSettings, payload: SettingsPayload) => {
      setPostSave(undefined);
      const { settings } = await updatePluginSettingsObject(pluginId, payload, {
        resourceVersion: loaded.resourceVersion,
      });
      return settings ? fromSettingsObject(settings) : loadSettings(pluginId);
    },
    describeError: describeLoadError,
    onSaved: (before: Values, after: Values) => {
      if (model.fields.some((field) => field.reload && !isEqual(getIn(before, field.path), getIn(after, field.path)))) {
        setNeedsReload(true);
      }
      const action = model.postSaveCheck;
      if (action) {
        setPostSave({ action, result: { status: 'running' } });
        void runAction(action, false).then((result) => setPostSave({ action, result }));
      }
    },
  };
  const editor = useSettingsEditor(model, source);
  const dirtyRef = useRef(editor.dirty);
  useEffect(() => {
    dirtyRef.current = editor.dirty;
  }, [editor.dirty]);

  // Stable, so memoised rows are not re-rendered on every keystroke elsewhere
  const runActionFromField = useCallback(
    (action: SettingsAction) => {
      void runAction(action, dirtyRef.current);
    },
    [runAction]
  );

  return (
    <Stack direction="column" gap={2}>
      {pluginId === 'grafana-pocsettings-app' && (
        <div>
          <Button
            variant="secondary"
            aria-expanded={previewing}
            disabled={!previewing && (editor.dirty || editor.saving)}
            onClick={() => setPreviewing((previous) => !previous)}
          >
            {previewing
              ? t('unified-settings.preview.close', 'Back to settings')
              : t('unified-settings.preview.open', 'Edit schema')}
          </Button>
          {!previewing && editor.dirty && (
            <p>
              {t(
                'unified-settings.preview.unsaved',
                'Save or discard your settings changes before opening the schema preview.'
              )}
            </p>
          )}
        </div>
      )}
      {previewing ? (
        <SchemaPlayground item={item} draft={previewDraft} onDraftChange={setPreviewDraft} />
      ) : (
        <SettingsEditorForm
          model={model}
          editor={editor}
          ariaLabel={model.title ?? model.pluginId}
          actions={{
            actionResults,
            statusResult: statusActionId ? getOwn(actionResults, statusActionId) : undefined,
            hasStatusField: model.fields.some((field) => field.kind === 'status'),
            runAction: runActionFromField,
            resourcesPluginId: pluginId,
          }}
          alerts={
            <>
              {postSave && <PostSaveAlert result={postSave} onRemove={() => setPostSave(undefined)} />}
              {needsReload && (
                <Alert
                  severity="info"
                  title={t('unified-settings.reload.title', 'Reload to apply')}
                  onRemove={() => setNeedsReload(false)}
                >
                  <Stack direction="column" alignItems="flex-start" gap={1}>
                    <span>
                      {t(
                        'unified-settings.reload.body',
                        'Some of the settings you saved only take effect after the page is reloaded.'
                      )}
                    </span>
                    <Button type="button" variant="secondary" size="sm" onClick={() => window.location.reload()}>
                      {t('unified-settings.reload.button', 'Reload page')}
                    </Button>
                  </Stack>
                </Alert>
              )}
            </>
          }
          footerActions={
            <SettingsHistory
              pluginId={pluginId}
              model={model}
              dirty={editor.dirty}
              describeError={describeLoadError}
              onReverted={(settings) => editor.resetTo(fromSettingsObject(settings))}
            />
          }
        />
      )}
    </Stack>
  );
}

function PostSaveAlert({ result, onRemove }: { result: PostSaveResult; onRemove: () => void }) {
  const { action, result: outcome } = result;
  if (outcome.status === 'running') {
    return (
      <Alert
        severity="info"
        title={t('unified-settings.post-save.running', 'Running {{label}}…', { label: action.label })}
      />
    );
  }
  const ok = outcome.status === 'success';
  return (
    <Alert
      severity={ok ? 'success' : 'warning'}
      title={
        ok
          ? t('unified-settings.post-save.passed', '{{label}} succeeded', { label: action.label })
          : t('unified-settings.post-save.failed', '{{label}} failed', { label: action.label })
      }
      onRemove={onRemove}
    >
      {outcome.message ??
        (ok
          ? t('unified-settings.post-save.passed-body', 'The saved settings work.')
          : t('unified-settings.post-save.failed-body', 'The settings were saved, but the check did not pass.'))}
    </Alert>
  );
}
