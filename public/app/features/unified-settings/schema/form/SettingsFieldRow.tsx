import { css, cx } from '@emotion/css';
import { useId } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Badge, Field, Icon, Label, Text, useStyles2 } from '@grafana/ui';

import { type SettingsField } from '../model';
import { getIn } from '../paths';

import { FieldControl } from './FieldControl';
import { type FieldLock, type FieldRenderContext } from './types';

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
  const isStatus = field.kind === 'status';
  const useFieldset = field.kind === 'radio';

  const hints = [
    lockHint(field, lock),
    field.reload ? t('unified-settings.field.reload-hint', 'Takes effect after the page is reloaded.') : undefined,
  ].filter((hint): hint is string => Boolean(hint));
  const descriptionId = field.description ? `${uid}-description` : undefined;
  const hintIds = hints.map((_, i) => `${uid}-hint-${i}`);
  const describedBy = [descriptionId, ...hintIds].filter(Boolean).join(' ');

  const title = field.required ? `${field.title} *` : field.title;
  const label = (
    <div className={styles.labelRow}>
      {useFieldset ? <span>{title}</span> : <Label htmlFor={inputId}>{title}</Label>}
      {lock === 'cloud' || field.managed ? <ManagedBadge mode={field.managed} /> : null}
      {lock === 'permission' && (
        <Icon name="lock" title={t('unified-settings.field.lock-title', 'Read only')} size="sm" />
      )}
    </div>
  );

  return (
    <Field
      id={field.key}
      className={cx(styles.field, ctx.highlightKey === field.key && styles.highlight)}
      label={label}
      useFieldset={useFieldset}
      htmlFor={inputId}
      invalid={Boolean(error)}
      error={error}
      noMargin={false}
    >
      <FieldRowBody
        field={field}
        inputId={inputId}
        descriptionId={descriptionId}
        hints={hints}
        hintIds={hintIds}
        describedBy={describedBy}
        ctx={ctx}
        disabled={Boolean(lock) && !isStatus}
      />
    </Field>
  );
}

interface BodyProps extends Props {
  inputId: string;
  descriptionId?: string;
  hints: string[];
  hintIds: string[];
  describedBy: string;
  disabled: boolean;
  // Injected by Field
  invalid?: boolean;
  'aria-describedby'?: string;
}

/** The single child of Field. Receives `invalid` and the error id from Field and merges them with the description ids. */
function FieldRowBody({
  field,
  ctx,
  inputId,
  descriptionId,
  hints,
  hintIds,
  describedBy,
  disabled,
  invalid,
  'aria-describedby': errorDescribedBy,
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
        invalid={invalid}
        aria-describedby={[describedBy, errorDescribedBy].filter(Boolean).join(' ') || undefined}
        statusResult={field.kind === 'status' ? ctx.statusResult : undefined}
        actionResult={action ? ctx.actionResults[action.id] : undefined}
        onRunAction={() => action && ctx.runAction(action)}
        dirty={ctx.dirty}
        hasStatusField={ctx.hasStatusField}
      />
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
});
