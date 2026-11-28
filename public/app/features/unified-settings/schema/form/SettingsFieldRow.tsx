import { css, cx } from '@emotion/css';
import { memo, useId } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Badge, Field, Icon, Label, Text, useStyles2 } from '@grafana/ui';

import { type SettingsAction, type SettingsField } from '../model';
import { type SecureFieldState } from '../validation';

import { FieldControl } from './FieldControl';
import { type ActionResult } from './actions';
import { fieldDomId } from './ids';
import { type FieldLock } from './types';
import { effectiveKind, hasLabelableInput } from './widgets';

export function fieldInputId(field: SettingsField): string {
  return `settings-input-${field.key}`;
}

function lockHint(field: SettingsField, lock: FieldLock | undefined): string | undefined {
  switch (lock) {
    case 'cloud':
      return t('unified-settings.field.locked-cloud', 'Grafana Cloud sets this value, it cannot be changed here.');
    case 'permission':
      return t('unified-settings.field.locked-permission', 'You need the {{action}} permission to change this.', {
        action: field.requires,
      });
    default:
      return undefined;
  }
}

/**
 * Everything one row needs as plain values and stable callbacks, so a keystroke re-renders the row that changed
 * and not the hundreds around it.
 */
export interface SettingsFieldRowProps {
  field: SettingsField;
  value: unknown;
  error?: string;
  secureState?: SecureFieldState;
  lock?: FieldLock;
  highlighted: boolean;
  /** Only meaningful for fields with an action */
  actionResult?: ActionResult;
  /** Only passed to status fields */
  statusResult?: ActionResult;
  dirty: boolean;
  hasStatusField: boolean;
  /** Every editable field needs a reload, which the form says once at the top */
  sharedReloadHint: boolean;
  /** On Grafana Cloud `x-grafana-managed` means something; elsewhere it is an ordinary field */
  onCloud: boolean;
  onChange: (field: SettingsField, value: unknown) => void;
  onSecureChange: (field: SettingsField, patch: Partial<SecureFieldState>) => void;
  onRunAction: (action: SettingsAction) => void;
}

/** One field: label, badges, description, control, error. The wrapper carries the deep-link id. */
export const SettingsFieldRow = memo(function SettingsFieldRow(props: SettingsFieldRowProps) {
  const { field, error, lock, highlighted, sharedReloadHint, onCloud } = props;
  const styles = useStyles2(getStyles);
  const uid = useId();
  const inputId = fieldInputId(field);
  const kind = effectiveKind(field);
  const useFieldset = kind === 'radio';

  const hints = [
    lockHint(field, lock),
    field.reload && !sharedReloadHint
      ? t('unified-settings.field.reload-hint', 'Takes effect after the page is reloaded.')
      : undefined,
  ].filter((hint): hint is string => Boolean(hint));
  const descriptionId = field.description ? `${uid}-description` : undefined;
  const hintIds = hints.map((_, i) => `${uid}-hint-${i}`);
  const errorId = error ? `${uid}-error` : undefined;
  const describedBy = [descriptionId, ...hintIds, errorId].filter(Boolean).join(' ') || undefined;

  const title = (
    <>
      {field.title}
      {field.required && <span aria-hidden="true"> *</span>}
    </>
  );
  const label = (
    <div className={styles.labelRow}>
      {hasLabelableInput(kind) ? (
        <Label htmlFor={inputId}>{title}</Label>
      ) : (
        <Text element="span" weight="medium">
          {title}
        </Text>
      )}
      {onCloud && field.managed ? <ManagedBadge mode={field.managed} /> : null}
      {lock === 'permission' && (
        <Icon name="lock" title={t('unified-settings.field.lock-title', 'Read only')} size="sm" />
      )}
    </div>
  );

  return (
    <Field
      id={fieldDomId(field.key)}
      className={cx(styles.field, highlighted && styles.highlight)}
      label={label}
      useFieldset={useFieldset}
      htmlFor={inputId}
      noMargin={false}
      aria-describedby={useFieldset ? describedBy : undefined}
    >
      <FieldRowBody
        field={field}
        inputId={inputId}
        descriptionId={descriptionId}
        hints={hints}
        hintIds={hintIds}
        errorId={errorId}
        error={error}
        describedBy={describedBy}
        row={props}
        disabled={Boolean(lock) && field.kind !== 'status'}
      />
    </Field>
  );
});

