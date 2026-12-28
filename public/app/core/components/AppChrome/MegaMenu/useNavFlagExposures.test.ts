import { act, renderHook } from '@testing-library/react';
import { type PropsWithChildren } from 'react';
import { getWrapper } from 'test/test-utils';

import { setTestFlags } from '@grafana/test-utils/unstable';

import { contextSrv } from '../../../services/context_srv';

import { reportNavFlagExposuresOnce } from './navExperiment';
import { useNavFlagExposures } from './useNavFlagExposures';

jest.mock('./navExperiment', () => ({
  reportNavFlagExposuresOnce: jest.fn(),
}));

describe('useNavFlagExposures', () => {
  const wrapper = getWrapper({});
  const options = { wrapper: ({ children }: PropsWithChildren) => wrapper({ children }) };
  const originalSignedIn = contextSrv.isSignedIn;

  beforeEach(() => {
    contextSrv.isSignedIn = true;
  });

  afterEach(async () => {
    contextSrv.isSignedIn = originalSignedIn;
    // Wrapped in act() because the flag change updates the still-mounted hook
    await act(async () => {
      setTestFlags({});
    });
    jest.clearAllMocks();
  });

  it('reports the arm of each flag without the mega menu being involved', () => {
    setTestFlags({ 'grafana.navigationInfoArchRefresh': true, 'grafana.navigationAdminSubNav': false });

    renderHook(() => useNavFlagExposures(true), options);

    expect(reportNavFlagExposuresOnce).toHaveBeenCalledWith({ infoArchRefresh: true, adminSubNav: false });
  });

  it('reports nothing for a signed-out user', () => {
    contextSrv.isSignedIn = false;

    renderHook(() => useNavFlagExposures(true), options);

    expect(reportNavFlagExposuresOnce).not.toHaveBeenCalled();
  });

  it('reports nothing while it is disabled, and once it is enabled', () => {
    const { rerender } = renderHook(({ enabled }) => useNavFlagExposures(enabled), {
      ...options,
      initialProps: { enabled: false },
    });
    expect(reportNavFlagExposuresOnce).not.toHaveBeenCalled();

    rerender({ enabled: true });

    expect(reportNavFlagExposuresOnce).toHaveBeenCalledTimes(1);
  });
});
