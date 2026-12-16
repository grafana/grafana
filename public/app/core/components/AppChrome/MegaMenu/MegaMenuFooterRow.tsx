import { css, cx } from '@emotion/css';
import { type ButtonHTMLAttributes, forwardRef } from 'react';

import { type GrafanaTheme2, type IconName } from '@grafana/data';
import { Icon, Link, useStyles2 } from '@grafana/ui';
import { getFocusStyles } from '@grafana/ui/internal';

export interface MegaMenuFooterRowProps extends Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'children'> {
  label: string;
  icon?: IconName;
  /** An image, such as an avatar, in place of the icon. */
  imgSrc?: string;
}

function RowContent({ label, icon, imgSrc }: Pick<MegaMenuFooterRowProps, 'label' | 'icon' | 'imgSrc'>) {
  const styles = useStyles2(getStyles);

  return (
    <>
      <span className={styles.iconBox}>
        {imgSrc ? <img className={styles.avatar} src={imgSrc} alt="" /> : icon && <Icon name={icon} size="lg" />}
      </span>
      <span className={styles.label}>{label}</span>
    </>
  );
}

/** A full-width row for the mega menu footer. It spreads its props so it can trigger a Dropdown. */
export const MegaMenuFooterRow = forwardRef<HTMLButtonElement, MegaMenuFooterRowProps>(function MegaMenuFooterRow(
  { label, icon, imgSrc, className, ...rest },
  ref
) {
  const styles = useStyles2(getStyles);

  return (
    <button type="button" ref={ref} className={cx(styles.row, className)} {...rest}>
      <RowContent label={label} icon={icon} imgSrc={imgSrc} />
    </button>
  );
});

/** The same row as a link, so it can open in a new tab. */
export function MegaMenuFooterLink({
  label,
  icon,
  href,
  onClick,
}: Pick<MegaMenuFooterRowProps, 'label' | 'icon'> & { href: string; onClick?: () => void }) {
  const styles = useStyles2(getStyles);

  return (
    <Link className={styles.row} href={href} onClick={onClick}>
      <RowContent label={label} icon={icon} />
    </Link>
  );
}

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
    textDecoration: 'none',
    width: '100%',

    '&:hover, &[aria-expanded="true"]': {
      background: theme.colors.action.hover,
      color: theme.colors.text.primary,
    },
    '&:focus-visible': getFocusStyles(theme),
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
