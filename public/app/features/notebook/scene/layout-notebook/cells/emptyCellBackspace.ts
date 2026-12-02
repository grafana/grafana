import { type KeyboardEvent } from 'react';

/**
 * Backspace deletes the block only while the editor's own document is empty. The caller passes that
 * from its live editor text rather than cell state: cell state can lag the caret by a render, and a
 * keystroke here must describe what is actually on screen. Anything else — text, a selection, a
 * modified shortcut — stays with CodeMirror.
 */
export function handleEmptyCellBackspace(
  event: KeyboardEvent<HTMLElement>,
  isEmpty: boolean,
  onDelete: (() => void) | undefined
): void {
  if (!onDelete || !isEmpty || event.key !== 'Backspace') {
    return;
  }
  if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) {
    return;
  }

  event.preventDefault();
  onDelete();
}
