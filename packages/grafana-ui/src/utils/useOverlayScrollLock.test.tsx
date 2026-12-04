import { renderHook } from '@testing-library/react';

import { useOverlayScrollLock } from './useOverlayScrollLock';

jest.mock('@react-aria/overlays', () => ({
  ...jest.requireActual('@react-aria/overlays'),
  usePreventScroll: jest.fn(),
}));

// jsdom doesn't cascade the `overflow` shorthand from a stylesheet, so these check
// that the body carries the lock's class and what that class's rule says. The
// Storybook e2e test checks what the browser does with it.
let bodyClassesBeforeTest: string[] = [];

// Emotion names the class, so these look for whatever the hook added to the body.
const lockClasses = () => [...document.body.classList].filter((name) => !bodyClassesBeforeTest.includes(name));

const ruleFor = (className: string) =>
  Array.from(document.styleSheets)
    .flatMap((sheet) => Array.from(sheet.cssRules))
    .find((rule): rule is CSSStyleRule => rule instanceof CSSStyleRule && rule.selectorText === `.${className}`);

describe('useOverlayScrollLock', () => {
  beforeEach(() => {
    bodyClassesBeforeTest = [...document.body.classList];
  });

  it('keeps the body from taking the page while the lock is on', () => {
    const { rerender, unmount } = renderHook(
      ({ isDisabled }: { isDisabled: boolean }) => useOverlayScrollLock({ isDisabled }),
      { initialProps: { isDisabled: true } }
    );

    expect(lockClasses()).toEqual([]);

    rerender({ isDisabled: false });

    expect(lockClasses()).toHaveLength(1);

    unmount();

    expect(lockClasses()).toEqual([]);
  });

  it('releases the lock when it is disabled again while still mounted', () => {
    const { rerender } = renderHook(({ isDisabled }: { isDisabled: boolean }) => useOverlayScrollLock({ isDisabled }), {
      initialProps: { isDisabled: false },
    });

    expect(lockClasses()).toHaveLength(1);

    rerender({ isDisabled: true });

    expect(lockClasses()).toEqual([]);
  });

  it.each([
    { order: 'the first one opened closes first', closeFirstOpenedFirst: true },
    { order: 'the last one opened closes first', closeFirstOpenedFirst: false },
  ])('holds the lock until the last overlay releases it when $order', ({ closeFirstOpenedFirst }) => {
    const { unmount: closeFirstOpened } = renderHook(() => useOverlayScrollLock());
    const { unmount: closeLastOpened } = renderHook(() => useOverlayScrollLock());
    const [closeEarlier, closeLater] = closeFirstOpenedFirst
      ? [closeFirstOpened, closeLastOpened]
      : [closeLastOpened, closeFirstOpened];

    closeEarlier();

    expect(lockClasses()).toHaveLength(1);

    closeLater();

    expect(lockClasses()).toEqual([]);
  });

  it("makes the body's overflow visible on both axes, over any other rule or inline style", () => {
    renderHook(() => useOverlayScrollLock());

    // The body's global rule is `overflow-y: auto !important`, and a Select's
    // scroll lock writes an inline `overflow: hidden` while its menu is open.
    // Only an important rule on both axes wins over both.
    const [lockClass] = lockClasses();
    const rule = ruleFor(lockClass);

    expect(rule?.style.getPropertyValue('overflow')).toBe('visible');
    expect(rule?.style.getPropertyPriority('overflow')).toBe('important');
  });
});
