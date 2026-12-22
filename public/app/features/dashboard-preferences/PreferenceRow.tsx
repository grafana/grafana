import { css, cx } from '@emotion/css';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Badge, type BadgeColor, Field, type FieldProps, IconButton, useStyles2 } from '@grafana/ui';

/** Where a row's value comes from. */
export type PreferenceSource =
  | { kind: 'default' }
  | { kind: 'set'; tierLabel: string }
  | { kind: 'inherited'; fromLabel: string }
  | { kind: 'reset' };

export interface PreferenceRowProps {
  label: string;
  description: string;
  htmlFor?: string;
  source: PreferenceSource;
  unsaved: boolean;
  readOnly: boolean;
  onRevert: () => void;
  /** What the value falls back to on revert, shown in the revert tooltip. */
  revertTargetLabel: string;
  error?: string;
  /** The control. Field passes it `invalid` and links the label to its id. */
  children: FieldProps['children'];
}

export function PreferenceRow({
  label,
  description,
  htmlFor,
  source,
  unsaved,
  readOnly,
  onRevert,
  revertTargetLabel,
  error,
  children,
}: PreferenceRowProps) {
  const styles = useStyles2(getStyles);
  const isSet = source.kind === 'set';
  const canRevert = (source.kind === 'set' || source.kind === 'reset') && !readOnly;

  return (
    <div className={styles.row}>
      <Field
        label={label}
        description={description}
        htmlFor={htmlFor}
        invalid={Boolean(error)}
        error={error}
        noMargin
        className={cx(!isSet && styles.inherited)}
      >
        {children}
      </Field>
      <div className={styles.source}>
        {unsaved && (
          <span className={styles.unsaved} title={t('dashboard-preferences.row.unsaved', 'Unsaved change')} />
        )}
        <Badge color={badgeColor(source)} text={badgeText(source)} />
        {canRevert && (
          <IconButton
            name="history-alt"
            size="sm"
            tooltip={t('dashboard-preferences.row.revert', 'Revert {{label}} to {{target}}', {
              label,
              target: revertTargetLabel,
            })}
            onClick={onRevert}
          />
        )}
      </div>
    </div>
  );
}

function badgeColor(source: PreferenceSource): BadgeColor {
  switch (source.kind) {
    case 'set':
      return 'blue';
    case 'inherited':
      return 'purple';
    default:
      return 'darkgrey';
  }
}

function badgeText(source: PreferenceSource): string {
  switch (source.kind) {
    case 'set':
      return t('dashboard-preferences.row.set-for', 'Set for {{tierLabel}}', { tierLabel: source.tierLabel });
    case 'inherited':
      return t('dashboard-preferences.row.inherited-from', 'Inherited from {{fromLabel}}', {
        fromLabel: source.fromLabel,
      });
    case 'reset':
      return t('dashboard-preferences.row.default-reset', 'Grafana default (reset)');
    default:
      return t('dashboard-preferences.row.default', 'Grafana default');
  }
}

const getStyles = (theme: GrafanaTheme2) => ({
  row: css({
    display: 'grid',
    gridTemplateColumns: 'minmax(0, 1fr) auto',
    gap: theme.spacing(2),
    alignItems: 'start',
    padding: theme.spacing(1.5, 0),
    borderTop: `1px solid ${theme.colors.border.weak}`,
  }),
  // An inherited value is shown but not stored at this tier, as in the mockups' dashed controls.
  inherited: css({
    '& input, & button, & [role="radiogroup"]': {
      borderStyle: 'dashed',
    },
  }),
  source: css({
    display: 'flex',
    alignItems: 'center',
    gap: theme.spacing(1),
    minHeight: theme.spacing(4),
  }),
  unsaved: css({
    width: theme.spacing(1),
    height: theme.spacing(1),
    borderRadius: theme.shape.radius.circle,
    background: theme.colors.warning.main,
  }),
});
