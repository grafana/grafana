import { type RefObject } from 'react';

import { copyTextToClipboard } from './copyToClipboard';

interface Args {
  isSecureContext: boolean;
  clipboard?: Partial<Clipboard>;
  clipboardItem?: unknown;
  execCommand?: typeof document.execCommand;
  body?: typeof document.body;
}

const originalExecCommand = document.execCommand;
const originalBody = document.body;

function setupTests({ clipboard, clipboardItem, execCommand, isSecureContext, body }: Args) {
  Object.defineProperty(window, 'isSecureContext', { configurable: true, value: isSecureContext });
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: clipboard });
  Object.defineProperty(globalThis, 'ClipboardItem', { configurable: true, value: clipboardItem });
  Object.defineProperty(document, 'execCommand', { configurable: true, value: execCommand ?? originalExecCommand });
  Object.defineProperty(document, 'body', { configurable: true, value: body ?? originalBody });
}

describe('copyTextToClipboard', () => {
  afterEach(() => {
    jest.restoreAllMocks();
    Reflect.deleteProperty(window, 'isSecureContext');
    Reflect.deleteProperty(navigator, 'clipboard');
    Reflect.deleteProperty(globalThis, 'ClipboardItem');

    Object.defineProperty(document, 'execCommand', { configurable: true, value: originalExecCommand });
    Object.defineProperty(document, 'body', { configurable: true, value: originalBody });
  });

  it('should use the fallback when the Clipboard API is unavailable', async () => {
    const execCommand = jest.fn().mockReturnValue(true);
    setupTests({ isSecureContext: false, execCommand });

    await copyTextToClipboard('copy me');

    expect(execCommand).toHaveBeenCalledTimes(1);
    expect(execCommand).toHaveBeenCalledWith('copy');
  });

  it('copies a ready string before the caller can unmount its focus-managed container', async () => {
    const container = document.createElement('div');
    const execCommand = jest.fn(() => {
      expect(container.querySelector('textarea')).toHaveValue('copy me');
      return true;
    });
    setupTests({ isSecureContext: false, execCommand });

    const copied = copyTextToClipboard('copy me', { current: container });

    expect(execCommand).toHaveBeenCalledWith('copy');
    await copied;
  });

  it("writes through the clipboard of the button's window", async () => {
    const iframe = document.createElement('iframe');
    document.body.appendChild(iframe);
    const otherWindow = iframe.contentDocument!.defaultView!;
    const tabWriteText = jest.fn().mockResolvedValue(undefined);
    const otherWriteText = jest.fn().mockResolvedValue(undefined);
    setupTests({ isSecureContext: true, clipboard: { writeText: tabWriteText } });
    Object.defineProperty(otherWindow.navigator, 'clipboard', {
      value: { writeText: otherWriteText },
      configurable: true,
    });
    Object.defineProperty(otherWindow, 'isSecureContext', { value: true, configurable: true });
    const button = otherWindow.document.body.appendChild(otherWindow.document.createElement('button'));

    try {
      await copyTextToClipboard('log line', { current: button });

      expect(otherWriteText).toHaveBeenCalledWith('log line');
      expect(tabWriteText).not.toHaveBeenCalled();
    } finally {
      iframe.remove();
    }
  });

  it("uses the fallback in the button's window and restores its focus", async () => {
    const iframe = document.createElement('iframe');
    document.body.appendChild(iframe);
    const otherDocument = iframe.contentDocument!;
    const button = otherDocument.body.appendChild(otherDocument.createElement('button'));
    button.focus();
    const execCommand = jest.fn(() => {
      expect(button.querySelector('textarea')).toHaveValue('log line');
      return true;
    });
    Object.defineProperty(otherDocument, 'execCommand', { value: execCommand, configurable: true });

    try {
      await copyTextToClipboard('log line', { current: button });

      expect(execCommand).toHaveBeenCalledWith('copy');
      expect(otherDocument.activeElement).toBe(button);
      expect(button.querySelector('textarea')).toBeNull();
    } finally {
      iframe.remove();
    }
  });

  it('should append to ref when ref is set and the Clipboard API is unavailable', async () => {
    const execCommand = jest.fn().mockReturnValue(true);
    const appendChild = jest.fn();
    const ref = { current: { appendChild } } as unknown as RefObject<HTMLElement>;
    setupTests({ isSecureContext: false, execCommand });

    await copyTextToClipboard('copy me', ref);

    expect(execCommand).toHaveBeenCalledTimes(1);
    expect(execCommand).toHaveBeenCalledWith('copy');
    expect(appendChild).toHaveBeenCalledTimes(1);
    expect(appendChild).toHaveBeenCalledWith(expect.any(Object));
  });

  it('should append to document.body when no ref is set and the Clipboard API is unavailable', async () => {
    const execCommand = jest.fn().mockReturnValue(true);
    const appendChild = jest.fn();
    const body = { appendChild } as unknown as HTMLElement;
    setupTests({ isSecureContext: false, execCommand, body });

    await copyTextToClipboard('copy me');

    expect(execCommand).toHaveBeenCalledTimes(1);
    expect(execCommand).toHaveBeenCalledWith('copy');
    expect(appendChild).toHaveBeenCalledTimes(1);
    expect(appendChild).toHaveBeenCalledWith(expect.any(Object));
  });

  it('should focus previously focused element when the Clipboard API is unavailable', async () => {
    const execCommand = jest.fn().mockReturnValue(true);
    const element = document.createElement('div');
    element.focus = jest.fn();
    jest.spyOn(document, 'activeElement', 'get').mockReturnValue(element);

    setupTests({ isSecureContext: false, execCommand });

    await copyTextToClipboard('copy me');

    expect(element.focus).toHaveBeenCalled();
  });

  it('should use writeText when ClipboardItem is unavailable', async () => {
    const writeText = jest.fn().mockResolvedValue(undefined);
    setupTests({ isSecureContext: true, clipboard: { writeText } });

    await copyTextToClipboard('copy me');

    expect(writeText).toHaveBeenCalledTimes(1);
    expect(writeText).toHaveBeenCalledWith('copy me');
  });

  it('should use ClipboardItem and write when supported', async () => {
    const write = jest.fn().mockResolvedValue(undefined);
    const clipboardItem = jest.fn().mockImplementation((data) => ({ data }));
    setupTests({ isSecureContext: true, clipboard: { write }, clipboardItem });

    await copyTextToClipboard('copy me');

    expect(clipboardItem).toHaveBeenCalledTimes(1);
    expect(clipboardItem).toHaveBeenCalledWith({ 'text/plain': expect.any(Promise) });
    expect(await clipboardItem.mock.calls[0][0]['text/plain']).toBe('copy me');
    expect(write).toHaveBeenCalledTimes(1);
    expect(write).toHaveBeenCalledWith([expect.any(Object)]);
  });

  it('should issue the write while the text is still pending', async () => {
    const write = jest.fn().mockResolvedValue(undefined);
    const clipboardItem = jest.fn().mockImplementation((data) => ({ data }));
    setupTests({ isSecureContext: true, clipboard: { write }, clipboardItem });

    let resolveText: (value: string) => void = () => {};
    const text = new Promise<string>((resolve) => {
      resolveText = resolve;
    });

    const copied = copyTextToClipboard(text);

    expect(write).toHaveBeenCalledTimes(1);
    // The same promise, not a resolved copy of it.
    expect(clipboardItem.mock.calls[0][0]['text/plain']).toBe(text);

    resolveText('copy me');
    await expect(copied).resolves.toBeUndefined();
  });

  it('should reject when the clipboard write is refused', async () => {
    const write = jest.fn().mockRejectedValue(new Error('NotAllowedError'));
    const clipboardItem = jest.fn().mockImplementation((data) => ({ data }));
    setupTests({ isSecureContext: true, clipboard: { write }, clipboardItem });

    await expect(copyTextToClipboard('copy me')).rejects.toThrow('NotAllowedError');
  });

  it('should reject when the pending text fails to resolve', async () => {
    // A real clipboard rejects the write when the item's promise rejects; the stub has to be told to.
    const write = jest.fn((items) => items[0].data['text/plain']);
    const clipboardItem = jest.fn().mockImplementation((data) => ({ data }));
    setupTests({ isSecureContext: true, clipboard: { write }, clipboardItem });

    await expect(copyTextToClipboard(Promise.reject(new Error('403')))).rejects.toThrow('403');
  });

  it('should reject when writeText is refused', async () => {
    const writeText = jest.fn().mockRejectedValue(new Error('NotAllowedError'));
    setupTests({ isSecureContext: true, clipboard: { writeText } });

    await expect(copyTextToClipboard('copy me')).rejects.toThrow('NotAllowedError');
    expect(writeText).toHaveBeenCalledWith('copy me');
  });

  it('should reject without copying when the pending text fails to resolve outside a secure context', async () => {
    const execCommand = jest.fn().mockReturnValue(true);
    setupTests({ isSecureContext: false, execCommand });

    await expect(copyTextToClipboard(Promise.reject(new Error('403')))).rejects.toThrow('403');
    expect(execCommand).not.toHaveBeenCalled();
  });

  it('should reject when the execCommand fallback is refused', async () => {
    const execCommand = jest.fn().mockReturnValue(false);
    setupTests({ isSecureContext: false, execCommand });

    await expect(copyTextToClipboard('copy me')).rejects.toThrow();
    expect(execCommand).toHaveBeenCalledWith('copy');
    expect(document.querySelector('textarea')).toBeNull();
  });

  it('should clean up the fallback textarea and restore focus when execCommand throws', async () => {
    const execCommand = jest.fn().mockImplementation(() => {
      throw new Error('SecurityError');
    });
    const previous = document.createElement('button');
    document.body.appendChild(previous);
    previous.focus();
    setupTests({ isSecureContext: false, execCommand });

    await expect(copyTextToClipboard('copy me')).rejects.toThrow('SecurityError');

    expect(document.querySelector('textarea')).toBeNull();
    expect(previous).toHaveFocus();
    previous.remove();
  });
});
