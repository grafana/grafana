import { renderHook, waitFor } from '@testing-library/react';
import { getWrapper } from 'test/test-utils';

import {
  type AlertManagerDataSourceJsonData,
  AlertManagerImplementation,
  GRAFANA_BUILT_IN_ALERTMANAGER,
  useAlertmanagerDataSources,
} from '@grafana/alerting/internal';
import { AlertmanagerChoice } from 'app/plugins/datasource/alertmanager/types';
import { AccessControlAction } from 'app/types/accessControl';

import { setupMswServer } from '../mockApi';
import { grantUserPermissions, mockDataSource } from '../mocks';
import { setAlertmanagerChoices } from '../mocks/server/configure';
import { setupDataSources } from '../testSetup/datasources';
import { DataSourceType } from '../utils/datasource';

import { useDataSourcesForNotifications } from './useDataSourcesForNotifications';

jest.mock('@grafana/alerting/internal', () =>
  jest.requireActual('test/helpers/partialMock').partialMock(jest.requireActual('@grafana/alerting/internal'), {
    useAlertmanagerDataSources: jest.fn(),
  })
);

setupMswServer();

const wrapper = () => getWrapper({ renderWithRouter: true });

beforeEach(() => {
  jest
    .mocked(useAlertmanagerDataSources)
    .mockImplementation(jest.requireActual('@grafana/alerting/internal').useAlertmanagerDataSources);
});

function alertmanager(name: string, handleGrafanaManagedAlerts: boolean) {
  return mockDataSource<AlertManagerDataSourceJsonData>({
    uid: name,
    name,
    type: DataSourceType.Alertmanager,
    jsonData: { implementation: AlertManagerImplementation.mimir, handleGrafanaManagedAlerts },
  });
}

// The names are out of order, so the test also covers the sort.
function setupAlertmanagers() {
  setupDataSources(alertmanager('zebra', true), alertmanager('not-receiving', false), alertmanager('apple', true));
}

const builtInPermissions = [AccessControlAction.AlertingNotificationsRead];
const externalPermissions = [AccessControlAction.AlertingNotificationsExternalRead];

async function getLoadedHookResult() {
  const { result } = renderHook(() => useDataSourcesForNotifications(), { wrapper: wrapper() });
  await waitFor(() => expect(result.current.isLoading).toBe(false));
  return result;
}

describe('useDataSourcesForNotifications', () => {
  describe.each([
    { choice: AlertmanagerChoice.Internal, expected: ['grafana'] },
    { choice: AlertmanagerChoice.External, expected: ['apple', 'zebra'] },
    { choice: AlertmanagerChoice.All, expected: ['grafana', 'apple', 'zebra'] },
  ])('with the Alertmanager choice $choice', ({ choice, expected }) => {
    it('returns the Alertmanagers that receive Grafana-managed alerts, built-in first, then by name', async () => {
      grantUserPermissions([...builtInPermissions, ...externalPermissions]);
      setupAlertmanagers();
      setAlertmanagerChoices(choice, 2);

      const result = await getLoadedHookResult();

      await waitFor(() => expect(result.current.items.map((am) => am.name)).toEqual(expected));
    });
  });

  it.each([
    { label: 'built-in only', permissions: builtInPermissions, expected: ['grafana'] },
    { label: 'external only', permissions: externalPermissions, expected: ['apple', 'zebra'] },
    { label: 'no', permissions: [], expected: [] },
  ])(
    'with $label read permission, returns only the Alertmanagers the user can read',
    async ({ permissions, expected }) => {
      grantUserPermissions(permissions);
      setupAlertmanagers();
      setAlertmanagerChoices(AlertmanagerChoice.All, 2);

      const result = await getLoadedHookResult();

      await waitFor(() => expect(result.current.items.map((am) => am.name)).toEqual(expected));
    }
  );

  it('returns the built-in Alertmanager item', async () => {
    grantUserPermissions(builtInPermissions);
    setupDataSources();
    setAlertmanagerChoices(AlertmanagerChoice.Internal, 0);

    const result = await getLoadedHookResult();

    expect(result.current.items).toEqual([GRAFANA_BUILT_IN_ALERTMANAGER]);
  });

  it('includes both while the Alertmanager choice is unknown', () => {
    grantUserPermissions([...builtInPermissions, ...externalPermissions]);
    const apple = alertmanager('apple', true);
    const external = {
      uid: apple.uid,
      name: apple.name,
      type: DataSourceType.Alertmanager,
      meta: apple.meta,
      hasConfigurationAPI: true,
      handleGrafanaManagedAlerts: true,
    } as const;
    jest.mocked(useAlertmanagerDataSources).mockReturnValue({ items: [external], isLoading: false });

    const { result } = renderHook(() => useDataSourcesForNotifications(), { wrapper: wrapper() });

    // The first render happens before the configuration status request resolves.
    expect(result.current.items).toEqual([GRAFANA_BUILT_IN_ALERTMANAGER, external]);
    expect(result.current.isLoading).toBe(false);
  });

  it('returns no items while the list loads', async () => {
    grantUserPermissions([...builtInPermissions, ...externalPermissions]);
    setAlertmanagerChoices(AlertmanagerChoice.All, 1);
    jest.mocked(useAlertmanagerDataSources).mockReturnValue({ items: [], isLoading: true });

    const { result } = renderHook(() => useDataSourcesForNotifications(), { wrapper: wrapper() });

    expect(result.current).toEqual({ items: [], isLoading: true });
  });

  it('returns the built-in Alertmanager and the error when the list fails', async () => {
    grantUserPermissions([...builtInPermissions, ...externalPermissions]);
    setAlertmanagerChoices(AlertmanagerChoice.All, 1);
    const error = new Error('list failed');
    jest.mocked(useAlertmanagerDataSources).mockReturnValue({ items: [], isLoading: false, error });

    const result = await getLoadedHookResult();

    expect(result.current).toEqual({ items: [GRAFANA_BUILT_IN_ALERTMANAGER], isLoading: false, error });
  });

  it('returns no items and the error when the list fails while the choice is External', async () => {
    grantUserPermissions([...builtInPermissions, ...externalPermissions]);
    setAlertmanagerChoices(AlertmanagerChoice.External, 1);
    const error = new Error('list failed');
    jest.mocked(useAlertmanagerDataSources).mockReturnValue({ items: [], isLoading: false, error });

    const { result } = renderHook(() => useDataSourcesForNotifications(), { wrapper: wrapper() });

    await waitFor(() => expect(result.current).toEqual({ items: [], isLoading: false, error }));
  });

  it.each([
    { label: 'the choice is Internal', permissions: [...builtInPermissions, ...externalPermissions], internal: true },
    { label: 'the user cannot read external Alertmanagers', permissions: builtInPermissions, internal: false },
  ])('ignores the list loading state and error when $label', async ({ permissions, internal }) => {
    grantUserPermissions(permissions);
    setAlertmanagerChoices(internal ? AlertmanagerChoice.Internal : AlertmanagerChoice.All, 1);
    jest
      .mocked(useAlertmanagerDataSources)
      .mockReturnValue({ items: [], isLoading: false, error: new Error('list failed') });

    const { result } = renderHook(() => useDataSourcesForNotifications(), { wrapper: wrapper() });

    await waitFor(() => expect(result.current).toEqual({ items: [GRAFANA_BUILT_IN_ALERTMANAGER], isLoading: false }));
  });
});
