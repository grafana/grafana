import { css } from '@emotion/css';
import { useMemo, useRef } from 'react';

import { type GrafanaTheme2, type SelectableValue } from '@grafana/data';
import { t } from '@grafana/i18n';
import { DataSourcePicker } from '@grafana/runtime';
import {
  Button,
  CodeEditor,
  Combobox,
  type ComboboxOption,
  Icon,
  Input,
  MultiCombobox,
  RadioButtonGroup,
  SecretInput,
  Slider,
  Switch,
  TimeZonePicker,
  Text,
  TextArea,
  useStyles2,
} from '@grafana/ui';
import { DashboardPicker, type DashboardPickerDTO } from 'app/core/components/Select/DashboardPicker';

import { type SettingsField } from '../model';
import { type SecureFieldState } from '../validation';

import { AriaBridge } from './AriaBridge';
import { EscapeControl } from './EscapeControl';
import { KeyValueEditor } from './KeyValueEditor';
import { type ActionResult } from './actions';
import { effectiveKind } from './widgets';

export interface FieldControlProps {
  field: SettingsField;
  /** DOM id of the input; the label points at it */
  inputId: string;
  value: unknown;
  onChange: (value: unknown) => void;
  secureState?: SecureFieldState;
  onSecureChange: (patch: Partial<SecureFieldState>) => void;
  disabled: boolean;
  /** Shown instead of the stored value by status fields */
  statusResult?: ActionResult;
  actionResult?: ActionResult;
  onRunAction: () => void;
  dirty: boolean;
  /** A status widget exists to receive `resultTo: 'status'` results */
  hasStatusField: boolean;
  invalid?: boolean;
  /** Ids of the description, hints and error, so the control is announced with them */
  'aria-describedby'?: string;
}

export function FieldControl(props: FieldControlProps) {
  const { field } = props;
  const describedBy = props['aria-describedby'];
  return (
    <>
      <Widget {...props} describedBy={describedBy} />
      {field.action && <ActionBar {...props} />}
    </>
  );
}

type WidgetProps = FieldControlProps & { describedBy?: string };

function toText(value: unknown): string {
  return typeof value === 'string' || typeof value === 'number' ? String(value) : '';
}

