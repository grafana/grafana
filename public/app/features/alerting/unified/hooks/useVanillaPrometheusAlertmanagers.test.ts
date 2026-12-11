import { renderHook, waitFor } from '@testing-library/react';

import {
  type AlertManagerDataSourceJsonData,
  AlertManagerImplementation,
  getAlertmanagerDataSources,
  useAlertmanagerDataSources,
} from '@grafana/alerting/internal';

import { mockDataSource } from '../mocks';
import { setupDataSources } from '../testSetup/datasources';
import { GRAFANA_RULES_SOURCE_NAME } from '../utils/constants';

import {
  isVanillaPrometheusAlertmanagerByName,
  useIsVanillaPrometheusAlertmanager,
} from './useVanillaPrometheusAlertmanagers';

jest.mock('@grafana/alerting/internal', () =>
  jest.requireActual('test/helpers/partialMock').partialMock(jest.requireActual('@grafana/alerting/internal'), {
    getAlertmanagerDataSources: jest.fn(),
    useAlertmanagerDataSources: jest.fn(),
  })
);

beforeEach(() => {
  const actual = jest.requireActual('@grafana/alerting/internal');
  jest.mocked(getAlertmanagerDataSources).mockImplementation(actual.getAlertmanagerDataSources);
  jest.mocked(useAlertmanagerDataSources).mockImplementation(actual.useAlertmanagerDataSources);
});

describe('isVanillaPrometheusAlertmanagerByName', () => {
  beforeEach(() => {
    setupDataSources(
      mockDataSource<AlertManagerDataSourceJsonData>({
        uid: 'vanilla',
        name: 'vanilla',
        type: 'alertmanager',
        jsonData: { implementation: AlertManagerImplementation.prometheus },
      }),
      mockDataSource<AlertManagerDataSourceJsonData>({
        uid: 'mimir',
        name: 'mimir',
        type: 'alertmanager',
        jsonData: { implementation: AlertManagerImplementation.mimir },
      })
    );
  });

  it.each([
    ['vanilla', true],
    ['mimir', false],
    ['unknown', false],
    [GRAFANA_RULES_SOURCE_NAME, false],
  ])('for %s, returns %s', async (name, expected) => {
    expect(await isVanillaPrometheusAlertmanagerByName(name)).toBe(expected);
  });

  it('reads the data source settings when the list does not have the name', async () => {
    // A rename while the list refresh fails leaves the old name in the list and the new name in the settings.
    jest.mocked(getAlertmanagerDataSources).mockResolvedValue([]);

    expect(await isVanillaPrometheusAlertmanagerByName('vanilla')).toBe(true);
    expect(await isVanillaPrometheusAlertmanagerByName('mimir')).toBe(false);
  });

  it('reads the data source settings when the list fails', async () => {
    jest.mocked(getAlertmanagerDataSources).mockRejectedValue(new Error('list request failed'));

    expect(await isVanillaPrometheusAlertmanagerByName('vanilla')).toBe(true);
    expect(await isVanillaPrometheusAlertmanagerByName('mimir')).toBe(false);
  });
});

describe('useIsVanillaPrometheusAlertmanager', () => {
  beforeEach(() => {
    setupDataSources(
      mockDataSource<AlertManagerDataSourceJsonData>({
        uid: 'vanilla',
        name: 'vanilla',
        type: 'alertmanager',
        jsonData: { implementation: AlertManagerImplementation.prometheus },
      })
    );
  });

  it('reports the type as known once the list loads', async () => {
    const { result } = renderHook(() => useIsVanillaPrometheusAlertmanager('vanilla'));

    expect(result.current.isTypeUnknown).toBe(true);
    await waitFor(() => expect(result.current.isTypeUnknown).toBe(false));
    expect(result.current.isVanilla).toBe(true);
  });

  it('reports the type as unknown when the list fails', () => {
    jest
      .mocked(useAlertmanagerDataSources)
      .mockReturnValue({ items: [], isLoading: false, error: new Error('list request failed') });

    const { result } = renderHook(() => useIsVanillaPrometheusAlertmanager('vanilla'));

    expect(result.current).toEqual(
      expect.objectContaining({ isVanilla: false, isLoading: false, isTypeUnknown: true })
    );
  });
});

describe('useIsVanillaPrometheusAlertmanager with a name that the list does not have', () => {
  beforeEach(() => {
    jest.mocked(useAlertmanagerDataSources).mockReturnValue({ items: [], isLoading: false });
  });

  it('reports the type as unknown', () => {
    const { result } = renderHook(() => useIsVanillaPrometheusAlertmanager('renamed'));

    expect(result.current).toEqual(expect.objectContaining({ isVanilla: false, isTypeUnknown: true }));
  });

  it('knows the type of the Grafana Alertmanager', () => {
    const { result } = renderHook(() => useIsVanillaPrometheusAlertmanager(GRAFANA_RULES_SOURCE_NAME));

    expect(result.current.isTypeUnknown).toBe(false);
  });
});
