import { css } from '@emotion/css';
import { type ReactNode, type SyntheticEvent, useCallback, useEffect, useId, useMemo, useState } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Alert, Button, Icon, Stack, useStyles2 } from '@grafana/ui';
import { FormPrompt } from 'app/core/components/FormPrompt/FormPrompt';
import { contextSrv } from 'app/core/services/context_srv';

import {
  buildInitialSecureState,
  buildInitialValues,
  buildPayload,
  isDirty,
  type LoadedSettings,
  type SettingsPayload,
} from '../formState';
import { type SettingsField, type SettingsModel } from '../model';
import { getOwn, setIn, type Values } from '../paths';
import { buildFieldManagement, type FieldManagement, readProvenance } from '../provenance';
import {
  isFieldVisible,
  type MappedServerErrors,
  mapServerErrors,
  PLUGIN_SETTINGS_ERROR_PREFIXES,
  type SecureFieldState,
  type SecureState,
  type SettingsErrors,
  validateSettings,
} from '../validation';

import { ConflictAlert } from './ConflictAlert';
import { fieldInputId } from './SettingsFieldRow';
import { SettingsForm } from './SettingsForm';
import { fieldDomId } from './ids';
import { type FieldLock, type FieldRenderContext } from './types';
import { useDeepLink } from './useDeepLink';

export interface SaveSummary {
  title: string;
  details: string[];
}

/** Where an editor's object comes from and goes to. `T` is whatever the source loads; the form sees `toSettings`. */
export interface SettingsEditorSource<T> {
  initial: T;
  toSettings: (loaded: T) => LoadedSettings;
  /** Reads the stored object again, after a conflict */
  load: () => Promise<T>;
  /** Writes the edits made on top of `loaded`; resolves to what is stored after */
  save: (loaded: T, payload: SettingsPayload) => Promise<T>;
  /** Stripped from the `field` of server causes to get field keys */
  errorPrefixes?: string[];
  /** A failure the server did not explain field by field, for the summary */
  describeError: (err: unknown) => string;
  /** Runs after a successful save, with the values before and after it */
  onSaved?: (before: Values, after: Values) => void;
}

/**
 * The summary of a rejected save. With field errors it reads like the client validation, each line naming the
 * field by its title; the server's overall message would only repeat them in Kubernetes terms.
 */
export function saveFailureSummary(model: SettingsModel, mapped: MappedServerErrors, fallback: string): SaveSummary {
  const fieldLines = model.fields
    .filter((field) => Object.hasOwn(mapped.errors, field.key))
    .map((field) => `${field.title}: ${getOwn(mapped.errors, field.key)}`);
  if (fieldLines.length > 0) {
    return {
      title: t('unified-settings.save.invalid', 'Some settings need your attention'),
      details: [...fieldLines, ...mapped.unmatched],
    };
  }
  if (mapped.unmatched.length > 0) {
    return { title: t('unified-settings.save.failed', 'The settings could not be saved'), details: mapped.unmatched };
  }
  return { title: t('unified-settings.save.failed', 'The settings could not be saved'), details: [fallback] };
}

/** State and handlers of one editor; `SettingsEditorForm` renders them */
export interface SettingsEditorState<T> {
  /** The stored object the edits are made on, as the source loaded it */
  loaded: T;
  settings: LoadedSettings;
  values: Values;
  secure: SecureState;
  errors: SettingsErrors;
  /** Messages plugin components reported for their own fields; they block Save */
  componentErrors: SettingsErrors;
  dirty: boolean;
  /** DOM ids of the elements the editor moves focus to */
  ids: EditorIds;
  saving: boolean;
  justSaved: boolean;
  summary?: SaveSummary;
  setSummary: (summary: SaveSummary | undefined) => void;
  conflict: boolean;
  setConflict: (conflict: boolean) => void;
  formVersion: number;
  openSections: Record<string, boolean>;
  openSection: (sectionId: string) => void;
  toggleSection: (sectionId: string) => void;
  highlightKey?: string;
  management: Record<string, FieldManagement>;
  lockOf: (field: SettingsField) => FieldLock | undefined;
  setValue: (field: SettingsField, value: unknown) => void;
  setSecure: (field: SettingsField, patch: Partial<SecureFieldState>) => void;
  setComponentError: (field: SettingsField, message: string | undefined) => void;
  discard: () => void;
  discardAndRefocus: () => void;
  reloadAfterConflict: () => Promise<void>;
  /** Shows an object stored outside the form, such as by a revert, and drops the edits */
  resetTo: (next: T) => void;
  submit: (event: SyntheticEvent) => Promise<void>;
  /** Every editable field needs a reload, which the form says once */
  sharedReloadHint: boolean;
}

