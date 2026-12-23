import { act, renderHook } from '@testing-library/react';

import { useStoredAction } from './useStoredAction';

const recordReadBy = (read: () => Promise<unknown>) => ({ isFetching: false, refetch: () => ({ unwrap: read }) });

describe('useStoredAction', () => {
  it('stays busy until the record is read again', async () => {
    let finishRead!: () => void;
    const read = new Promise<void>((resolve) => {
      finishRead = resolve;
    });
    const { result } = renderHook(() => useStoredAction(recordReadBy(() => read)));

    let saved!: Promise<boolean>;
    await act(async () => {
      saved = result.current.save(Promise.resolve());
    });
    expect(result.current.busy).toBe(true);

    await act(async () => {
      finishRead();
      expect(await saved).toBe(true);
    });
    expect(result.current.busy).toBe(false);
    expect(result.current.error).toBeUndefined();
  });

  it('does not read the record after a failed write', async () => {
    const read = jest.fn();
    const failure = new Error('Write failed');
    const { result } = renderHook(() => useStoredAction(recordReadBy(read)));

    await act(async () => {
      expect(await result.current.save(Promise.reject(failure))).toBe(false);
    });

    expect(read).not.toHaveBeenCalled();
    expect(result.current.error).toBe(failure);
    expect(result.current.busy).toBe(false);
  });

  it('fails the save when the record cannot be read again', async () => {
    const failure = new Error('Read failed');
    const { result } = renderHook(() => useStoredAction(recordReadBy(() => Promise.reject(failure))));

    await act(async () => {
      expect(await result.current.save(Promise.resolve())).toBe(false);
    });

    expect(result.current.error).toBe(failure);
    expect(result.current.busy).toBe(false);
  });
});
