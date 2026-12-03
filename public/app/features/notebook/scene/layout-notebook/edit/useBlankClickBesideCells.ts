import { useEffect } from 'react';

import { NOTEBOOK_CELL_FRAME_CLASS } from './cellClassNames';

/** What a click on is the target's own business: it takes the focus itself, so it is left alone. */
const OWN_FOCUS = [
  'button',
  'a',
  'input',
  'textarea',
  'select',
  '[contenteditable]',
  '[role="button"]',
  '[role="menu"]',
  '[role="menuitem"]',
  '[role="dialog"]',
  // The comment boxes float outside the cells.
  '[role="group"][aria-label]',
].join(',');

/**
 * Clicking blank space level with a cell, beside it or in the gutter around it, is not a click on the cell.
 * Left to the browser it puts the caret in the cell's editor on that row, which focuses the cell and so goes
 * into it (and its comments). This keeps that click from focusing anything, and lets go of whatever had the
 * focus, as a click on blank space elsewhere does. Clicks on the cell's own content, and on any control, are
 * left alone.
 */
export function useBlankClickBesideCells(contentClass: string, enabled: boolean) {
  useEffect(() => {
    if (!enabled) {
      return;
    }
    const onMouseDown = (event: MouseEvent) => {
      const target = event.target;
      if (!(target instanceof Element) || event.button !== 0) {
        return;
      }
      if (target.closest(`.${contentClass}`) || target.closest(OWN_FOCUS)) {
        return;
      }
      const levelWithACell = Array.from(document.querySelectorAll(`.${NOTEBOOK_CELL_FRAME_CLASS}`)).some((frame) => {
        const { top, bottom } = frame.getBoundingClientRect();
        return event.clientY >= top && event.clientY <= bottom;
      });
      if (!levelWithACell) {
        return;
      }
      event.preventDefault();
      if (document.activeElement instanceof HTMLElement) {
        document.activeElement.blur();
      }
    };
    document.addEventListener('mousedown', onMouseDown);
    return () => document.removeEventListener('mousedown', onMouseDown);
  }, [contentClass, enabled]);
}
