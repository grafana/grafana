import { t } from '@grafana/i18n';
import { useAppNotification } from 'app/core/copy/appNotification';
import { type EditableRuleIdentifier, type RuleGroupIdentifier } from 'app/types/unified-alerting';

import { alertRuleApi } from '../../api/alertRuleApi';
import { RuleNotFoundError, deleteRuleAction } from '../../reducers/ruler/ruleGroups';
import { stringifyErrorLike } from '../../utils/misc';
import { isGrafanaRuleIdentifier } from '../../utils/rules';
import { useAsync } from '../useAsync';

import { useProduceNewRuleGroup } from './useProduceNewRuleGroup';

/**
 * Delete a single rule from a (ruler) group. This hook will ensure that mutations on the rule group are safe and will always
 * use the latest definition of the ruler group identifier.
 *
 * If no more rules are left in the group it will remove the entire group instead of updating.
 */
export function useDeleteRuleFromGroup() {
  const [produceNewRuleGroup] = useProduceNewRuleGroup();
  const [upsertRuleGroup] = alertRuleApi.endpoints.upsertRuleGroupForNamespace.useMutation();
  const [deleteRuleGroup] = alertRuleApi.endpoints.deleteRuleGroupFromNamespace.useMutation();
  const notifyApp = useAppNotification();

  return useAsync(async (ruleGroup: RuleGroupIdentifier, ruleIdentifier: EditableRuleIdentifier) => {
    const { groupName, namespaceName } = ruleGroup;

    const action = deleteRuleAction({ identifier: ruleIdentifier });
    let produced: Awaited<ReturnType<typeof produceNewRuleGroup>>;
    try {
      produced = await produceNewRuleGroup(ruleGroup, [action]);
    } catch (error) {
      // The page can be stale, e.g. the rule was deleted in another tab. Only a Grafana-managed rule's uid
      // proves that: a data source rule is matched by its content, so an edit elsewhere also loses it.
      if (error instanceof RuleNotFoundError && isGrafanaRuleIdentifier(ruleIdentifier)) {
        notifyApp.warning(t('alerting.rules.delete-rule.already-deleted', 'This rule has already been deleted'));
        return;
      }
      // Loading the group runs without an error toast, so without this a failed delete would show nothing.
      notifyApp.error(t('alerting.rules.delete-rule.error', 'Failed to delete the rule'), stringifyErrorLike(error));
      throw error;
    }
    const { newRuleGroupDefinition, rulerConfig } = produced;

    const successMessage = t('alerting.rules.delete-rule.success', 'Rule successfully deleted');

    // if we have no more rules left after reducing, remove the entire group
    if (newRuleGroupDefinition.rules.length === 0) {
      return deleteRuleGroup({
        rulerConfig,
        namespace: namespaceName,
        group: groupName,
        notificationOptions: { successMessage },
      }).unwrap();
    }

    // otherwise just update the group
    return upsertRuleGroup({
      rulerConfig,
      namespace: namespaceName,
      payload: newRuleGroupDefinition,
      notificationOptions: { successMessage },
    }).unwrap();
  });
}
