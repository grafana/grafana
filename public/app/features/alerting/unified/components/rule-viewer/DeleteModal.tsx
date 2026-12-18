import { createAction } from '@reduxjs/toolkit';
import { type JSX, useCallback, useMemo, useState } from 'react';

import { t } from '@grafana/i18n';
import { locationService } from '@grafana/runtime';
import { ConfirmModal } from '@grafana/ui';
import { dispatch } from 'app/store/store';
import { type EditableRuleIdentifier, type RuleGroupIdentifierV2 } from 'app/types/unified-alerting';

import { logError } from '../../Analytics';
import { useDeleteRuleFromGroup } from '../../hooks/ruleGroup/useDeleteRuleFromGroup';
import { useRuleGroupConsistencyCheck } from '../../hooks/usePrometheusConsistencyCheck';
import { fetchPromAndRulerRulesAction, fetchRulerRulesAction } from '../../state/actions';
import { isAdmin } from '../../utils/environment';
import { ruleGroupIdentifierV2toV1 } from '../../utils/groupIdentifier';
import { isCloudRuleIdentifier } from '../../utils/rules';

type DeleteModalHook = [
  JSX.Element,
  (ruleIdentifier: EditableRuleIdentifier, groupIdentifier: RuleGroupIdentifierV2) => void,
  () => void,
];
type DeleteRuleInfo = { ruleIdentifier: EditableRuleIdentifier; groupIdentifier: RuleGroupIdentifierV2 } | undefined;

export const useDeleteModal = (redirectToListView = false): DeleteModalHook => {
  const [ruleToDelete, setRuleToDelete] = useState<DeleteRuleInfo>();
  const [deleteRuleFromGroup] = useDeleteRuleFromGroup();
  const { waitForGroupConsistency } = useRuleGroupConsistencyCheck();
  const isSoftDeleteEnabled = isAdmin();

  const dismissModal = useCallback(() => {
    setRuleToDelete(undefined);
  }, []);

  const showModal = useCallback((ruleIdentifier: EditableRuleIdentifier, groupIdentifier: RuleGroupIdentifierV2) => {
    setRuleToDelete({ ruleIdentifier, groupIdentifier });
  }, []);

  const deleteRule = useCallback(async () => {
    if (!ruleToDelete) {
      return;
    }

    const { ruleIdentifier, groupIdentifier } = ruleToDelete;
    // Deleting the rule can unmount this modal, e.g. its list row or the rule's details, so only a page change
    // means that the user has left.
    const startPath = locationService.getLocation().pathname;

    const groupIdentifierV1 = ruleGroupIdentifierV2toV1(groupIdentifier);
    const rulesSourceName = groupIdentifierV1.dataSourceName;

    await deleteRuleFromGroup.execute(groupIdentifierV1, ruleIdentifier);

    // refetch rules for this rules source
    // @TODO remove this when we moved everything to RTKQ – then the endpoint will simply invalidate the tags
    dispatch(fetchPromAndRulerRulesAction({ rulesSourceName }));

    // Prometheus serves data source rules with a delay, and the rule lists read them from there.
    if (isCloudRuleIdentifier(ruleIdentifier)) {
      // The rule is already deleted, so a failed wait must not leave the deleted rule on screen.
      await waitForGroupConsistency(groupIdentifier).catch((error) => logError(error));
    }
    // Without this the delete popup will close and the user will still see the deleted rule
    await dispatch(fetchRulerRulesAction({ rulesSourceName }));

    dispatch(ruleDeleted(ruleIdentifier));
    dismissModal();

    if (redirectToListView && locationService.getLocation().pathname === startPath) {
      locationService.replace('/alerting/list');
    }
  }, [deleteRuleFromGroup, dismissModal, ruleToDelete, redirectToListView, waitForGroupConsistency]);

  const modal = useMemo(
    () => (
      <ConfirmModal
        isOpen={Boolean(ruleToDelete)}
        title={t('alerting.delete-rule-modal.title', 'Delete rule')}
        body={
          isSoftDeleteEnabled
            ? t(
                'alerting.delete-rule-modal.with-soft-delete',
                'Are you sure you want to delete this rule? This rule will be recoverable from the Recently deleted page by a user with an admin role.'
              )
            : t(
                'alerting.delete-rule-modal.without-soft-delete',
                'Deleting this rule will permanently remove it from your alert rule list. Are you sure you want to delete this rule?'
              )
        }
        confirmText={t('alerting.use-delete-modal.modal.confirmText-yes-delete', 'Yes, delete')}
        onConfirm={deleteRule}
        onDismiss={dismissModal}
      />
    ),
    [ruleToDelete, deleteRule, dismissModal, isSoftDeleteEnabled]
  );

  return [modal, showModal, dismissModal];
};

export const ruleDeleted = createAction<EditableRuleIdentifier>('unifiedAlerting/ruleDeleted');
