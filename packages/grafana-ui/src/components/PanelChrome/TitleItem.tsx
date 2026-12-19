import { cx, css } from '@emotion/css';
import { forwardRef, useContext } from 'react';
import * as React from 'react';

import { type GrafanaTheme2, type LinkModel, type LinkTarget } from '@grafana/data';

import { useStyles2 } from '../../themes/ThemeContext';
import { getFocusStyles, getMouseFocusStyles } from '../../themes/mixins';
import { Button } from '../Button/Button';

import { HoverSlotItemsContext } from './PanelChromeHeaderControlsContext';

type TitleItemProps = {
  className?: string;
  children: React.ReactNode;
  onClick?: LinkModel['onClick'];
  href?: string;
  target?: LinkTarget;
  title?: string;
  'aria-label'?: string;
};

type TitleItemElement = HTMLAnchorElement & HTMLButtonElement;

export const TitleItem = forwardRef<TitleItemElement, TitleItemProps>(
  ({ className, children, href, onClick, target, title, ...rest }, ref) => {
    const styles = useStyles2(getStyles);
    const isInHoverSlot = useContext(HoverSlotItemsContext);
    // `className` comes last so explicit colors, e.g. the alert state, still win over the hover slot styles.
    const slotClassName = isInHoverSlot ? styles.hoverSlotItem : undefined;

    if (href) {
      return (
        <a
          ref={ref}
          href={href}
          onClick={onClick}
          target={target}
          title={title}
          className={cx(styles.linkItem, slotClassName, className)}
          {...rest}
        >
          {children}
        </a>
      );
    } else if (onClick) {
      return (
        <Button
          ref={ref}
          className={cx(styles.buttonItem, slotClassName, className)}
          variant="secondary"
          fill="text"
          onClick={onClick}
          title={title}
          {...rest}
        >
          {children}
        </Button>
      );
    } else if (rest['aria-label']) {
      return (
        <button ref={ref} type="button" className={cx(styles.item, slotClassName, className)} {...rest}>
          {children}
        </button>
      );
    } else {
      return (
        <span ref={ref} className={cx(styles.item, slotClassName, className)} {...rest}>
          {children}
        </span>
      );
    }
  }
);

TitleItem.displayName = 'TitleItem';

const getStyles = (theme: GrafanaTheme2) => {
  const item = css({
    color: `${theme.colors.text.secondary}`,
    label: 'panel-header-item',
    border: 'none',
    background: 'transparent',
    borderRadius: `${theme.shape.radius.default}`,
    padding: `${theme.spacing(0, 0.5)}`,
    height: `${theme.spacing(theme.components.height.sm)}`,
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'center',

    '&:focus, &:focus-visible': {
      ...getFocusStyles(theme),
      zIndex: 1,
    },
    '&: focus:not(:focus-visible)': getMouseFocusStyles(theme),

    '&:hover ': {
      boxShadow: `${theme.shadows.z1}`,
      background: theme.colors.secondary.shade,
      color: `${theme.colors.text.primary}`,
    },
  });

  return {
    item,
    linkItem: cx(item, css({ cursor: 'pointer' })),
    buttonItem: cx(item, css({ cursor: 'pointer' })),
    hoverSlotItem: css({
      padding: 0,
      height: 'auto',
      minWidth: 0,
      color: theme.colors.text.primary,
      '&:hover': {
        boxShadow: 'none',
        background: 'transparent',
        color: theme.colors.text.maxContrast,
      },
    }),
  };
};
