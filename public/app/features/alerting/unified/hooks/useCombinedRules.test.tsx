import { renderHook } from '@testing-library/react';

import { config } from '@grafana/runtime';

import { GRAFANA_RULES_SOURCE_NAME } from '../utils/constants';

import { useCombinedRules } from './useCombinedRuleNamespaces';

const mockPrometheusRuleNamespacesUseQuery = jest.fn();
const mockRulerRulesUseQuery = jest.fn();

jest.mock('../api/alertRuleApi', () => ({
  alertRuleApi: {
    endpoints: {
      prometheusRuleNamespaces: {
        useQuery: (...args: unknown[]) => mockPrometheusRuleNamespacesUseQuery(...args),
      },
      rulerRules: {
        useQuery: (...args: unknown[]) => mockRulerRulesUseQuery(...args),
      },
    },
  },
}));

describe('useCombinedRules', () => {
  const originalUnifiedAlertingEnabled = config.unifiedAlertingEnabled;

  beforeEach(() => {
    mockPrometheusRuleNamespacesUseQuery.mockReturnValue({
      currentData: undefined,
      isLoading: false,
      error: undefined,
    });
    mockRulerRulesUseQuery.mockReturnValue({
      currentData: undefined,
      isLoading: false,
      error: undefined,
    });
  });

  afterEach(() => {
    config.unifiedAlertingEnabled = originalUnifiedAlertingEnabled;
    jest.clearAllMocks();
  });

  it('skips both rule queries when Unified Alerting is disabled', () => {
    config.unifiedAlertingEnabled = false;

    renderHook(() => useCombinedRules('dashboard-1', 42));

    expect(mockPrometheusRuleNamespacesUseQuery).toHaveBeenCalledWith(
      {
        ruleSourceName: GRAFANA_RULES_SOURCE_NAME,
        dashboardUid: 'dashboard-1',
        panelId: 42,
      },
      expect.objectContaining({ skip: true })
    );
    expect(mockRulerRulesUseQuery).toHaveBeenCalledWith(
      {
        rulerConfig: expect.any(Object),
        filter: { dashboardUID: 'dashboard-1', panelId: 42 },
      },
      expect.objectContaining({ skip: true })
    );
  });

  it('runs both rule queries when Unified Alerting is enabled', () => {
    config.unifiedAlertingEnabled = true;

    renderHook(() => useCombinedRules('dashboard-1', 42));

    expect(mockPrometheusRuleNamespacesUseQuery).toHaveBeenCalledWith(
      expect.objectContaining({ dashboardUid: 'dashboard-1', panelId: 42 }),
      expect.objectContaining({ skip: false })
    );
    expect(mockRulerRulesUseQuery).toHaveBeenCalledWith(
      expect.objectContaining({ filter: { dashboardUID: 'dashboard-1', panelId: 42 } }),
      expect.objectContaining({ skip: false })
    );
  });
});
