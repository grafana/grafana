import { HttpResponse } from 'msw';
import { render, screen, waitFor } from 'test/test-utils';

import { AccessControlAction } from 'app/types/accessControl';
import { type DataSourceRuleGroupIdentifier } from 'app/types/unified-alerting';

import { setupMswServer } from '../../mockApi';
import { grantUserPermissions, mockRulerAlertingRule, mockRulerRuleGroup } from '../../mocks';
import { mimirDataSource, setRulerRuleGroupResolver } from '../../mocks/server/configure';
import { fromRulerRule } from '../../utils/rule-id';

import { useDeleteModal } from './DeleteModal';

jest.mock('../../hooks/usePrometheusConsistencyCheck', () => ({
  ...jest.requireActual('../../hooks/usePrometheusConsistencyCheck'),
  useRuleGroupConsistencyCheck: () => ({
    waitForGroupConsistency: jest.fn().mockRejectedValue(new Error('Timeout while waiting for rule group consistency')),
  }),
}));

setupMswServer();
grantUserPermissions([AccessControlAction.AlertingRuleExternalRead, AccessControlAction.AlertingRuleExternalWrite]);

const ruleToDelete = mockRulerAlertingRule({ alert: 'rule-to-delete' });
const otherRule = mockRulerAlertingRule({ alert: 'other-rule' });

function DeleteButton({ groupIdentifier }: { groupIdentifier: DataSourceRuleGroupIdentifier }) {
  const [deleteModal, showDeleteModal] = useDeleteModal();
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
});
