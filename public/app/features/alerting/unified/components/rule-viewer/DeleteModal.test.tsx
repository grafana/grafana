import { HttpResponse } from 'msw';
import { act, render, screen, waitFor } from 'test/test-utils';

import { locationService } from '@grafana/runtime';
import { dispatch } from 'app/store/store';
import { AccessControlAction } from 'app/types/accessControl';
import { addListener } from 'app/types/store';
import { type DataSourceRuleGroupIdentifier } from 'app/types/unified-alerting';

import { setupMswServer } from '../../mockApi';
import { grantUserPermissions, mockRulerAlertingRule, mockRulerRuleGroup } from '../../mocks';
import { mimirDataSource, setRulerRuleGroupResolver } from '../../mocks/server/configure';
import { fromRulerRule } from '../../utils/rule-id';

import { ruleDeleted, useDeleteModal } from './DeleteModal';

const mockWaitForGroupConsistency = jest.fn();
jest.mock('../../hooks/usePrometheusConsistencyCheck', () => ({
  ...jest.requireActual('../../hooks/usePrometheusConsistencyCheck'),
  useRuleGroupConsistencyCheck: () => ({ waitForGroupConsistency: mockWaitForGroupConsistency }),
}));

setupMswServer();

beforeEach(() => {
  mockWaitForGroupConsistency.mockReset();
});
grantUserPermissions([AccessControlAction.AlertingRuleExternalRead, AccessControlAction.AlertingRuleExternalWrite]);

const ruleToDelete = mockRulerAlertingRule({ alert: 'rule-to-delete' });
const otherRule = mockRulerAlertingRule({ alert: 'other-rule' });

function DeleteButton({
  groupIdentifier,
  redirectToListView,
}: {
  groupIdentifier: DataSourceRuleGroupIdentifier;
  redirectToListView?: boolean;
}) {
  const [deleteModal, showDeleteModal] = useDeleteModal(redirectToListView);
  const ruleIdentifier = fromRulerRule(
    groupIdentifier.rulesSource.name,
    groupIdentifier.namespace.name,
    groupIdentifier.groupName,
    ruleToDelete
  );

  return (
    <>
      <button onClick={() => showDeleteModal(ruleIdentifier, groupIdentifier)}>Delete</button>
      {deleteModal}
    </>
  );
}

describe('useDeleteModal', () => {
  it('should close the modal when waiting for a data source rule group fails after the delete', async () => {
    mockWaitForGroupConsistency.mockRejectedValue(new Error('Timeout while waiting for rule group consistency'));
    const { dataSource } = mimirDataSource();
    const groupIdentifier: DataSourceRuleGroupIdentifier = {
      groupOrigin: 'datasource',
      rulesSource: { uid: dataSource.uid, name: dataSource.name, ruleSourceType: 'datasource' },
      namespace: { name: 'test-namespace' },
      groupName: 'test-group',
    };
    setRulerRuleGroupResolver(() =>
      HttpResponse.json(mockRulerRuleGroup({ name: 'test-group', rules: [ruleToDelete, otherRule] }))
    );

    const { user } = render(<DeleteButton groupIdentifier={groupIdentifier} />);

    await user.click(screen.getByRole('button', { name: 'Delete' }));
    await user.click(await screen.findByRole('button', { name: 'Yes, delete' }));

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  });

  it('should still reload the rule lists but not redirect once the page is left during the wait', async () => {
    const { user, resolveWait, onRuleDeleted } = renderHeldDelete();

    await startDelete(user);
    act(() => locationService.push('/alerting/silences'));
    await act(async () => resolveWait());

    await waitFor(() => expect(onRuleDeleted).toHaveBeenCalled());
    expect(locationService.getLocation().pathname).toBe('/alerting/silences');
  });

  it('should redirect when the modal unmounts during the wait but the page stays', async () => {
    const { user, unmount, resolveWait, onRuleDeleted } = renderHeldDelete();

    await startDelete(user);
    unmount();
    await act(async () => resolveWait());

    await waitFor(() => expect(onRuleDeleted).toHaveBeenCalled());
    expect(locationService.getLocation().pathname).toBe('/alerting/list');
  });
});

/**
 * Renders the delete button for a data source rule, with the wait for the group held until `resolveWait` is called.
 */
function renderHeldDelete() {
  let resolveWait = () => {};
  mockWaitForGroupConsistency.mockImplementation(
    () =>
      new Promise<void>((resolve) => {
        resolveWait = resolve;
      })
  );
  const { dataSource } = mimirDataSource();
  const groupIdentifier: DataSourceRuleGroupIdentifier = {
    groupOrigin: 'datasource',
    rulesSource: { uid: dataSource.uid, name: dataSource.name, ruleSourceType: 'datasource' },
    namespace: { name: 'test-namespace' },
    groupName: 'test-group',
  };
  setRulerRuleGroupResolver(() =>
    HttpResponse.json(mockRulerRuleGroup({ name: 'test-group', rules: [ruleToDelete, otherRule] }))
  );
  const onRuleDeleted = jest.fn();
  dispatch(addListener({ actionCreator: ruleDeleted, effect: onRuleDeleted }));

  const view = render(<DeleteButton groupIdentifier={groupIdentifier} redirectToListView />, {
    historyOptions: { initialEntries: ['/alerting/rule-details'] },
  });
  return { ...view, resolveWait: () => resolveWait(), onRuleDeleted };
}

async function startDelete(user: ReturnType<typeof render>['user']) {
  await user.click(screen.getByRole('button', { name: 'Delete' }));
  await user.click(await screen.findByRole('button', { name: 'Yes, delete' }));
  await waitFor(() => expect(mockWaitForGroupConsistency).toHaveBeenCalled());
}
