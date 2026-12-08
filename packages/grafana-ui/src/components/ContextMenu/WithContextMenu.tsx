import { useState, type JSX } from 'react';
import * as React from 'react';

import { ContextMenu, type ContextMenuProps } from '../ContextMenu/ContextMenu';

import { type MenuAnchor, useAnchoredMenu } from './useAnchoredMenu';

/**
 * Anything we can resolve into a viewport `{ x, y }` position for the context menu:
 *   - A React or native pointer event → use `clientX`/`clientY` (legacy, click-driven path);
 *                                       keyboard-synthesized clicks (`detail` 0) anchor
 *                                       to the event's `currentTarget` element instead
 *   - A DOM/SVG element              → use the element's bounding-rect center
 *                                      (keyboard-driven path: trigger.focus()+Enter)
 *   - An explicit `{ x, y }` literal → use it directly
 */
export type OpenMenuTrigger = React.MouseEvent | Element | { x: number; y: number };

export interface WithContextMenuProps {
  /** Menu item trigger that accepts openMenu prop */
  children: (props: { openMenu: (trigger: OpenMenuTrigger) => void }) => JSX.Element;
  /** A function that returns an array of menu items */
  renderMenuItems: () => React.ReactNode;
  /** On menu open focus the first element */
  focusOnOpen?: boolean;
  /** Controls density for every item in the menu. */
  size?: ContextMenuProps['size'];
}

/**
 * Resolve any supported `OpenMenuTrigger` to viewport-relative `{ x, y }`
 * coordinates that `<ContextMenu>` can position against.
 *
 * For elements we use the bounding-rect center so the menu appears
 * anchored to the focused control (matters for keyboard activation
 * where there is no pointer position to read).
 */
function resolveTriggerPosition(trigger: OpenMenuTrigger): { x: number; y: number } {
  // narrow the WithContextMenuProps type => trigger: Element
  if (isElement(trigger)) {
    const rect = trigger.getBoundingClientRect();
    return {
      x: rect.left + rect.width / 2,
      y: rect.top + rect.height / 2,
    };
  }

  // trigger: MouseEvent
  if ('clientX' in trigger && 'clientY' in trigger) {
    // Keyboard or assistive-tech activation of a native control dispatches a
    // click without a pointer position (`detail` is 0 and the coordinates sit
    // at the viewport origin), so anchor to the element that fired the event
    // instead of placing the menu in the top-left corner.
    if (trigger.detail === 0 && isElement(trigger.currentTarget)) {
      return resolveTriggerPosition(trigger.currentTarget);
    }
    return { x: trigger.clientX, y: trigger.clientY };
  }

  // Manually defined coordinates
  return { x: trigger.x, y: trigger.y };
}

/**
 * Whether `value` is an element of any window. `instanceof Element` is false for elements of another window, such as a
 * Document Picture-in-Picture window.
 */
function isElement(value: unknown): value is Element {
  return typeof value === 'object' && value !== null && 'nodeType' in value && value.nodeType === Node.ELEMENT_NODE;
}

export const WithContextMenu = ({ children, renderMenuItems, focusOnOpen = true, size }: WithContextMenuProps) => {
  const [isMenuOpen, setIsMenuOpen] = useState(false);
  const [anchor, setAnchor] = useState<MenuAnchor>();
  const { position: menuPosition } = useAnchoredMenu(isMenuOpen ? anchor : undefined, () => setIsMenuOpen(false));
  return (
    <>
      {children({
        openMenu: (trigger) => {
          const position = resolveTriggerPosition(trigger);
          const element = isElement(trigger) ? trigger : 'currentTarget' in trigger ? trigger.currentTarget : null;
          setAnchor({
            clientX: position.x,
            clientY: position.y,
            contextElement: isElement(element) ? element : undefined,
          });
          setIsMenuOpen(true);
        },
      })}

      {isMenuOpen && (
        <ContextMenu
          onClose={() => setIsMenuOpen(false)}
          x={menuPosition.x}
          y={menuPosition.y}
          renderMenuItems={renderMenuItems}
          focusOnOpen={focusOnOpen}
          size={size}
        />
      )}
    </>
  );
};
