import { css } from '@emotion/css';
import { usePreventScroll } from '@react-aria/overlays';
import { useLayoutEffect } from 'react';

// A stylesheet rule rather than an inline style: Select's own scroll lock
// overwrites the body's inline `overflow` while its menu is open and clears it
// when the menu closes, taking an inline override with it while the overlay is
// still open. Both axes, because a hidden `overflow-x` turns a visible
// `overflow-y` into `auto`, and the body would take the page's overflow after all.
const keepOverflowOnRoot = css({
  label: 'overlay-scroll-lock',
  overflow: 'visible !important',
});

// Counted across overlays, the way `usePreventScroll` counts its own lock, so
// the body is released with the last of them, whatever order they close in.
let activeLocks = 0;

interface OverlayScrollLockOptions {
  /** Leaves the page unlocked, for example while the overlay is closed. */
  isDisabled?: boolean;
}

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
 *
 * Lock the page through this hook rather than calling `usePreventScroll`
 * directly: a lock this hook doesn't count can outlast the last overlay's, and
 * the page jumps to the top when the body is released under it.
 */
export function useOverlayScrollLock({ isDisabled = false }: OverlayScrollLockOptions = {}) {
  usePreventScroll({ isDisabled });

  useLayoutEffect(() => {
    if (isDisabled) {
      return;
    }

    activeLocks++;
    document.body.classList.add(keepOverflowOnRoot);

    return () => {
      activeLocks--;
      if (activeLocks === 0) {
        document.body.classList.remove(keepOverflowOnRoot);
      }
    };
  }, [isDisabled]);
}
