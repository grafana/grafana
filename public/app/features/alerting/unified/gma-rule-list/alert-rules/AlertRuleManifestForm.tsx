import {
  type AlertRule,
  useCreateAlertRuleMutation,
  useReplaceAlertRuleMutation,
} from '@grafana/api-clients/rtkq/rules.alerting/v1beta1';

import AnnotationsStep from '../../components/rule-editor/AnnotationsStep';
import { NotificationsStep } from '../../components/rule-editor/NotificationsStep';
import { buildAlertRuleResource } from '../../components/rule-editor/alert-rule-form/formValuesToAppPlatform';
import { type RuleFormValues } from '../../types/rule-form';
import { RuleManifestDrawer } from '../rule-manifest/RuleManifestDrawer';
import { RuleManifestForm } from '../rule-manifest/RuleManifestForm';
import { keepExistingMetadata } from '../rule-manifest/keepExistingMetadata';

interface AlertRuleManifestFormProps {
  defaultValues: RuleFormValues;
  /** The rule the values come from. The manifest then updates this rule; without it, the manifest creates a new one. */
  existingRule?: AlertRule;
}

export function AlertRuleManifestForm({ defaultValues, existingRule }: AlertRuleManifestFormProps) {
  const [createRule, createResult] = useCreateAlertRuleMutation();
  const [replaceRule, replaceResult] = useReplaceAlertRuleMutation();
  const { data, error, isUninitialized, reset } = existingRule ? replaceResult : createResult;

  // A dry run returns the rule as the API would store it, so the manifest is complete and already validated.
  const generate = (values: RuleFormValues) => {
    const alertRule = buildAlertRuleResource(values);
    if (existingRule) {
      replaceRule({
        dryRun: 'All',
        name: existingRule.metadata.name ?? '',
        alertRule: keepExistingMetadata(alertRule, existingRule),
      });
    } else {
      createRule({ dryRun: 'All', alertRule });
    }
  };

  return (
    <>
      <RuleManifestForm
        kind="alert"
        defaultValues={defaultValues}
        existing={Boolean(existingRule)}
        onGenerate={generate}
      >
        <NotificationsStep alertUid={existingRule?.metadata.name} />
        <AnnotationsStep />
      </RuleManifestForm>
      {!isUninitialized && <RuleManifestDrawer rule={data} error={error} onClose={reset} />}
    </>
  );
}
