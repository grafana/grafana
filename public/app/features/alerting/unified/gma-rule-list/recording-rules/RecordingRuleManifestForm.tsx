import {
  type RecordingRule,
  useCreateRecordingRuleMutation,
  useReplaceRecordingRuleMutation,
} from '@grafana/api-clients/rtkq/rules.alerting/v1beta1';

import { buildRecordingRuleResource } from '../../components/rule-editor/alert-rule-form/formValuesToAppPlatform';
import { type RuleFormValues } from '../../types/rule-form';
import { RuleManifestDrawer } from '../rule-manifest/RuleManifestDrawer';
import { RuleManifestForm } from '../rule-manifest/RuleManifestForm';
import { keepExistingMetadata } from '../rule-manifest/keepExistingMetadata';

interface RecordingRuleManifestFormProps {
  defaultValues: RuleFormValues;
  /** The rule the values come from. The manifest then updates this rule; without it, the manifest creates a new one. */
  existingRule?: RecordingRule;
}

export function RecordingRuleManifestForm({ defaultValues, existingRule }: RecordingRuleManifestFormProps) {
  const [createRule, createResult] = useCreateRecordingRuleMutation();
  const [replaceRule, replaceResult] = useReplaceRecordingRuleMutation();
  const { data, error, isUninitialized, reset } = existingRule ? replaceResult : createResult;

  // A dry run returns the rule as the API would store it, so the manifest is complete and already validated.
  const generate = (values: RuleFormValues) => {
    const recordingRule = buildRecordingRuleResource(values);
    if (existingRule) {
      replaceRule({
        dryRun: 'All',
        name: existingRule.metadata.name ?? '',
        recordingRule: keepExistingMetadata(recordingRule, existingRule),
      });
    } else {
      createRule({ dryRun: 'All', recordingRule });
    }
  };

  return (
    <>
      <RuleManifestForm
        kind="recording"
        defaultValues={defaultValues}
        existing={Boolean(existingRule)}
        onGenerate={generate}
      />
      {!isUninitialized && <RuleManifestDrawer rule={data} error={error} onClose={reset} />}
    </>
  );
}
