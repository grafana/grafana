import { act, renderHook } from '@testing-library/react';

import { locationService } from './LocationService';
import { isHostedInSettings, registerSettingsHost, useIsHostedInSettings } from './settingsHost';

describe('settings host', () => {
  afterEach(() => {
    registerSettingsHost(undefined);
    act(() => locationService.push('/'));
  });

  it('is false while no host is registered', () => {
    locationService.push('/a/p/settings');
    expect(isHostedInSettings('/a/p/settings')).toBe(false);
    expect(renderHook(() => useIsHostedInSettings()).result.current).toBe(false);
  });

  it('asks the registered host about the given path, or the current one', () => {
    registerSettingsHost((pathname) => pathname.startsWith('/a/p/'));
    expect(isHostedInSettings('/a/p/x')).toBe(true);
    expect(isHostedInSettings('/a/q/x')).toBe(false);
    locationService.push('/a/p/y');
    expect(isHostedInSettings()).toBe(true);
  });

  it('follows the location in the hook', () => {
    registerSettingsHost((pathname) => pathname.startsWith('/a/p/'));
    locationService.push('/elsewhere');
    const { result } = renderHook(() => useIsHostedInSettings());
    expect(result.current).toBe(false);

    act(() => locationService.push('/a/p/page'));
    expect(result.current).toBe(true);
  });
});
