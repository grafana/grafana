import { configureStore } from '@reduxjs/toolkit';
import { of } from 'rxjs';

import { getBackendSrv } from '@grafana/runtime';

import { generatedAPI } from './index';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getBackendSrv: jest.fn(),
}));

it('sends a theme change as a JSON merge patch for router-served preferences', async () => {
  const fetch = jest.fn().mockReturnValue(of({ data: {} }));
  jest.mocked(getBackendSrv).mockReturnValue({ ...getBackendSrv(), fetch });
  const store = configureStore({
    reducer: { [generatedAPI.reducerPath]: generatedAPI.reducer },
    middleware: (getDefaultMiddleware) => getDefaultMiddleware().concat(generatedAPI.middleware),
  });

  try {
    await store
      .dispatch(generatedAPI.endpoints.updatePreferences.initiate({ name: 'user', patch: { spec: { theme: 'dark' } } }))
      .unwrap();

    expect(fetch).toHaveBeenCalledWith(
      expect.objectContaining({
        method: 'PATCH',
        headers: { 'Content-Type': 'application/merge-patch+json' },
        data: { spec: { theme: 'dark' } },
      })
    );
  } finally {
    store.dispatch(generatedAPI.util.resetApiState());
  }
});
