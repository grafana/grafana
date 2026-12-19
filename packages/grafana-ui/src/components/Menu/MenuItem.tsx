import { css, cx } from '@emotion/css';
import {
  type ReactElement,
  useContext,
  useState,
  useRef,
  useImperativeHandle,
  type CSSProperties,
  type AriaRole,
} from 'react';
import * as React from 'react';

import { type GrafanaTheme2, type LinkTarget } from '@grafana/data';
import { t } from '@grafana/i18n';

import { useStyles2 } from '../../themes/ThemeContext';
import { getFocusStyles, getInternalRadius } from '../../themes/mixins';
import { type IconName } from '../../types/icon';
import { Icon } from '../Icon/Icon';
import { Stack } from '../Layout/Stack/Stack';
import { Tooltip } from '../Tooltip/Tooltip';

import { MenuLabelTooltipContext } from './MenuLabelTooltipContext';
import { MenuSizeContext } from './MenuSizeContext';
import { SubMenu } from './SubMenu';

/** @internal */
export type MenuItemElement = HTMLAnchorElement & HTMLButtonElement & HTMLDivElement;

/** @internal */
export interface MenuItemProps<T = unknown> {
  /** Label of the menu item */
  label: string;
  /** Visual treatment for the menu item. */
  variant?: 'default' | 'link';
  /** Description of item */
  description?: string;
  /** Aria label for accessibility support */
  ariaLabel?: string;
  /** Id of an element describing the item, exposed as its accessible description */
  ariaDescribedBy?: string;
  /** Aria checked for accessibility support */
  ariaChecked?: boolean;
  /** Target of the menu item (i.e. new window)  */
  target?: LinkTarget;
  /** Icon of the menu item */
  icon?: IconName;
  /** Role of the menu item */
  role?: AriaRole;
  /** Url of the menu item */
  url?: string;
  /** Handler for the click behaviour */
  onClick?: (event: React.MouseEvent<HTMLElement>, payload?: T) => void;
  /** Custom MenuItem styles*/
  className?: string;
  /** Active */
  active?: boolean;
  /** Disabled */
  disabled?: boolean;
  /** Show in destructive style (error color) */
  destructive?: boolean;
  tabIndex?: number;
  /** List of menu items for the subMenu */
  childItems?: Array<ReactElement<MenuItemProps>>;
  /** Fit a leaf item's label to the menu width and show the full label in a tooltip if clipped. */
  showLabelTooltipOnOverflow?: boolean;
  /** Custom style for SubMenu */
  customSubMenuContainerStyles?: CSSProperties;
  /** Shortcut key combination */
  shortcut?: string;
  /** Test id for e2e tests and fullstory*/
  testId?: string;
  /** CSS color for the icon. Ignored when `destructive` or `disabled` is true. */
  iconColor?: string;
  /* Optional component that will be shown together with other options. Does not get passed any props. */
  component?: React.ComponentType;
  /** Custom data attributes (for example `data-analytics-id`), rendered on the menu item element */
  [key: `data-${string}`]: string | undefined;
}

