import { renderHook } from '@testing-library/react';
import { act, getWrapper, waitFor } from 'test/test-utils';

import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { buildBreadcrumbs } from 'app/core/components/Breadcrumbs/utils';
import { configureStore } from 'app/store/configureStore';

import { useOrgSettingsPageNav } from './orgSettingsNav';

describe('useOrgSettingsPageNav', () => {
  afterEach(async () => {
    // setTestFlags fires OpenFeature events that update the still-mounted hook.
    await act(async () => {
      setTestFlags({});
    });
  });

  it('adds only the tab to the breadcrumbs when Grafana is served from a sub path', async () => {
    setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: true });
    const node = { id: 'org-settings', text: 'Default preferences', url: '/grafana/org' };
    const wrapper = getWrapper({
      renderWithRouter: true,
      store: configureStore({ navIndex: { 'org-settings': node } }),
    });

    const { result } = renderHook(() => useOrgSettingsPageNav('dashboards'), { wrapper });
    await waitFor(() => expect(result.current).toBeDefined());

    expect(buildBreadcrumbs(node, result.current).map((crumb) => crumb.text)).toEqual([
      'Default preferences',
      'Dashboards',
    ]);
  });

  // The page header shows pageNav in place of the node, so it needs the node's icon.
  it("keeps the node's icon for the page header", async () => {
    setTestFlags({ [FlagKeys.GrafanaDashboardPreferences]: true });
    const node = { id: 'org-settings', text: 'Default preferences', url: '/org', icon: 'sliders-v-alt' as const };
    const wrapper = getWrapper({
      renderWithRouter: true,
      store: configureStore({ navIndex: { 'org-settings': node } }),
    });

    const { result } = renderHook(() => useOrgSettingsPageNav('general'), { wrapper });
    await waitFor(() => expect(result.current).toBeDefined());

    expect(result.current?.icon).toBe('sliders-v-alt');
  });
});
