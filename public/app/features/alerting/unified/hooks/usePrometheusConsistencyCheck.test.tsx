import { HttpResponse, delay } from 'msw';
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
  // Jest's fake performance has no mark() or measure(), so only now() follows the fake clock.
  jest.useFakeTimers({ doNotFake: ['performance'] });
  jest.spyOn(performance, 'now').mockImplementation(() => Date.now());
});

afterEach(() => {
  jest.useRealTimers();
  jest.mocked(performance.now).mockRestore();
});

describe('useRuleGroupConsistencyCheck', () => {
  function setUpGroupThatNeverGetsInSync() {
    const { dataSource } = mimirDataSource();
    setPrometheusRules(dataSource, [
      alertingFactory.prometheus.group.build({ name: 'test-group', file: 'test-namespace' }),
    ]);
    setRulerRuleGroupResolver(() => HttpResponse.json(mockRulerRuleGroup({ name: 'test-group', rules: [] })));

    return makeGroupIdentifier(dataSource);
  }

  it('should time out when the group never becomes consistent', async () => {
    const groupIdentifier = setUpGroupThatNeverGetsInSync();
    const { result } = renderHook(() => useRuleGroupConsistencyCheck(), { wrapper: getWrapper({}) });

    let settled: Promise<string> | undefined;
    await act(async () => {
      settled = startWaiting(result.current.waitForGroupConsistency(groupIdentifier));
      await jest.advanceTimersByTimeAsync(91 * 1000);
    });

    expect(await settled).toBe('Timeout while waiting for rule group consistency');
  });

  it('should not time out when aborted during the last pause', async () => {
    const groupIdentifier = setUpGroupThatNeverGetsInSync();
    const { result } = renderHook(() => useRuleGroupConsistencyCheck(), { wrapper: getWrapper({}) });
    const controller = new AbortController();

    let settled: Promise<string> | undefined;
    await act(async () => {
      settled = startWaiting(result.current.waitForGroupConsistency(groupIdentifier, controller.signal));
      // The last pause runs from 87s to the 90s deadline.
      await jest.advanceTimersByTimeAsync(89 * 1000);
    });
    controller.abort();
    await act(() => jest.advanceTimersByTimeAsync(10 * 1000));

    expect(await settled).toBe('resolved');
  });

  it('should not report the result of a check that finishes after the abort', async () => {
    const { dataSource } = mimirDataSource();
    setPrometheusRules(dataSource, []);
    setRulerRuleGroupResolver(async () => {
      await delay(5 * 1000);
      return HttpResponse.json({ message: 'group does not exist' }, { status: 404 });
    });
    const groupIdentifier = makeGroupIdentifier(dataSource);
    const { result } = renderHook(() => useRuleGroupConsistencyCheck(), { wrapper: getWrapper({}) });
    const controller = new AbortController();

    let settled: Promise<string> | undefined;
    await act(async () => {
      settled = startWaiting(result.current.waitForGroupConsistency(groupIdentifier, controller.signal));
      await jest.advanceTimersByTimeAsync(1000);
    });
    controller.abort();
    await act(() => jest.advanceTimersByTimeAsync(10 * 1000));

    expect(await settled).toBe('resolved');
    expect(result.current.groupConsistent).toBeUndefined();
  });
});

function makeGroupIdentifier(dataSource: { uid: string; name: string }): DataSourceRuleGroupIdentifier {
  return {
    groupOrigin: 'datasource',
    rulesSource: { uid: dataSource.uid, name: dataSource.name, ruleSourceType: 'datasource' },
    namespace: { name: 'test-namespace' },
    groupName: 'test-group',
  };
}

function startWaiting(wait: Promise<void>) {
  return wait.then(
    () => 'resolved',
    (error: Error) => error.message
  );
}