function Widget(props: WidgetProps) {
  const styles = useStyles2(getStyles);
  const { field, inputId, value, onChange, disabled, invalid, describedBy } = props;
  const common = { id: inputId, disabled, invalid, 'aria-describedby': describedBy };
  const required = field.required || undefined;
  const kind = effectiveKind(field);
  const options = field.options?.map<ComboboxOption<string | number>>((o) => ({
    value: o.value,
    label: o.label,
    description: o.description,
  }));
  // A choice with the empty value stands for "not set": it is shown while nothing is stored, and picking it clears
  const unset = field.options?.some((o) => o.value === '') ? '' : undefined;
  const choice = typeof value === 'string' || typeof value === 'number' ? value : unset;

  switch (kind) {
    case 'text':
    case 'duration':
      return (
        <Input
          {...common}
          aria-required={required}
          value={toText(value)}
          placeholder={field.placeholder}
          autoComplete="off"
          onChange={(e) => onChange(e.currentTarget.value === '' ? undefined : e.currentTarget.value)}
        />
      );
    case 'textarea':
      return (
        <TextArea
          {...common}
          aria-required={required}
          rows={4}
          value={toText(value)}
          placeholder={field.placeholder}
          onChange={(e) => onChange(e.currentTarget.value === '' ? undefined : e.currentTarget.value)}
        />
      );
    case 'code':
      return (
        <div role="group" aria-label={field.title} aria-describedby={describedBy} id={inputId}>
          <CodeEditor
            value={toText(value)}
            language="plaintext"
            height={200}
            readOnly={disabled}
            showMiniMap={false}
            onBlur={(next) => onChange(next === '' ? undefined : next)}
          />
        </div>
      );
    case 'number':
      return (
        <Input
          {...common}
          aria-required={required}
          type="number"
          step={field.valueType === 'integer' ? 1 : 'any'}
          min={field.constraints.minimum}
          max={field.constraints.maximum}
          value={typeof value === 'number' ? value : ''}
          placeholder={field.placeholder}
          onChange={(e) => {
            const raw = e.currentTarget.value;
            onChange(raw === '' || Number.isNaN(Number(raw)) ? undefined : Number(raw));
          }}
        />
      );
    case 'slider': {
      const min = field.constraints.minimum ?? 0;
      const max = field.constraints.maximum ?? 100;
      const current = typeof value === 'number' ? value : min;
      // The slider has no disabled state, so a locked value is shown as a plain disabled number
      return disabled ? (
        <Input {...common} type="number" value={current} readOnly />
      ) : (
        <>
          <Slider
            inputId={inputId}
            ariaLabelForHandle={field.title}
            min={min}
            max={max}
            step={field.valueType === 'integer' ? 1 : undefined}
            value={current}
            onChange={(next) => onChange(next)}
          />
          <AriaBridge inputId={inputId} describedBy={describedBy} required={required} />
        </>
      );
    }
    case 'switch':
      return <Switch {...common} value={value === true} onChange={(e) => onChange(e.currentTarget.checked)} />;
    case 'radio':
      return (
        <RadioButtonGroup
          {...common}
          value={choice}
          options={(field.options ?? []).map((o) => ({ value: o.value, label: o.label, description: o.description }))}
          onChange={(next) => onChange(next === '' ? undefined : next)}
        />
      );
    case 'select':
      return (
        <>
          {/* Required, or with a "not set" choice of its own: a clear button would only repeat that choice */}
          {field.required || unset !== undefined ? (
            <Combobox
              {...common}
              options={options ?? []}
              value={choice ?? null}
              onChange={(option) => onChange(option.value === '' ? undefined : option.value)}
            />
          ) : (
            <Combobox
              {...common}
              isClearable
              options={options ?? []}
              value={choice ?? null}
              onChange={(option) => onChange(option?.value === '' ? undefined : option?.value)}
            />
          )}
          <AriaBridge inputId={inputId} describedBy={describedBy} required={required} />
        </>
      );
    case 'multi-select': {
      const selected = Array.isArray(value)
        ? value.filter((v): v is string | number => typeof v === 'string' || typeof v === 'number')
        : [];
      return (
        <>
          <MultiCombobox
            {...common}
            options={options ?? selected.map((v) => ({ value: v }))}
            createCustomValue={field.allowCustomValues}
            value={selected}
            onChange={(next) => onChange(next.length > 0 ? next.map((o) => o.value) : undefined)}
          />
          <AriaBridge inputId={inputId} describedBy={describedBy} required={required} />
        </>
      );
    }
    case 'kv-list':
      return (
        <KeyValueEditor
          id={inputId}
          label={field.title}
          value={value}
          onChange={onChange}
          disabled={disabled}
          invalid={invalid}
          describedBy={describedBy}
        />
      );
    case 'datasource-picker':
      return (
        <>
          <DataSourcePicker
            inputId={inputId}
            type={field.datasourceType}
            current={typeof value === 'string' ? value : null}
            noDefault
            disabled={disabled}
            invalid={invalid}
            onChange={(ds) => onChange(ds.uid)}
            onClear={field.required ? undefined : () => onChange(undefined)}
          />
          <AriaBridge inputId={inputId} describedBy={describedBy} required={required} />
        </>
      );
    case 'dashboard-picker':
      return <DashboardControl {...props} describedBy={describedBy} />;
    case 'timezone':
      return (
        <>
          <TimeZonePicker
            inputId={inputId}
            includeInternal
            value={typeof value === 'string' ? value : undefined}
            disabled={disabled}
            onChange={(next) => onChange(next ? next : undefined)}
          />
          <AriaBridge inputId={inputId} describedBy={describedBy} required={required} />
        </>
      );
    case 'secret':
      return <SecretControl {...props} describedBy={describedBy} />;
    case 'status':
      return <StatusValue {...props} />;
    case 'escape':
      // A disabled fieldset also locks the native controls inside plugin code that ignores `disabled`
      return field.escape ? (
        <fieldset id={inputId} disabled={disabled} aria-describedby={describedBy} className={styles.bare}>
          <EscapeControl
            component={field.escape.component}
            title={field.title}
            value={value}
            onChange={onChange}
            disabled={disabled}
          />
        </fieldset>
      ) : null;
  }
}

function DashboardControl({ field, inputId, value, onChange, disabled, invalid, describedBy }: WidgetProps) {
  // Choices the schema lists (a home page, say) come before the dashboards the search finds
  const staticOptions = useMemo(
    () =>
      field.options?.map<SelectableValue<DashboardPickerDTO>>((option) => ({
        value: { uid: String(option.value), name: option.label },
        label: option.label,
        description: option.description,
      })),
    [field.options]
  );
  return (
    <>
      <DashboardPicker
        inputId={inputId}
        value={typeof value === 'string' && value !== '' ? value : undefined}
        onChange={(dashboard) => onChange(dashboard?.uid ? dashboard.uid : undefined)}
        defaultOptions
        staticOptions={staticOptions}
        isClearable={!field.required}
        showUnknown
        disabled={disabled}
        invalid={invalid}
        placeholder={field.placeholder}
      />
      <AriaBridge inputId={inputId} describedBy={describedBy} required={field.required || undefined} />
    </>
  );
}

