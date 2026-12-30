import { renderHook, waitFor } from '@testing-library/react';

import { useUnsupportedCounts } from './useUnsupportedCounts';

const mockDispatch = jest.fn();

jest.mock('app/types/store', () => ({
  ...jest.requireActual('app/types/store'),
  useDispatch: () => mockDispatch,
}));

describe('useUnsupportedCounts', () => {
  beforeEach(() => {
    mockDispatch.mockReset();
    mockDispatch.mockReturnValue({ unwrap: () => Promise.resolve({ counts: [] }) });
  });

  it('requests the counts of each folder when enabled', async () => {
    const { result } = renderHook(() => useUnsupportedCounts(['a', 'b'], true, new Set()));

    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(mockDispatch).toHaveBeenCalledTimes(2);
  });

  it('sends no request when disabled', () => {
    const { result } = renderHook(() => useUnsupportedCounts(['a', 'b'], false, new Set()));

    expect(result.current.isLoading).toBe(false);
    expect(mockDispatch).not.toHaveBeenCalled();
  });

  it('lists the failed folders in the order the folders were given', async () => {
    // The first folder fails last, so the failures finish out of order.
    let calls = 0;
    mockDispatch.mockImplementation(() => {
      const delayMs = calls++ === 0 ? 20 : 0;
      return {
        unwrap: () => new Promise((_, reject) => setTimeout(() => reject(new Error('boom')), delayMs)),
      };
    });
    const { result } = renderHook(() => useUnsupportedCounts(['a', 'b', 'c'], true, new Set()));

    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(result.current.failedFolders.map((folder) => folder.uid)).toEqual(['a', 'b', 'c']);
  });
});