/** @internal */
export const MenuItem = React.memo(
  React.forwardRef<MenuItemElement, MenuItemProps>((props, ref) => {
    const {
      url,
      icon,
      label,
      variant = 'default',
      description,
      ariaLabel,
      ariaDescribedBy,
      ariaChecked,
      target,
      onClick,
      className,
      active,
      disabled,
      destructive,
      childItems,
      showLabelTooltipOnOverflow,
      role,
      tabIndex = -1,
      customSubMenuContainerStyles,
      shortcut,
      testId,
      iconColor,
      ...rest
    } = props;
    const menuSize = useContext(MenuSizeContext);
    const styles = useStyles2(getStyles, menuSize);
    // Ignore iconColor when destructive or disabled — those states own the colors.
    const resolvedIconColor = iconColor && !destructive && !disabled ? iconColor : undefined;
    const [isActive, setIsActive] = useState(active);
    const [isSubMenuOpen, setIsSubMenuOpen] = useState(false);
    const tooltipActions = useContext(MenuLabelTooltipContext);
    const hasSubMenu = Boolean(childItems?.length);
    const useLabelTooltip = !hasSubMenu && (showLabelTooltipOnOverflow ?? (onClick && tooltipActions?.has(onClick)));
    const labelRef = useRef<HTMLSpanElement>(null);
    const [showLabelTooltip, setShowLabelTooltip] = useState(false);
    const revealClippedLabel = () => {
      const label = labelRef.current;
      if (useLabelTooltip && label) {
        setShowLabelTooltip(label.scrollWidth > label.clientWidth);
      }
    };
    const onMouseEnter = () => {
      if (disabled) {
        return;
      }

      setIsSubMenuOpen(true);
      setIsActive(true);
      revealClippedLabel();
    };
    const onMouseLeave = () => {
      if (disabled) {
        return;
      }

      setIsSubMenuOpen(false);
      setIsActive(false);
      setShowLabelTooltip(false);
    };

    // Menu items are often built by spreading item objects, so only forward data attributes to the DOM.
    const dataAttributes = Object.fromEntries(Object.entries(rest).filter(([key]) => key.startsWith('data-')));

    const ItemElement = hasSubMenu ? 'div' : url === undefined ? 'button' : 'a';
    const itemStyle = cx(
      {
        [styles.item]: true,
        [styles.link]: variant === 'link' && !destructive && !disabled,
        [styles.active]: isActive,
        [styles.disabled]: disabled,
        [styles.destructive]: destructive && !disabled,
      },
      className
    );

    const disabledProps = {
      [ItemElement === 'button' ? 'disabled' : 'aria-disabled']: disabled,
      ...(ItemElement === 'a' && disabled && { href: undefined, onClick: undefined }),
      ...(disabled && {
        tabIndex: -1,
        ['data-disabled']: disabled, // used to identify disabled items in Menu.tsx
      }),
    };

    const localRef = useRef<MenuItemElement>(null);
    useImperativeHandle(ref, () => localRef.current!);

    const handleKeys = (event: React.KeyboardEvent) => {
      switch (event.key) {
        case 'Escape':
          setShowLabelTooltip(false);
          break;
        case ' ':
          if (ItemElement === 'a' && url) {
            event.preventDefault();
            localRef.current?.click();
          }
          if (hasSubMenu && !isSubMenuOpen) {
            event.preventDefault();
            event.stopPropagation();
            setIsSubMenuOpen(true);
            setIsActive(true);
            return;
          }
          break;
        case 'ArrowRight':
          event.preventDefault();
          event.stopPropagation();
          if (hasSubMenu) {
            setIsSubMenuOpen(true);
            setIsActive(true);
          }
          break;
        case 'Enter':
          if (hasSubMenu && !isSubMenuOpen) {
            event.preventDefault();
            event.stopPropagation();
            setIsSubMenuOpen(true);
            setIsActive(true);
            return;
          }
          break;
        default:
          break;
      }
    };

    const closeSubMenu = () => {
      setIsSubMenuOpen(false);
      setIsActive(false);
      localRef?.current?.focus();
    };

    const hasShortcut = Boolean(shortcut && shortcut.length > 0);
    const labelElement = (
      <span className={cx(styles.ellipsis, styles.label)} data-role="menuitem-label">
        {label}
      </span>
    );

    return (
      <ItemElement
        target={target}
        className={itemStyle}
        rel={target === '_blank' ? 'noopener noreferrer' : undefined}
        href={url}
        onClick={(event) => {
          if (hasSubMenu && !isSubMenuOpen) {
            event.preventDefault();
            event.stopPropagation();
          }
          onClick?.(event);
        }}
        onMouseEnter={onMouseEnter}
        onMouseLeave={onMouseLeave}
        onFocus={useLabelTooltip && !disabled ? revealClippedLabel : undefined}
        onBlur={useLabelTooltip ? () => setShowLabelTooltip(false) : undefined}
        onKeyDown={handleKeys}
        // Default to menuitem for all items (links and buttons) so screen readers announce
        // position correctly (e.g. "X of Y") and the menu has proper ARIA semantics.
        // Callers can override via the role prop.
        role={role ?? 'menuitem'}
        data-testid={testId}
        {...dataAttributes}
        data-role="menuitem" // used to identify menuitem in Menu.tsx
        ref={localRef}
        aria-label={ariaLabel}
        aria-describedby={ariaDescribedBy}
        aria-checked={ariaChecked}
        // Announce to screen readers that this item opens a submenu, and whether it is
        // currently expanded, so nested items (e.g. under "More...") are discoverable.
        aria-haspopup={hasSubMenu ? 'menu' : undefined}
        aria-expanded={hasSubMenu ? isSubMenuOpen : undefined}
        tabIndex={tabIndex}
        {...disabledProps}
      >
        <Stack direction="row" justifyContent="flex-start" alignItems="center">
          {icon && (
            <Icon
              name={icon}
              className={cx(styles.icon, resolvedIconColor && css({ color: resolvedIconColor }))}
              aria-hidden
            />
          )}
          {useLabelTooltip ? (
            <Tooltip content={label} placement="right" show={showLabelTooltip} ref={labelRef}>
              <OverflowLabel className={cx(styles.ellipsis, styles.label, styles.overflowLabel)}>{label}</OverflowLabel>
            </Tooltip>
          ) : (
            labelElement
          )}
          <div className={cx(styles.rightWrapper, { [styles.withShortcut]: hasShortcut })}>
            {hasShortcut && (
              <div className={styles.shortcut}>
                <Icon name="keyboard" title={t('grafana-ui.menu-item.keyboard-shortcut-label', 'Keyboard shortcut')} />
                {shortcut}
              </div>
            )}
            {hasSubMenu && (
              <SubMenu
                parentItemRef={localRef}
                items={childItems}
                isOpen={isSubMenuOpen}
                close={closeSubMenu}
                customStyle={customSubMenuContainerStyles}
              />
            )}
          </div>
        </Stack>
        {description && (
          <div
            className={cx(styles.description, styles.ellipsis, {
              [styles.descriptionWithIcon]: icon !== undefined,
            })}
          >
            {description}
          </div>
        )}
        {props.component ? <props.component /> : null}
      </ItemElement>
    );
  })
);

