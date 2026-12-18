import { type RefObject } from 'react';

type Ref = RefObject<HTMLElement | null>;

/**
 * Copy text to the clipboard. Uses the modern Clipboard API in secure contexts and falls back
 * to a hidden `<textarea>` + `document.execCommand('copy')` otherwise.
 *  If `appendTo` is provided, the fallback textarea is appended to that element rather than
 * `document.body`, useful when copying from inside a focus-managed region (e.g. react-aria's
 * `FocusScope`) where elements outside the managed subtree can't receive focus.
 *
 * @param text The text to copy, or a promise of it. A pending promise is passed on unresolved so the
 * write is issued inside the click's user activation — Safari refuses one made after an `await`.
 * @param appendTo An optional ref identifying the window to copy in and the fallback textarea's container.
 * @returns A promise that rejects when the copy fails.
 */
export async function copyTextToClipboard(text: string | Promise<string>, appendTo?: Ref): Promise<void> {
  const targetWindow = appendTo?.current?.ownerDocument?.defaultView ?? window;
  const clipboard = targetWindow.navigator.clipboard;
  if (!clipboard || !targetWindow.isSecureContext) {
    // Menu callers can unmount appendTo as soon as this call returns.
    copyTextToClipboardFallback(typeof text === 'string' ? text : await text, appendTo);
    return;
  }

  const ClipboardItem = targetWindow.ClipboardItem;
  if (typeof ClipboardItem === 'undefined' || !clipboard.write) {
    await clipboard.writeText(await text);
    return;
  }

  const type = 'text/plain';
  // Promise.resolve is identity for a native promise, so a pending one stays pending here.
  const clipboardItem = new ClipboardItem({ [type]: Promise.resolve(text) });
  await clipboard.write([clipboardItem]);
}

function copyTextToClipboardFallback(text: string, appendTo?: Ref) {
  const targetDocument = appendTo?.current?.ownerDocument ?? document;
  const targetWindow = targetDocument.defaultView ?? window;
  // select() moves focus into the textarea and removing it drops focus to <body>, so anything
  // watching blur (tooltips, menus) closes on copy. Put focus back where the caller had it.
  const previouslyFocused = targetDocument.activeElement;
  // Use a fallback method for browsers/contexts that don't support the Clipboard API.
  // See https://web.dev/async-clipboard/#feature-detection.
  // Use textarea so the user can copy multi-line content.
  const textarea = targetDocument.createElement('textarea');
  (appendTo?.current ?? targetDocument.body).appendChild(textarea);
  textarea.value = text;
  try {
    textarea.focus();
    textarea.select();
    // execCommand reports a refused copy by returning false rather than throwing.
    const copiedResult = targetDocument.execCommand('copy');
    if (!copiedResult) {
      throw new Error('Copying to the clipboard was refused by the browser');
    }
  } finally {
    textarea.remove();

    if (previouslyFocused instanceof targetWindow.HTMLElement) {
      previouslyFocused.focus();
    }
  }
}
