import { css } from '@emotion/css';
import { isEqual } from 'lodash';
import { type SyntheticEvent, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useAsyncRetry } from 'react-use';

import { type GrafanaTheme2, type PluginMeta } from '@grafana/data';
import { t } from '@grafana/i18n';
import { getPluginSettings, isFetchError, logWarning, updateAppPluginSettings } from '@grafana/runtime';
import { Alert, Button, Icon, LoadingPlaceholder, Stack, useStyles2 } from '@grafana/ui';
import { contextSrv } from 'app/core/services/context_srv';
import { isOnPrem } from 'app/core/utils/isOnPrem';

import { FormPrompt } from '../../../core/components/FormPrompt/FormPrompt';
import { type SettingsSchemaItem } from '../types';

import { fieldInputId } from './form/SettingsFieldRow';
import { SettingsForm } from './form/SettingsForm';
import { runSettingsAction, type ActionResult } from './form/actions';
import { fieldDomId } from './form/ids';
import { type FieldLock, type FieldRenderContext } from './form/types';
import { useDeepLink } from './form/useDeepLink';
import { buildInitialSecureState, buildInitialValues, buildPayload, isDirty, type LoadedSettings } from './formState';
import { parseSettingsSchema, type SettingsAction, type SettingsField, type SettingsModel } from './model';
import { getIn, getOwn, isObject, setIn, setOwn, type Values } from './paths';
import {
  isFieldVisible,
  mapServerErrors,
  validateSettings,
  type SecureFieldState,
  type SecureState,
  type SettingsErrors,
} from './validation';

interface Props {
  pluginId: string;
  item: SettingsSchemaItem;
}

async function loadSettings(pluginId: string): Promise<LoadedSettings> {
  const meta = await getPluginSettings(pluginId);
  return fromMeta(meta);
}

function fromMeta(meta: Partial<PluginMeta>, fallback?: LoadedSettings): LoadedSettings {
  return {
    enabled: meta.enabled ?? fallback?.enabled ?? true,
    pinned: meta.pinned ?? fallback?.pinned ?? false,
    jsonData: isObject(meta.jsonData) ? meta.jsonData : (fallback?.jsonData ?? {}),
    secureJsonFields: meta.secureJsonFields ?? fallback?.secureJsonFields ?? {},
  };
}

/**
 * The body of a schema-declared settings page: loads the current values, renders the form the schema describes and
 * saves it through the plugin settings API. The hub supplies the page chrome, title and description.
 */
