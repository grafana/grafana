import { css, cx } from '@emotion/css';
import { type ReactElement } from 'react';

import { type GrafanaTheme2 } from '@grafana/data';
import { t } from '@grafana/i18n';
import { Badge, Field, IconButton, useStyles2 } from '@grafana/ui';

/** Where a row's value comes from. Other tiers' forms can add kinds, such as a parent folder. */
export type PreferenceSource = { kind: 'default' } | { kind: 'set'; tierLabel: string };

export interface PreferenceRowProps {
  label: string;
  description: string;
  htmlFor?: string;
  source: PreferenceSource;
  unsaved: boolean;
  readOnly: boolean;
  onRevert: () => void;
  error?: string;
  /** The control. Field passes it `invalid` and links the label to its id. */
  children: ReactElement;
}

export function PreferenceRow({
  label,
  description,
  htmlFor,
  source,
  unsaved,
  readOnly,
  onRevert,
  error,
  children,
}: PreferenceRowProps) {
  const styles = useStyles2(getStyles);
  const isSet = source.kind === 'set';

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
          <span className={styles.unsaved} title={t('org.dashboard-preferences.row.unsaved', 'Unsaved change')} />
        )}
        {isSet ? (
          <Badge
            color="blue"
            text={t('org.dashboard-preferences.row.set-for', 'Set for {{tierLabel}}', { tierLabel: source.tierLabel })}
          />
        ) : (
          <Badge color="darkgrey" text={t('org.dashboard-preferences.row.default', 'Grafana default')} />
        )}
        {isSet && !readOnly && (
          <IconButton
            name="history-alt"
            size="sm"
            aria-label={t('org.dashboard-preferences.row.revert', 'Revert to Grafana default')}
            tooltip={t('org.dashboard-preferences.row.revert', 'Revert to Grafana default')}
            onClick={onRevert}
          />
        )}
      </div>
    </div>
  );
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
