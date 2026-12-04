import { css, cx } from '@emotion/css';
import { type ButtonHTMLAttributes, forwardRef } from 'react';

import { type GrafanaTheme2, type IconName } from '@grafana/data';
import { Icon, useStyles2 } from '@grafana/ui';
import { getFocusStyles } from '@grafana/ui/internal';

export interface MegaMenuFooterRowProps extends Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'children'> {
  label: string;
  icon?: IconName;
  /** An image, such as an avatar, in place of the icon. */
  imgSrc?: string;
  /** Shows only the icon, with the label as its accessible name, for a control beside another row. */
  iconOnly?: boolean;
  /** Draws the row in the warning colour, for something switched on that the user should not forget. */
  highlighted?: boolean;
}

/** A full-width row for the mega menu footer. It spreads its props so it can trigger a Dropdown. */
export const MegaMenuFooterRow = forwardRef<HTMLButtonElement, MegaMenuFooterRowProps>(function MegaMenuFooterRow(
  { label, icon, imgSrc, iconOnly, highlighted, className, ...rest },
  ref
) {
  const styles = useStyles2(getStyles);

  return (
    <button
      type="button"
      ref={ref}
      className={cx(styles.row, iconOnly && styles.iconOnly, highlighted && styles.highlighted, className)}
      aria-label={iconOnly ? label : undefined}
      {...rest}
    >
      <span className={styles.iconBox}>
        {imgSrc ? <img className={styles.avatar} src={imgSrc} alt="" /> : icon && <Icon name={icon} size="lg" />}
      </span>
      {!iconOnly && <span className={styles.label}>{label}</span>}
    </button>
  );
});

const getStyles = (theme: GrafanaTheme2) => ({
  row: css({
    alignItems: 'center',
    background: 'none',
    border: 0,
    borderRadius: theme.shape.radius.default,
    color: theme.colors.text.secondary,
    cursor: 'pointer',
    display: 'flex',
    gap: theme.spacing(1.5),
    padding: theme.spacing(0.75, 1),
    textAlign: 'left',
    width: '100%',

    '&:hover, &[aria-expanded="true"]': {
      background: theme.colors.action.hover,
      color: theme.colors.text.primary,
    },
    '&:focus-visible': getFocusStyles(theme),
  }),
  iconOnly: css({
    flexShrink: 0,
    width: 'auto',
  }),
  highlighted: css({
    color: theme.colors.warning.text,
  }),
  iconBox: css({
    alignItems: 'center',
    display: 'flex',
    flexShrink: 0,
    justifyContent: 'center',
    width: theme.spacing(2.5),
  }),
  avatar: css({
    borderRadius: theme.shape.radius.circle,
    height: theme.spacing(2.5),
    width: theme.spacing(2.5),
  }),
  label: css({
    overflow: 'hidden',
    textOverflow: 'ellipsis',
    whiteSpace: 'nowrap',
  }),
});
