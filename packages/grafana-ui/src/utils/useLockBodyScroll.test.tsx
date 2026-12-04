import { renderHook } from '@testing-library/react';

import { useLockBodyScroll } from './useLockBodyScroll';

jest.mock('@react-aria/overlays', () => ({
  ...jest.requireActual('@react-aria/overlays'),
  usePreventScroll: jest.fn(),
}));

// jsdom doesn't cascade the `overflow` shorthand from a stylesheet, so these check
// that the body carries the lock's class. The Storybook e2e test checks what the
// browser does with it.
let bodyClassesBeforeTest: string[] = [];

// Emotion names the class, so these look for whatever the hook added to the body.
const lockClasses = () => [...document.body.classList].filter((name) => !bodyClassesBeforeTest.includes(name));

describe('useLockBodyScroll', () => {
  beforeEach(() => {
    bodyClassesBeforeTest = [...document.body.classList];
  });

  it('keeps the body from taking the page while the lock is on', () => {
    const { rerender, unmount } = renderHook(
      ({ isDisabled }: { isDisabled: boolean }) => useLockBodyScroll(isDisabled),
      { initialProps: { isDisabled: true } }
    );

    expect(lockClasses()).toEqual([]);

    rerender({ isDisabled: false });

    expect(lockClasses()).toHaveLength(1);

    unmount();

    expect(lockClasses()).toEqual([]);
  });

  it('holds the lock until the last overlay releases it, whatever order they close in', () => {
    const { unmount: closeFirst } = renderHook(() => useLockBodyScroll());
    const { unmount: closeSecond } = renderHook(() => useLockBodyScroll());

    closeFirst();

    expect(lockClasses()).toHaveLength(1);

    closeSecond();

    expect(lockClasses()).toEqual([]);
  });

  it("keeps the lock while a Select's own scroll lock writes to the body", () => {
    const { unmount } = renderHook(() => useLockBodyScroll());

    // In the browser, a Select's scroll lock replaces the body's inline overflow
    // while its menu is open and clears it once the menu closes.
    document.body.style.cssText = 'overflow: hidden;';

    expect(lockClasses()).toHaveLength(1);

    document.body.style.cssText = '';

    expect(lockClasses()).toHaveLength(1);

    unmount();

    expect(lockClasses()).toEqual([]);
  });
});
