import { HttpResponse } from 'msw';
import { act, getWrapper, renderHook } from 'test/test-utils';

import { AccessControlAction } from 'app/types/accessControl';
import { type DataSourceRuleGroupIdentifier } from 'app/types/unified-alerting';

import { setupMswServer } from '../mockApi';
import { grantUserPermissions, mockRulerRuleGroup } from '../mocks';
import { mimirDataSource, setPrometheusRules, setRulerRuleGroupResolver } from '../mocks/server/configure';
import { alertingFactory } from '../mocks/server/db';

import { useRuleGroupConsistencyCheck } from './usePrometheusConsistencyCheck';

setupMswServer();
grantUserPermissions([AccessControlAction.AlertingRuleExternalRead]);

beforeEach(() => {
  jest.useFakeTimers({ doNotFake: ['performance'] });
});

afterEach(() => {
  jest.useRealTimers();
});

describe('useRuleGroupConsistencyCheck', () => {
  it('should time out when the group never becomes consistent', async () => {
    const { dataSource } = mimirDataSource();
    const groupIdentifier: DataSourceRuleGroupIdentifier = {
      groupOrigin: 'datasource',
      rulesSource: { uid: dataSource.uid, name: dataSource.name, ruleSourceType: 'datasource' },
      namespace: { name: 'test-namespace' },
      groupName: 'test-group',
    };
    setPrometheusRules(dataSource, [
      alertingFactory.prometheus.group.build({ name: 'test-group', file: 'test-namespace' }),
    ]);
    setRulerRuleGroupResolver(() => HttpResponse.json(mockRulerRuleGroup({ name: 'test-group', rules: [] })));

    const { result } = renderHook(() => useRuleGroupConsistencyCheck(), { wrapper: getWrapper({}) });

    let settled: Promise<string> | undefined;
    await act(async () => {
      settled = result.current.waitForGroupConsistency(groupIdentifier).then(
        () => 'resolved',
        (error: Error) => error.message
      );
      await jest.advanceTimersByTimeAsync(91 * 1000);
    });

    await expect(settled).resolves.toBe('Timeout while waiting for rule group consistency');
  });
});
