import { css, cx } from '@emotion/css';
import { useId } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Badge, Field, Icon, Label, Text, useStyles2 } from '@grafana/ui';

import { type SettingsField } from '../model';
import { getIn } from '../paths';

import { FieldControl } from './FieldControl';
import { fieldDomId } from './ids';
import { type FieldLock, type FieldRenderContext } from './types';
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

interface Props {
  field: SettingsField;
  ctx: FieldRenderContext;
}

/** One field: label, badges, description, control, error. The wrapper carries the deep-link id. */
export function SettingsFieldRow({ field, ctx }: Props) {
  const styles = useStyles2(getStyles);
  const uid = useId();
  const inputId = fieldInputId(field);
  const lock = ctx.lockOf(field);
  const error = ctx.errors[field.key];
  const kind = effectiveKind(field);
  const useFieldset = kind === 'radio';

  const hints = [
    lockHint(field, lock),
    field.reload ? t('unified-settings.field.reload-hint', 'Takes effect after the page is reloaded.') : undefined,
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
      {lock === 'cloud' || field.managed ? <ManagedBadge mode={field.managed} /> : null}
      {lock === 'permission' && (
        <Icon name="lock" title={t('unified-settings.field.lock-title', 'Read only')} size="sm" />
      )}
    </div>
  );

  return (
    <Field
      id={fieldDomId(field.key)}
      className={cx(styles.field, ctx.highlightKey === field.key && styles.highlight)}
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
        ctx={ctx}
        disabled={Boolean(lock) && field.kind !== 'status'}
      />
    </Field>
  );
}

interface BodyProps extends Props {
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
  ctx,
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
        value={getIn(ctx.values, field.path)}
        onChange={(value) => ctx.setValue(field, value)}
        secureState={ctx.secure[field.key]}
        onSecureChange={(patch) => ctx.setSecure(field, patch)}
        disabled={disabled}
        invalid={Boolean(error)}
        aria-describedby={describedBy}
        statusResult={field.kind === 'status' ? ctx.statusResult : undefined}
        actionResult={action ? ctx.actionResults[action.id] : undefined}
        onRunAction={() => action && ctx.runAction(action)}
        dirty={ctx.dirty}
        hasStatusField={ctx.hasStatusField}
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
  labelRow: css({ display: 'flex', alignItems: 'center', gap: theme.spacing(1), flexWrap: 'wrap' }),
  spaced: css({ marginBottom: theme.spacing(0.75) }),
  error: css({
    display: 'flex',
    alignItems: 'center',
    gap: theme.spacing(0.5),
    marginTop: theme.spacing(0.5),
    color: theme.colors.error.text,
  }),
});
