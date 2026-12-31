import { renderHook } from '@testing-library/react';

import { getPreviewAssetsFolder } from 'app/core/utils/previewAssets';

import { type FeatureControlContextType, useFeatureControlContext } from './FeatureControlProvider';
import { useFeatureControlToggle } from './useFeatureControlToggle';

jest.mock('./FeatureControlProvider', () => ({ useFeatureControlContext: jest.fn() }));
jest.mock('app/core/utils/previewAssets', () => ({ getPreviewAssetsFolder: jest.fn() }));

const setIsOpen = jest.fn();

const setup = (context: Partial<FeatureControlContextType> = {}) => {
  jest.mocked(useFeatureControlContext).mockReturnValue({
    isAccessible: true,
    setIsAccessible: jest.fn(),
    isOpen: false,
    setIsOpen,
    overrides: [],
    isSuspended: false,
    resetToDefaults: jest.fn(),
    restoreOverrides: jest.fn(),
    ...context,
  });
  return renderHook(() => useFeatureControlToggle()).result.current;
};

describe('useFeatureControlToggle', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    jest.mocked(getPreviewAssetsFolder).mockReturnValue(undefined);
  });

  it('is inactive with no overrides and no preview assets', () => {
    expect(setup().isActive).toBe(false);
  });

  it('is active with an override', () => {
    expect(setup({ overrides: [{ key: 'a', value: 'true' }] }).isActive).toBe(true);
  });

  it('is active with preview assets', () => {
    jest.mocked(getPreviewAssetsFolder).mockReturnValue('pr-123');
    expect(setup().isActive).toBe(true);
  });

  it('opens when closed and closes when open', () => {
    setup().toggle();
    expect(setIsOpen).toHaveBeenLastCalledWith(true);

    const open = setup({ isOpen: true });
    expect(open.tooltip).toBe('Close feature control');
    open.toggle();
    expect(setIsOpen).toHaveBeenLastCalledWith(false);
  });
});
