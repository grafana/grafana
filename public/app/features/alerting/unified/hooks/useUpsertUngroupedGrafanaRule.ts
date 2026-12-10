import { useCallback } from 'react';

import { generatedAPI as rulesAPIv0alpha1 } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { generatedAPI as rulesAPIv1beta1 } from '@grafana/api-clients/rtkq/rules.alerting/v1beta1';
import { useDispatch } from 'app/types/store';

import { resolveRulesAPIVersion } from '../api/rulesApiVersion';
import {
  buildAlertRuleResource,
  buildRecordingRuleResource,
} from '../components/rule-editor/alert-rule-form/formValuesToAppPlatform';
import { type RuleFormValues } from '../types/rule-form';
import { isGrafanaRecordingRuleByType } from '../utils/rules';

type SaveArgs = {
  values: RuleFormValues;
  existingUid: string | undefined;
};

export function useUpsertUngroupedGrafanaRule() {
  const dispatch = useDispatch();
  // The served version is only known after discovery and hooks can't be called conditionally,
  // so both versions' mutations are set up. The rule types are identical across the versions.
  const [createAlertRule] = rulesAPIv1beta1.useCreateAlertRuleMutation();
  const [replaceAlertRule] = rulesAPIv1beta1.useReplaceAlertRuleMutation();
  const [createRecordingRule] = rulesAPIv1beta1.useCreateRecordingRuleMutation();
  const [replaceRecordingRule] = rulesAPIv1beta1.useReplaceRecordingRuleMutation();
  const [createAlertRuleV0alpha1] = rulesAPIv0alpha1.useCreateAlertRuleMutation();
  const [replaceAlertRuleV0alpha1] = rulesAPIv0alpha1.useReplaceAlertRuleMutation();
  const [createRecordingRuleV0alpha1] = rulesAPIv0alpha1.useCreateRecordingRuleMutation();
  const [replaceRecordingRuleV0alpha1] = rulesAPIv0alpha1.useReplaceRecordingRuleMutation();

  return useCallback(
    async ({ values, existingUid }: SaveArgs): Promise<string> => {
      const version = await resolveRulesAPIVersion();
      const isV1beta1 = version === 'v1beta1';
      const isRecordingRule = isGrafanaRecordingRuleByType(values.type);
      const mutations = isV1beta1
        ? { createAlertRule, replaceAlertRule, createRecordingRule, replaceRecordingRule }
        : {
            createAlertRule: createAlertRuleV0alpha1,
            replaceAlertRule: replaceAlertRuleV0alpha1,
            createRecordingRule: createRecordingRuleV0alpha1,
            replaceRecordingRule: replaceRecordingRuleV0alpha1,
          };

      const saveAlertRule = async () => {
        const alertRule = buildAlertRuleResource(values, existingUid, version);
        if (existingUid) {
          await mutations.replaceAlertRule({ name: existingUid, alertRule }).unwrap();
          return existingUid;
        }
        const created = await mutations.createAlertRule({ alertRule }).unwrap();
        return created.metadata.name;
      };

      const saveRecordingRule = async () => {
        const recordingRule = buildRecordingRuleResource(values, existingUid, version);
        if (existingUid) {
          await mutations.replaceRecordingRule({ name: existingUid, recordingRule }).unwrap();
          return existingUid;
        }
        const created = await mutations.createRecordingRule({ recordingRule }).unwrap();
        return created.metadata.name;
      };

      const uid = await (isRecordingRule ? saveRecordingRule() : saveAlertRule());
      // Codegen reuses K8s ObjectMeta for both request bodies and responses, so `name` is
      // typed as optional. The server always sets it on a successful create — this guard
      // is a TS narrowing safety net, not a real runtime case.
      if (!uid) {
        throw new Error('Server response missing rule UID');
      }

      // The GMA list caches rules from v0alpha1, since v1beta1 has no rule search endpoints yet. RTK Query tags only
      // invalidate within their own API slice, so a v1beta1 save would leave the list showing the old rule.
      // Remove once the list reads rules through v1beta1.
      if (isV1beta1) {
        dispatch(rulesAPIv0alpha1.util.invalidateTags([isRecordingRule ? 'RecordingRule' : 'AlertRule']));
      }
      return uid;
    },
    [
      dispatch,
      createAlertRule,
      replaceAlertRule,
      createRecordingRule,
      replaceRecordingRule,
      createAlertRuleV0alpha1,
      replaceAlertRuleV0alpha1,
      createRecordingRuleV0alpha1,
      replaceRecordingRuleV0alpha1,
    ]
  );
}