MenuItem.displayName = 'MenuItem';

function OverflowLabel(props: React.ComponentPropsWithRef<'span'>) {
  // The menu item owns roving focus; its tooltip anchor must not become a second tab stop.
  return <span {...props} data-role="menuitem-label" tabIndex={-1} />;
}

const getStyles = (theme: GrafanaTheme2, size: 'sm' | 'md' | undefined) => {
  const visualRefreshEnabled = theme.flags.visualDesignRefresh;
  const menuPadding = theme.components.menu.padding * theme.spacing.gridSize;
  return {
    item: css({
      ...(size
        ? {
            sm: theme.typography.bodySmall,
            md: theme.typography.body,
          }[size]
        : {}),
      background: 'none',
      cursor: 'pointer',
      whiteSpace: 'nowrap',
      color: visualRefreshEnabled ? theme.colors.text.primary : theme.colors.text.secondary,
      display: 'flex',
      flexDirection: 'column',
      alignItems: 'stretch',
      justifyContent: 'center',
      padding: theme.spacing(0.5, size === 'sm' ? 0.5 : 1.5),
      minHeight: theme.spacing(size === 'sm' ? 3 : 4),
      borderRadius: getInternalRadius(theme, menuPadding, { parentBorderWidth: 0, parentBorderRadius: 'lg' }),
      margin: 0,
      border: 'none',
      width: '100%',
      position: 'relative',

      '&:hover, &:focus-visible': {
        background: theme.colors.action.hover,
        color: visualRefreshEnabled ? theme.colors.text.maxContrast : theme.colors.text.primary,
        textDecoration: 'none',
      },

      '&:focus-visible': getFocusStyles(theme),
    }),
    overflowLabel: css({
      // Keep the label out of the menu's intrinsic width calculation.
      contain: 'inline-size',
      flexGrow: 1,
      minWidth: 0,
    }),
    label: css(
      !visualRefreshEnabled && {
        color: theme.colors.text.primary,
      }
    ),
    link: css({
      color: theme.colors.text.primary,
      '&:hover, &:focus-visible': {
        background: 'none',
        color: theme.colors.text.primary,
      },
      '&:hover > * > [data-role="menuitem-label"], &:focus-visible > * > [data-role="menuitem-label"]': {
        textDecoration: 'underline',
      },
    }),
    active: css({
      background: theme.colors.action.hover,
      // needed to show active items in forced colors mode
      '@media (forced-colors: active)': {
        outline: '1px solid transparent',
      },
    }),
    destructive: css(
      {
        color: theme.colors.error.text,

        svg: {
          color: theme.colors.error.text,
        },

        '&:hover, &:focus, &:focus-visible': {
          background: theme.colors.error.main,
          color: theme.colors.error.contrastText,

          svg: {
            color: theme.colors.error.contrastText,
          },
        },
      },
      visualRefreshEnabled && {
        '&:hover, &:focus, &:focus-visible': {
          background: theme.colors.error.background,
          color: theme.colors.error.contrastText,

          svg: {
            color: theme.colors.error.contrastText,
          },
        },
      }
    ),
    disabled: css({
      color: theme.colors.action.disabledText,
      label: 'menu-item-disabled',
      '&:hover, &:focus, &:focus-visible': {
        cursor: 'not-allowed',
        background: 'none',
        color: theme.colors.action.disabledText,
      },
    }),
    icon: css({
      opacity: 0.7,
    }),
    rightWrapper: css({
      display: 'flex',
      alignItems: 'center',
      marginLeft: 'auto',
    }),
    withShortcut: css({
      minWidth: theme.spacing(10.5),
    }),
    shortcut: css({
      display: 'flex',
      alignItems: 'center',
      gap: theme.spacing(1),
      marginLeft: theme.spacing(2),
    }),
    description: css({
      ...theme.typography.bodySmall,
      textAlign: 'start',
    }),
    descriptionWithIcon: css({
      marginLeft: theme.spacing(3),
    }),
    ellipsis: css({
      overflow: 'hidden',
      textOverflow: 'ellipsis',
      whiteSpace: 'nowrap',
    }),
  };
};