interface BodyProps {
  field: SettingsField;
  row: SettingsFieldRowProps;
  inputId: string;
  descriptionId?: string;
  hints: string[];
  hintIds: string[];
  errorId?: string;
  error?: string;
  describedBy?: string;
  disabled: boolean;
}

/** The single child of Field: description, hints, control and error, all tied together by `aria-describedby`. */
function FieldRowBody({
  field,
  row,
  inputId,
  descriptionId,
  hints,
  hintIds,
  errorId,
  error,
  describedBy,
  disabled,
}: BodyProps) {
  const styles = useStyles2(getStyles);
  const action = field.action;
  return (
    <>
      {field.description && (
        <div id={descriptionId} className={styles.spaced}>
          <Text variant="bodySmall" color="secondary">
            {field.description}
          </Text>
        </div>
      )}
      {hints.map((hint, i) => (
        <div key={hintIds[i]} id={hintIds[i]} className={styles.spaced}>
          <Text variant="bodySmall" color="secondary">
            {hint}
          </Text>
        </div>
      ))}
      <FieldControl
        field={field}
        inputId={inputId}
        value={row.value}
        onChange={(value) => row.onChange(field, value)}
        secureState={row.secureState}
        onSecureChange={(patch) => row.onSecureChange(field, patch)}
        disabled={disabled}
        invalid={Boolean(error)}
        aria-describedby={describedBy}
        statusResult={row.statusResult}
        actionResult={row.actionResult}
        onRunAction={() => action && row.onRunAction(action)}
        dirty={row.dirty}
        hasStatusField={row.hasStatusField}
      />
      {/* Plain text on purpose: the summary at the top is the alert, the field error is read as its description */}
      {error && (
        <div id={errorId} className={styles.error}>
          <Icon name="exclamation-circle" size="sm" />
          <Text variant="bodySmall" color="error">
            {error}
          </Text>
        </div>
      )}
    </>
  );
}

function ManagedBadge({ mode }: { mode: SettingsField['managed'] }) {
  return mode === 'cloud-optional' ? (
    <Badge
      color="blue"
      icon="cloud"
      text={t('unified-settings.field.badge-cloud-optional', 'Set by Grafana Cloud')}
      tooltip={t(
        'unified-settings.field.badge-cloud-optional-tooltip',
        'Grafana Cloud provides this value. You can change it, but Grafana Cloud may overwrite your change.'
      )}
    />
  ) : (
    <Badge
      color="blue"
      icon="cloud"
      text={t('unified-settings.field.badge-cloud', 'Managed by Grafana Cloud')}
      tooltip={t('unified-settings.field.badge-cloud-tooltip', 'Changes are made in Grafana Cloud, not here.')}
    />
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  field: css({
    scrollMarginTop: theme.spacing(10),
    borderRadius: theme.shape.radius.default,
    [theme.transitions.handleMotion('no-preference')]: {
      transition: 'background-color 0.6s ease-out',
    },
  }),
  highlight: css({
    backgroundColor: theme.colors.action.selected,
    outline: `2px solid ${theme.colors.primary.border}`,
    outlineOffset: theme.spacing(0.5),
  }),
  labelRow: css({
    display: 'flex',
    alignItems: 'center',
    gap: theme.spacing(1),
    flexWrap: 'wrap',
    overflowWrap: 'anywhere',
  }),
  spaced: css({ marginBottom: theme.spacing(0.75), overflowWrap: 'anywhere' }),
  error: css({
    display: 'flex',
    alignItems: 'center',
    gap: theme.spacing(0.5),
    marginTop: theme.spacing(0.5),
    overflowWrap: 'anywhere',
    color: theme.colors.error.text,
  }),
});
