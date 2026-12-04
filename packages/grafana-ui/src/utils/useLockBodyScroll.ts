import { usePreventScroll } from '@react-aria/overlays';
import { useLayoutEffect } from 'react';

/**
 * Locks page scrolling while an overlay is open, keeping the page's scroll
 * position.
 *
 * `usePreventScroll` hides overflow on the root element. Grafana's body
 * carries `height: 100%; overflow-y: auto`, so the page's overflow would move
 * to the body and the viewport's offset would be clamped to zero, sending the
 * page behind the overlay to the top. Keeping the body's overflow visible for
 * as long as the lock is on leaves that overflow on the root, where hiding it
 * stops scrolling without moving the reader.
 */
export function useLockBodyScroll(isDisabled = false) {
  usePreventScroll({ isDisabled });

  // Declared after `usePreventScroll` so the body keeps its overflow until the
  // lock is gone: releasing it first would clamp the page to the top before the
  // root can scroll again.
  useLayoutEffect(() => {
    if (isDisabled) {
      return;
    }

    const { style } = document.body;
    const previous = style.getPropertyValue('overflow-y');
    const priority = style.getPropertyPriority('overflow-y');

    style.setProperty('overflow-y', 'visible', 'important');

    return () => {
      if (previous) {
        style.setProperty('overflow-y', previous, priority);
      } else {
        style.removeProperty('overflow-y');
      }
    };
  }, [isDisabled]);
}