function SecretControl({ field, inputId, secureState, onSecureChange, disabled, invalid, describedBy }: WidgetProps) {
  const styles = useStyles2(getStyles);
  const wrapper = useRef<HTMLFieldSetElement>(null);
  const configured = Boolean(secureState?.configured) && !secureState?.reset;
  // Reset and Keep swap the controls, which would otherwise drop keyboard focus to the page
  const focusAfterSwap = (selector: string) =>
    requestAnimationFrame(() => wrapper.current?.querySelector<HTMLElement>(selector)?.focus());
  // SecretInput cannot disable its Reset button; a disabled fieldset disables every control inside it
  return (
    <fieldset ref={wrapper} disabled={disabled} className={styles.bare}>
      <SecretInput
        id={inputId}
        aria-describedby={describedBy}
        invalid={invalid}
        isConfigured={configured}
        disabled={disabled}
        revealable={!configured}
        autoComplete="new-password"
        value={secureState?.value ?? ''}
        placeholder={field.placeholder}
        onChange={(e) => onSecureChange({ value: e.currentTarget.value })}
        onReset={() => {
          onSecureChange({ reset: true, value: '' });
          focusAfterSwap('input:not([disabled])');
        }}
      />
      {secureState?.configured && secureState.reset && !secureState.value && (
        <div className={styles.note}>
          <Text variant="bodySmall" color="secondary">
            {field.required
              ? t(
                  'unified-settings.secret.reset-required',
                  'Enter a new value. The current one is replaced when you save.'
                )
              : t('unified-settings.secret.reset-optional', 'The current value is removed when you save.')}
          </Text>
          <Button
            type="button"
            variant="secondary"
            fill="text"
            size="sm"
            onClick={() => {
              onSecureChange({ reset: false, value: '' });
              focusAfterSwap('button');
            }}
          >
            {t('unified-settings.secret.keep', 'Keep current value')}
          </Button>
        </div>
      )}
    </fieldset>
  );
}

function ResultLine({ result, unsavedNote }: { result: ActionResult; unsavedNote: boolean }) {
  const styles = useStyles2(getStyles);
  if (result.status === 'running') {
    return (
      <span role="status" className={styles.result}>
        <Icon name="spinner" className="fa-spin" />
        {t('unified-settings.action.running', 'Running…')}
      </span>
    );
  }
  const ok = result.status === 'success';
  const outcome = ok
    ? result.message
      ? t('unified-settings.action.success-message', 'Succeeded: {{message}}', { message: result.message })
      : t('unified-settings.action.success', 'Succeeded')
    : result.message
      ? t('unified-settings.action.failure-message', 'Failed: {{message}}', { message: result.message })
      : t('unified-settings.action.failure', 'Failed');
  const summary =
    unsavedNote && result.unsaved
      ? t('unified-settings.action.saved-settings', '{{outcome}} (checked against the saved settings)', { outcome })
      : outcome;
  return (
    <span role="status" className={ok ? styles.resultOk : styles.resultError}>
      <Icon name={ok ? 'check-circle' : 'exclamation-triangle'} />
      {summary}
    </span>
  );
}

function StatusValue({ value, statusResult }: WidgetProps) {
  const styles = useStyles2(getStyles);
  if (statusResult) {
    return <ResultLine result={statusResult} unsavedNote />;
  }
  const stored = toText(value);
  return <span className={styles.result}>{stored || t('unified-settings.status.none', 'Not checked yet')}</span>;
}

function ActionBar({ field, actionResult, onRunAction, dirty, hasStatusField }: FieldControlProps) {
  const styles = useStyles2(getStyles);
  const action = field.action;
  if (!action) {
    return null;
  }
  const routedToStatus = action.resultTo === 'status' && hasStatusField;
  const running = actionResult?.status === 'running';
  return (
    <div className={styles.actionBar}>
      <Button
        type="button"
        variant="secondary"
        size="sm"
        icon={running ? 'spinner' : undefined}
        disabled={running}
        onClick={onRunAction}
      >
        {action.label}
      </Button>
      {actionResult && (running || !routedToStatus) && <ResultLine result={actionResult} unsavedNote={dirty} />}
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  bare: css({ border: 0, margin: 0, padding: 0, minWidth: 0 }),
  note: css({
    display: 'flex',
    alignItems: 'center',
    flexWrap: 'wrap',
    gap: theme.spacing(1),
    marginTop: theme.spacing(0.5),
  }),
  actionBar: css({
    display: 'flex',
    alignItems: 'center',
    gap: theme.spacing(1.5),
    marginTop: theme.spacing(1),
    flexWrap: 'wrap',
  }),
  result: css({
    display: 'inline-flex',
    alignItems: 'center',
    gap: theme.spacing(0.5),
    color: theme.colors.text.secondary,
  }),
  resultOk: css({
    display: 'inline-flex',
    alignItems: 'center',
    gap: theme.spacing(0.5),
    color: theme.colors.success.text,
  }),
  resultError: css({
    display: 'inline-flex',
    alignItems: 'center',
    gap: theme.spacing(0.5),
    color: theme.colors.error.text,
  }),
});
