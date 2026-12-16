import { useFloating, useInteractions, useMergeRefs } from '@floating-ui/react';
import { useRef, useState, useLayoutEffect, useMemo } from 'react';
import * as React from 'react';

import { selectors } from '@grafana/e2e-selectors';

import { Menu, type MenuProps } from '../Menu/Menu';
import { Portal } from '../Portal/Portal';

import { useMenuDismiss } from './useMenuDismiss';

export interface ContextMenuProps {
  /** Starting horizontal position for the menu */
  x: number;
  contextElement?: Element;
  /** Starting vertical position for the menu */
  y: number;
  /** Callback for closing the menu */
  onClose?: () => void;
  /** On menu open focus the first element */
  focusOnOpen?: boolean;
  /** Controls density for every item in the menu. */
  size?: MenuProps['size'];
  /** RenderProp function that returns menu items to display */
  renderMenuItems?: () => React.ReactNode;
  /** A function that returns header element */
  renderHeader?: () => React.ReactNode;
}

/**
 * A menu displaying additional options when it's not possible to show them at all times due to a space constraint.
 *
 * https://developers.grafana.com/ui/latest/index.html?path=/docs/overlays-contextmenu--docs
 */
export const ContextMenu = React.memo(
  ({ x, y, contextElement, onClose, focusOnOpen = true, size, renderMenuItems, renderHeader }: ContextMenuProps) => {
    const menuRef = useRef<HTMLDivElement>(null);
    // The origin supplies scroll ancestors without exempting its descendants from outside presses.
    const reference = useMemo(
      () =>
        contextElement
          ? {
              contextElement,
              getBoundingClientRect: () => contextElement.getBoundingClientRect(),
            }
          : undefined,
      [contextElement]
    );
    const { context, refs } = useFloating({
      open: true,
      onOpenChange: (open) => {
        if (!open) {
          onClose?.();
        }
      },
    });
    useLayoutEffect(() => {
      refs.setPositionReference(reference ?? null);
    }, [reference, refs]);
    const dismiss = useMenuDismiss(context, { escapeKey: false });
    const { getFloatingProps } = useInteractions([dismiss]);
    const floatingRef = useMergeRefs([menuRef, refs.setFloating]);
    const [positionStyles, setPositionStyles] = useState({});

    useLayoutEffect(() => {
      const menuElement = menuRef.current;
      if (menuElement) {
        const rect = menuElement.getBoundingClientRect();
        const OFFSET = 5;
        // the menu can render in another window than this one, such as a Document Picture-in-Picture window
        const { innerWidth, innerHeight } = menuElement.ownerDocument.defaultView ?? window;
        const collisions = {
          right: innerWidth < x + rect.width,
          bottom: innerHeight < y + rect.height + OFFSET,
        };

        setPositionStyles({
          position: 'fixed',
          left: collisions.right ? x - rect.width - OFFSET : x - OFFSET,
          top: Math.max(0, collisions.bottom ? y - rect.height - OFFSET : y + OFFSET),
        });
      }
    }, [x, y]);

    const header = renderHeader?.();
    const menuItems = renderMenuItems?.();
    const onOpen = (setFocusedItem: (a: number) => void) => {
      if (focusOnOpen) {
        setFocusedItem(0);
      }
    };
    const onKeyDown = (e: React.KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
      }
    };

    return (
      <Portal>
        <Menu
          size={size}
          header={header}
          ref={floatingRef}
          style={positionStyles}
          ariaLabel={selectors.components.Menu.MenuComponent('Context')}
          onOpen={onOpen}
          onClick={onClose}
          onClose={onClose}
          {...getFloatingProps({ onKeyDown })}
        >
          {menuItems}
        </Menu>
      </Portal>
    );
  }
);

ContextMenu.displayName = 'ContextMenu';
