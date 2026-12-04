import { renderHook } from '@testing-library/react';

import { useLockBodyScroll } from './useLockBodyScroll';

jest.mock('@react-aria/overlays', () => ({
  ...jest.requireActual('@react-aria/overlays'),
  usePreventScroll: jest.fn(),
}));

// jsdom doesn't cascade the `overflow` shorthand from a stylesheet, so these check
// that the body carries the lock's class. The Storybook e2e test checks what the
// browser does with it.
const isBodyLocked = () => document.body.classList.length > 0;

describe('useLockBodyScroll', () => {
  it('keeps the body from taking the page while the lock is on', () => {
    const { rerender, unmount } = renderHook(
      ({ isDisabled }: { isDisabled: boolean }) => useLockBodyScroll(isDisabled),
      { initialProps: { isDisabled: true } }
    );

    expect(isBodyLocked()).toBe(false);

    rerender({ isDisabled: false });

    expect(isBodyLocked()).toBe(true);

    unmount();

    expect(isBodyLocked()).toBe(false);
  });

  it('holds the lock until the last overlay releases it, whatever order they close in', () => {
    const { unmount: closeFirst } = renderHook(() => useLockBodyScroll());
    const { unmount: closeSecond } = renderHook(() => useLockBodyScroll());

    closeFirst();

    expect(isBodyLocked()).toBe(true);

    closeSecond();

    expect(isBodyLocked()).toBe(false);
  });

  it("keeps the lock while a Select's own scroll lock writes to the body", () => {
    const { unmount } = renderHook(() => useLockBodyScroll());

    // In the browser, a Select's scroll lock replaces the body's inline overflow
    // while its menu is open and clears it once the menu closes.
    document.body.style.cssText = 'overflow: hidden;';

    expect(isBodyLocked()).toBe(true);

    document.body.style.cssText = '';

    expect(isBodyLocked()).toBe(true);

    unmount();

    expect(isBodyLocked()).toBe(false);
  });
});
