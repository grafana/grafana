import { renderHook } from '@testing-library/react';

import { useLockBodyScroll } from './useLockBodyScroll';

jest.mock('@react-aria/overlays', () => ({
  ...jest.requireActual('@react-aria/overlays'),
  usePreventScroll: jest.fn(),
}));

describe('useLockBodyScroll', () => {
  afterEach(() => {
    document.body.style.removeProperty('overflow-y');
  });

  it('keeps the body from taking the page while the lock is on', () => {
    const { rerender, unmount } = renderHook(
      ({ isDisabled }: { isDisabled: boolean }) => useLockBodyScroll(isDisabled),
      { initialProps: { isDisabled: true } }
    );

    expect(document.body.style.getPropertyValue('overflow-y')).toBe('');

    rerender({ isDisabled: false });

    expect(document.body.style.getPropertyValue('overflow-y')).toBe('visible');
    expect(document.body.style.getPropertyPriority('overflow-y')).toBe('important');

    unmount();

    expect(document.body.style.getPropertyValue('overflow-y')).toBe('');
  });

  it('restores an overflow the body already carried', () => {
    document.body.style.setProperty('overflow-y', 'clip', 'important');
    const { unmount } = renderHook(() => useLockBodyScroll());

    expect(document.body.style.getPropertyValue('overflow-y')).toBe('visible');

    unmount();

    expect(document.body.style.getPropertyValue('overflow-y')).toBe('clip');
    expect(document.body.style.getPropertyPriority('overflow-y')).toBe('important');

    document.body.style.removeProperty('overflow-y');
  });
});
