import { act, renderHook } from '@testing-library/react';

import { useAction } from './useAction';

describe('useAction', () => {
  it.each([false, true])(
    'ignores an older failure after the latest action settles (latest fails: %s)',
    async (fails) => {
      const { result } = renderHook(() => useAction());
      let rejectOlder!: (error: Error) => void;
      const older = new Promise<void>((_, reject) => {
        rejectOlder = reject;
      });
      let olderResult!: Promise<boolean>;
      act(() => {
        olderResult = result.current.run(older);
      });

      const latestError = new Error('Latest failure');
      await act(async () => {
        expect(await result.current.run(fails ? Promise.reject(latestError) : Promise.resolve())).toBe(!fails);
      });
      expect(result.current.error).toBe(fails ? latestError : undefined);

      await act(async () => {
        rejectOlder(new Error('Older failure'));
        expect(await olderResult).toBe(false);
      });
      expect(result.current.error).toBe(fails ? latestError : undefined);
    }
  );
});
