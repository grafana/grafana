import { css } from '@emotion/css';
import clsx from 'clsx';
import { useImperativeHandle, useRef } from 'react';
import * as React from 'react';

import { type GrafanaTheme2 } from '@grafana/data';

import { useStyles2, useTheme2 } from '../../themes/ThemeContext';
import { Box, type BoxProps } from '../Layout/Box/Box';

import { MenuDivider } from './MenuDivider';
import { MenuGroup } from './MenuGroup';
import { MenuItem } from './MenuItem';
import { MenuLabelTooltipContext } from './MenuLabelTooltipContext';
import { MenuSizeContext } from './MenuSizeContext';
import { useMenuFocus } from './hooks';

export interface MenuProps extends React.HTMLAttributes<HTMLDivElement> {
  /** React element rendered at the top of the menu */
  header?: React.ReactNode;
  /** Controls menu item density. */
  size?: 'sm' | 'md';
  children: React.ReactNode;
  ariaLabel?: string;
  /** Whether to focus the first item when the menu opens. Defaults to true. */
  autoFocus?: boolean;
  /** Show the full label in a tooltip when a menu item is truncated. */
  showLabelTooltipOnOverflow?: boolean;
  onOpen?: (focusOnItem: (itemId: number) => void) => void;
  onClose?: () => void;
  onKeyDown?: React.KeyboardEventHandler;
}

/**
 * https://developers.grafana.com/ui/latest/index.html?path=/docs/overlays-menu--docs
 */
const MenuComp = React.forwardRef<HTMLDivElement, MenuProps>(
  (
    {
      header,
      children,
      ariaLabel,
      onOpen,
      onClose,
      onKeyDown,
      autoFocus = true,
      size = 'md',
      showLabelTooltipOnOverflow,
      ...otherProps
    },
    forwardedRef
  ) => {
    const styles = useStyles2(getStyles);
    const labelsUseTooltips = React.useContext(MenuLabelTooltipContext);
    const theme = useTheme2();
    const visualRefreshEnabled = theme.flags.visualDesignRefresh;
    const componentTokens = useComponentTokens();

    const localRef = useRef<HTMLDivElement>(null);
    useImperativeHandle(forwardedRef, () => localRef.current!);

    const [handleKeys] = useMenuFocus({ isMenuOpen: true, autoFocus, localRef, onOpen, onClose, onKeyDown });
    const visualRefreshProps: Partial<BoxProps> = {
      borderColor: 'weak',
      borderStyle: 'solid',
      boxShadow: 'z2',
    };

    return (
      <MenuSizeContext.Provider value={size}>
        <Box
          {...otherProps}
          aria-label={ariaLabel}
          backgroundColor="elevated"
          borderRadius={componentTokens.borderRadius}
          boxShadow="z3"
          display="inline-block"
          onKeyDown={handleKeys}
          padding={componentTokens.padding}
          ref={localRef}
          role="menu"
          tabIndex={-1}
          {...(visualRefreshEnabled && visualRefreshProps)}
        >
          {header && (
            <div
              className={clsx(
                styles.header,
                Boolean(children) && React.Children.toArray(children).length > 0 && styles.headerBorder
              )}
            >
              {header}
            </div>
          )}
          <MenuLabelTooltipContext.Provider value={showLabelTooltipOnOverflow ?? labelsUseTooltips}>
            {children}
          </MenuLabelTooltipContext.Provider>
        </Box>
      </MenuSizeContext.Provider>
    );
  }
);

MenuComp.displayName = 'Menu';

export const Menu = Object.assign(MenuComp, {
  Item: MenuItem,
  Divider: MenuDivider,
  Group: MenuGroup,
});

const useComponentTokens = () =>
  useStyles2((theme: GrafanaTheme2) => {
    const {
      components: { menu },
    } = theme;

    return {
      padding: menu.padding,
      borderRadius: menu.borderRadius,
    };
  });

const getStyles = (theme: GrafanaTheme2) => {
  return {
    header: css({
      padding: theme.spacing(0.5, 0.5, 1, 0.5),
    }),
    headerBorder: css({
      borderBottom: `1px solid ${theme.colors.border.weak}`,
      marginBottom: theme.spacing(0.5),
    }),
  };
};