export function SchemaSettings({ pluginId, item }: Props) {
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
  return <LoadedSettingsPage pluginId={pluginId} model={model} />;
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

function LoadedSettingsPage({ pluginId, model }: { pluginId: string; model: SettingsModel }) {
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
  return <SettingsEditor key={pluginId} model={model} pluginId={pluginId} initial={state.value} />;
}

interface EditorProps {
  model: SettingsModel;
  pluginId: string;
  initial: LoadedSettings;
}

interface PostSaveResult {
  action: SettingsAction;
  result: ActionResult;
}

function lockOf(field: SettingsField): FieldLock | undefined {
  // Grafana Cloud pushes managed values; anywhere else they are ordinary settings
  if (field.managed === 'cloud' && !isOnPrem()) {
    return 'cloud';
  }
  if (field.requires && !contextSrv.hasPermission(field.requires)) {
    return 'permission';
  }
  return field.readOnly ? 'readonly' : undefined;
}

function SettingsEditor({ model, pluginId, initial }: EditorProps) {
  const styles = useStyles2(getStyles);
  const [loaded, setLoaded] = useState(initial);
  const baseline = useMemo(() => buildInitialValues(model, loaded.jsonData), [model, loaded]);
  const [values, setValues] = useState<Values>(baseline);
  const [secure, setSecureState] = useState<SecureState>(() => buildInitialSecureState(model, loaded.secureJsonFields));
  const [errors, setErrors] = useState<SettingsErrors>({});
  const [summary, setSummary] = useState<{ title: string; details: string[] } | undefined>();
  const [saving, setSaving] = useState(false);
  const [formVersion, setFormVersion] = useState(0);
  const [openSections, setOpenSections] = useState<Record<string, boolean>>({});
  const [actionResults, setActionResults] = useState<Record<string, ActionResult>>({});
  const [statusActionId, setStatusActionId] = useState<string | undefined>();
  const [postSave, setPostSave] = useState<PostSaveResult | undefined>();
  const [needsReload, setNeedsReload] = useState(false);
  const [justSaved, setJustSaved] = useState(false);
  const formRef = useRef<HTMLFormElement>(null);
  const statusRef = useRef<HTMLSpanElement>(null);

  const dirty = isDirty(baseline, values, secure);
  const dirtyRef = useRef(dirty);
  useEffect(() => {
    dirtyRef.current = dirty;
  }, [dirty]);

  const openSection = useCallback(
    (sectionId: string) => setOpenSections((open) => ({ ...open, [sectionId]: true })),
    []
  );
  const toggleSection = useCallback(
    (sectionId: string) => setOpenSections((open) => ({ ...open, [sectionId]: !open[sectionId] })),
    []
  );
  const highlightKey = useDeepLink(model, true, openSection);

  // Sections open on the next render, so focus after it
  const focusField = useCallback(
    (key: string) =>
      requestAnimationFrame(() => {
        const field = getOwn(model.fieldsByKey, key);
        const control =
          (field && document.getElementById(fieldInputId(field))) ??
          document.getElementById(fieldDomId(key))?.querySelector<HTMLElement>('input, textarea, button');
        (control ?? formRef.current)?.focus();
      }),
    [model]
  );

  const reset = useCallback(
    (next: LoadedSettings) => {
      setLoaded(next);
      setValues(buildInitialValues(model, next.jsonData));
      setSecureState(buildInitialSecureState(model, next.secureJsonFields));
      setErrors({});
      setSummary(undefined);
      setJustSaved(false);
    },
    [model]
  );

  /** Fields keep local state (key value rows), so discarding remounts them */
  const discard = useCallback(() => {
    reset(loaded);
    setFormVersion((v) => v + 1);
  }, [reset, loaded]);

  // The Discard button disables itself, which would drop keyboard focus to the page
  const discardAndRefocus = () => {
    discard();
    const first = model.fields.find((field) => field.kind !== 'status' && isFieldVisible(field, baseline));
    focusField(first?.key ?? '');
  };

  // Same for Save: it disables once everything is saved
  useEffect(() => {
    if (!justSaved) {
      return undefined;
    }
    const frame = requestAnimationFrame(() => {
      if (!document.activeElement || document.activeElement === document.body) {
        statusRef.current?.focus();
      }
    });
    return () => cancelAnimationFrame(frame);
  }, [justSaved]);

  const setValue = useCallback((field: SettingsField, value: unknown) => {
    setValues((current) => setIn(current, field.path, value));
    setJustSaved(false);
    setErrors(({ [field.key]: _cleared, ...rest }) => rest);
  }, []);

  const setSecure = useCallback((field: SettingsField, patch: Partial<SecureFieldState>) => {
    setSecureState((current) => ({
      ...current,
      [field.key]: { ...(getOwn(current, field.key) ?? { configured: false }), ...patch },
    }));
    setJustSaved(false);
    setErrors(({ [field.key]: _cleared, ...rest }) => rest);
  }, []);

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

  // Stable, so memoised rows are not re-rendered on every keystroke elsewhere
  const runActionFromField = useCallback(
    (action: SettingsAction) => {
      void runAction(action, dirtyRef.current);
    },
    [runAction]
  );

  const save = async (event: SyntheticEvent) => {
    event.preventDefault();
    if (saving || !dirty) {
      return;
    }
    setSummary(undefined);
    setPostSave(undefined);

    const isEditable = (field: SettingsField) => lockOf(field) === undefined;
    const clientErrors = validateSettings(model, values, secure, { isEditable });
    setErrors(clientErrors);
    const invalidFields = model.fields.filter((field) => Object.hasOwn(clientErrors, field.key));
    if (invalidFields.length > 0) {
      for (const field of invalidFields) {
        openSection(field.sectionId);
      }
      setSummary({
        title: t('unified-settings.save.invalid', 'Some settings need your attention'),
        details: invalidFields.map((field) => `${field.title}: ${getOwn(clientErrors, field.key)}`),
      });
      focusField(invalidFields[0].key);
      return;
    }

    setSaving(true);
    const payload = buildPayload(model, loaded, values, secure, isEditable);
    const reloadChanged = model.fields.some(
      (field) => field.reload && !isEqual(getIn(baseline, field.path), getIn(values, field.path))
    );
    try {
      const updated = await updateAppPluginSettings(pluginId, payload);
      const secureJsonFields = { ...loaded.secureJsonFields };
      for (const [key, value] of Object.entries(payload.secureJsonData)) {
        setOwn(secureJsonFields, key, value !== '');
      }
      reset(fromMeta(updated ?? {}, { ...payload, secureJsonFields }));
      if (reloadChanged) {
        setNeedsReload(true);
      }
      setJustSaved(true);
      if (model.postSaveCheck) {
        const action = model.postSaveCheck;
        setPostSave({ action, result: { status: 'running' } });
        const result = await runAction(action, false);
        setPostSave({ action, result });
      }
    } catch (err) {
      const mapped = mapServerErrors(err, model);
      setErrors(mapped.errors);
      const first = model.fields.find((field) => Object.hasOwn(mapped.errors, field.key));
      if (first) {
        openSection(first.sectionId);
        focusField(first.key);
      }
      setSummary({
        title:
          mapped.message ??
          (err instanceof Error ? err.message : t('unified-settings.save.failed', 'The settings could not be saved')),
        details: mapped.unmatched,
      });
    } finally {
      setSaving(false);
    }
  };

  const editable = model.fields.filter((field) => field.kind !== 'status' && !field.readOnly);
  const sharedReloadHint = editable.length > 1 && editable.every((field) => field.reload);

  const ctx: FieldRenderContext = {
    values,
    errors,
    secure,
    dirty,
    setValue,
    setSecure,
    lockOf,
    onCloud: !isOnPrem(),
    actionResults,
    statusResult: statusActionId ? getOwn(actionResults, statusActionId) : undefined,
    hasStatusField: model.fields.some((field) => field.kind === 'status'),
    runAction: runActionFromField,
    highlightKey,
    sharedReloadHint,
  };

  return (
    <form
      ref={formRef}
      tabIndex={-1}
      onSubmit={save}
      noValidate
      className={styles.form}
      aria-label={model.title ?? model.pluginId}
    >
      <FormPrompt confirmRedirect={dirty} onDiscard={discard} />
      {summary && (
        <Alert severity="error" title={summary.title} onRemove={() => setSummary(undefined)}>
          {summary.details.length > 0 && (
            <ul className={styles.details}>
              {summary.details.map((detail) => (
                <li key={detail}>{detail}</li>
              ))}
            </ul>
          )}
        </Alert>
      )}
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
      <SettingsForm
        key={formVersion}
        model={model}
        ctx={ctx}
        openSections={openSections}
        onToggleSection={toggleSection}
      />
      <div className={styles.footer}>
        <Stack alignItems="center" gap={1.5} wrap="wrap">
          <Button type="submit" disabled={!dirty || saving} icon={saving ? 'spinner' : undefined}>
            {saving ? t('unified-settings.save.saving', 'Saving…') : t('unified-settings.save.button', 'Save')}
          </Button>
          <Button type="button" variant="secondary" disabled={!dirty || saving} onClick={discardAndRefocus}>
            {t('unified-settings.save.discard', 'Discard changes')}
          </Button>
          {/* Always mounted so assistive technology announces the change of state */}
          <span ref={statusRef} tabIndex={-1} role="status" aria-live="polite" className={styles.footerNote}>
            {dirty && (
              <>
                <span aria-hidden="true" className={styles.unsavedDot} />
                {t('unified-settings.save.unsaved', 'Unsaved changes')}
              </>
            )}
            {!dirty && justSaved && (
              <>
                <Icon name="check" className={styles.savedIcon} />
                {t('unified-settings.save.saved', 'Saved')}
              </>
            )}
          </span>
        </Stack>
      </div>
    </form>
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

const getStyles = (theme: GrafanaTheme2) => ({
  form: css({
    display: 'flex',
    flexDirection: 'column',
    gap: theme.spacing(2),
    maxWidth: 720,
    '&:focus': { outline: 'none' },
  }),
  details: css({ margin: 0, paddingLeft: theme.spacing(2) }),
  footer: css({
    position: 'sticky',
    bottom: 0,
    zIndex: theme.zIndex.navbarFixed,
    marginTop: theme.spacing(2),
    padding: theme.spacing(2, 0),
    // The page card's own colour, which differs from `primary` under the visual design refresh
    background: theme.colors.background.page,
    borderTop: `1px solid ${theme.colors.border.weak}`,
  }),
  footerNote: css({
    display: 'inline-flex',
    alignItems: 'center',
    gap: theme.spacing(1),
    color: theme.colors.text.primary,
    fontWeight: theme.typography.fontWeightMedium,
  }),
  unsavedDot: css({
    width: 8,
    height: 8,
    borderRadius: theme.shape.radius.circle,
    background: theme.colors.warning.main,
  }),
  savedIcon: css({ color: theme.colors.success.text, marginRight: theme.spacing(0.5) }),
});