export interface EditorIds {
  form: string;
  summary: string;
  conflict: string;
  status: string;
}

/** Everything a settings editor holds, shared by the schema form and the resource form */
export function useSettingsEditor<T>(model: SettingsModel, source: SettingsEditorSource<T>): SettingsEditorState<T> {
  const { toSettings } = source;

  const [loaded, setLoaded] = useState(source.initial);
  const settings = useMemo(() => toSettings(loaded), [toSettings, loaded]);
  const baseline = useMemo(() => buildInitialValues(model, settings.jsonData), [model, settings]);
  const [values, setValues] = useState<Values>(baseline);
  const [secure, setSecureState] = useState<SecureState>(() =>
    buildInitialSecureState(model, settings.secureJsonFields)
  );
  const [errors, setErrors] = useState<SettingsErrors>({});
  const [componentErrors, setComponentErrors] = useState<SettingsErrors>({});
  const [summary, setSummary] = useState<SaveSummary | undefined>();
  const [saving, setSaving] = useState(false);
  const [formVersion, setFormVersion] = useState(0);
  const [openSections, setOpenSections] = useState<Record<string, boolean>>({});
  const [conflict, setConflict] = useState(false);
  const [justSaved, setJustSaved] = useState(false);
  const baseId = useId();
  const ids = useMemo<EditorIds>(
    () => ({
      form: `${baseId}-form`,
      summary: `${baseId}-summary`,
      conflict: `${baseId}-conflict`,
      status: `${baseId}-status`,
    }),
    [baseId]
  );

  // Who manages a value comes from the stored object, so it changes only when the object is reloaded
  const management = useMemo(
    () => buildFieldManagement(model, readProvenance(settings.annotations)),
    [model, settings.annotations]
  );
  const lockOf = useCallback(
    (field: SettingsField): FieldLock | undefined => {
      if (getOwn(management, field.key)?.locked) {
        return 'managed';
      }
      if (field.requires && !contextSrv.hasPermission(field.requires)) {
        return 'permission';
      }
      return field.readOnly ? 'readonly' : undefined;
    },
    [management]
  );

  const dirty = isDirty(baseline, values, secure);

  const openSection = useCallback(
    (sectionId: string) => setOpenSections((open) => ({ ...open, [sectionId]: true })),
    []
  );
  const toggleSection = useCallback(
    (sectionId: string) => setOpenSections((open) => ({ ...open, [sectionId]: !open[sectionId] })),
    []
  );
  const highlightKey = useDeepLink(model, values, openSection);

  // Sections open on the next render, so focus after it
  const focusField = useCallback(
    (key: string) =>
      requestAnimationFrame(() => {
        const field = getOwn(model.fieldsByKey, key);
        const control =
          (field && document.getElementById(fieldInputId(field))) ??
          document.getElementById(fieldDomId(key))?.querySelector<HTMLElement>('input, textarea, button');
        (control ?? document.getElementById(ids.form))?.focus();
      }),
    [model, ids]
  );

  // The alert renders on the next frame; the Save button that had focus disabled itself while saving
  const focusAlert = (id: string) =>
    requestAnimationFrame(() => (document.getElementById(id) ?? document.getElementById(ids.form))?.focus());

  const reset = useCallback(
    (next: T) => {
      const nextSettings = toSettings(next);
      setLoaded(next);
      setValues(buildInitialValues(model, nextSettings.jsonData));
      setSecureState(buildInitialSecureState(model, nextSettings.secureJsonFields));
      setErrors({});
      setSummary(undefined);
      setJustSaved(false);
    },
    [model, toSettings]
  );

  /** Fields keep local state (key value rows), so discarding remounts them */
  const discard = useCallback(() => {
    reset(loaded);
    setFormVersion((v) => v + 1);
  }, [reset, loaded]);

  const resetTo = useCallback(
    (next: T) => {
      reset(next);
      setFormVersion((v) => v + 1);
    },
    [reset]
  );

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
        document.getElementById(ids.status)?.focus();
      }
    });
    return () => cancelAnimationFrame(frame);
  }, [justSaved, ids]);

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

  // Called from plugin code, possibly on every render of it: unchanged messages must not re-render the form
  const setComponentError = useCallback((field: SettingsField, message: string | undefined) => {
    setComponentErrors((current) => {
      if (getOwn(current, field.key) === message) {
        return current;
      }
      if (message === undefined) {
        const { [field.key]: _cleared, ...rest } = current;
        return rest;
      }
      return { ...current, [field.key]: message };
    });
  }, []);

  /** The stored object moved on: the edits are dropped for the current values, which the user then edits again */
  const reloadAfterConflict = async () => {
    try {
      reset(await source.load());
      setFormVersion((v) => v + 1);
      setConflict(false);
      focusField(model.fields.find((field) => field.kind !== 'status')?.key ?? '');
    } catch (err) {
      setSummary({ title: source.describeError(err), details: [] });
      focusAlert(ids.summary);
    }
  };

  const submit = async (event: SyntheticEvent) => {
    event.preventDefault();
    if (saving || !dirty) {
      return;
    }
    setSummary(undefined);
    setConflict(false);

    const isEditable = (field: SettingsField) => lockOf(field) === undefined;
    const clientErrors = validateSettings(model, values, secure, { isEditable });
    setErrors(clientErrors);
    // A plugin component's own message counts like a client error, unless the user cannot change the field anyway
    const fieldError = (field: SettingsField) =>
      getOwn(clientErrors, field.key) ??
      (isEditable(field) && isFieldVisible(field, values) ? getOwn(componentErrors, field.key) : undefined);
    const invalidFields = model.fields.filter((field) => fieldError(field) !== undefined);
    if (invalidFields.length > 0) {
      for (const field of invalidFields) {
        openSection(field.sectionId);
      }
      setSummary({
        title: t('unified-settings.save.invalid', 'Some settings need your attention'),
        details: invalidFields.map((field) => `${field.title}: ${fieldError(field)}`),
      });
      focusField(invalidFields[0].key);
      return;
    }

    setSaving(true);
    const payload = buildPayload(model, settings, values, secure, isEditable);
    try {
      reset(await source.save(loaded, payload));
      setJustSaved(true);
      source.onSaved?.(baseline, values);
    } catch (err) {
      const mapped = mapServerErrors(err, model, source.errorPrefixes ?? PLUGIN_SETTINGS_ERROR_PREFIXES);
      if (mapped.conflict) {
        setConflict(true);
        focusAlert(ids.conflict);
        return;
      }
      setErrors(mapped.errors);
      setSummary(saveFailureSummary(model, mapped, mapped.message ?? source.describeError(err)));
      const first = model.fields.find((field) => Object.hasOwn(mapped.errors, field.key));
      if (first) {
        openSection(first.sectionId);
        focusField(first.key);
      } else {
        focusAlert(ids.summary);
      }
    } finally {
      setSaving(false);
    }
  };

  const editable = model.fields.filter((field) => field.kind !== 'status' && !field.readOnly);

  return {
    loaded,
    settings,
    values,
    secure,
    errors,
    componentErrors,
    dirty,
    ids,
    saving,
    justSaved,
    summary,
    setSummary,
    conflict,
    setConflict,
    formVersion,
    openSections,
    openSection,
    toggleSection,
    highlightKey,
    management,
    lockOf,
    setValue,
    setSecure,
    setComponentError,
    discard,
    discardAndRefocus,
    reloadAfterConflict,
    resetTo,
    submit,
    sharedReloadHint: editable.length > 1 && editable.every((field) => field.reload),
  };
}

/** What only some editors have: field actions, their results, and plugin resources */
export type FieldActionsContext = Pick<
  FieldRenderContext,
  'actionResults' | 'statusResult' | 'hasStatusField' | 'runAction' | 'resourcesPluginId'
>;

const NO_ACTIONS: FieldActionsContext = {
  actionResults: {},
  hasStatusField: false,
  runAction: () => undefined,
};

interface SettingsEditorFormProps<T> {
  model: SettingsModel;
  editor: SettingsEditorState<T>;
  ariaLabel: string;
  actions?: FieldActionsContext;
  /** Editor specific alerts, shown under the save summary */
  alerts?: ReactNode;
  /** Editor specific buttons, shown after Discard changes */
  footerActions?: ReactNode;
}

/** The form around an editor: summary, conflict, fields and the sticky Save/Discard footer */
export function SettingsEditorForm<T>({
  model,
  editor,
  ariaLabel,
  actions = NO_ACTIONS,
  alerts,
  footerActions,
}: SettingsEditorFormProps<T>) {
  const styles = useStyles2(getStyles);
  const { dirty, saving, justSaved, summary, management } = editor;

  const ctx: FieldRenderContext = {
    values: editor.values,
    errors: editor.errors,
    componentErrors: editor.componentErrors,
    secure: editor.secure,
    dirty,
    setValue: editor.setValue,
    setSecure: editor.setSecure,
    setComponentError: editor.setComponentError,
    lockOf: editor.lockOf,
    management,
    highlightKey: editor.highlightKey,
    sharedReloadHint: editor.sharedReloadHint,
    ...actions,
  };

  return (
    <form
      id={editor.ids.form}
      tabIndex={-1}
      onSubmit={editor.submit}
      noValidate
      className={styles.form}
      aria-label={ariaLabel}
    >
      <FormPrompt confirmRedirect={dirty} onDiscard={editor.discard} />
      {summary && (
        <Alert
          id={editor.ids.summary}
          tabIndex={-1}
          severity="error"
          title={summary.title}
          onRemove={() => editor.setSummary(undefined)}
        >
          {summary.details.length > 0 && (
            <ul className={styles.details}>
              {summary.details.map((detail) => (
                <li key={detail}>{detail}</li>
              ))}
            </ul>
          )}
        </Alert>
      )}
      {alerts}
      {editor.conflict && (
        <ConflictAlert
          id={editor.ids.conflict}
          onReload={editor.reloadAfterConflict}
          onRemove={() => editor.setConflict(false)}
        />
      )}
      <SettingsForm
        key={editor.formVersion}
        model={model}
        ctx={ctx}
        openSections={editor.openSections}
        onToggleSection={editor.toggleSection}
      />
      <div className={styles.footer}>
        <Stack alignItems="center" gap={1.5} wrap="wrap">
          <Button type="submit" disabled={!dirty || saving} icon={saving ? 'spinner' : undefined}>
            {saving ? t('unified-settings.save.saving', 'Saving…') : t('unified-settings.save.button', 'Save')}
          </Button>
          <Button type="button" variant="secondary" disabled={!dirty || saving} onClick={editor.discardAndRefocus}>
            {t('unified-settings.save.discard', 'Discard changes')}
          </Button>
          {footerActions}
          {/* Always mounted so assistive technology announces the change of state */}
          <span id={editor.ids.status} tabIndex={-1} role="status" aria-live="polite" className={styles.footerNote}>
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
