import { useCallback, useMemo, useState } from 'react';
import { FormProvider, useForm } from 'react-hook-form';

import { Trans, t } from '@grafana/i18n';
import { Button, LinkButton, Stack } from '@grafana/ui';
import { useAppNotification } from 'app/core/copy/appNotification';

import { useReturnTo } from '../../../hooks/useReturnTo';
import { type RuleManifestKind } from '../../../hooks/useValidateRuleDryRun';
import { DEFAULT_GROUP_EVALUATION_INTERVAL, getDefaultFormValues } from '../../../rule-editor/formDefaults';
import { RuleFormType, type RuleFormValues } from '../../../types/rule-form';
import { getDefaultQueries } from '../../../utils/rule-form';
import { K8sRuleManifestFromFormExporter } from '../../export/K8sRuleManifestFromFormExporter';
import { AlertRuleNameAndMetric } from '../AlertRuleNameInput';
import { QueryAndExpressionsStep } from '../query-and-alert-condition/QueryAndExpressionsStep';

import { GrafanaRuleFormSteps } from './GrafanaRuleFormSteps';

interface RuleManifestFormProps {
  /** Prefilled form values when the user came from an existing rule; omit for the empty flow. */
  ruleForm?: RuleFormValues;
  /** Existing k8s metadata.name — dropped from the output by default (copy semantics). */
  existingK8sName?: string;
  /** Kind of rule the form edits. Locked for the form's lifetime. */
  kind: RuleManifestKind;
}

export function RuleManifestForm({ ruleForm, existingK8sName, kind }: RuleManifestFormProps) {
  const defaultsForNew: RuleFormValues = useMemo(
    () => ({
      ...getDefaultFormValues(),
      type: kind === 'RecordingRule' ? RuleFormType.grafanaRecording : RuleFormType.grafana,
      condition: 'C',
      queries: getDefaultQueries(kind === 'RecordingRule'),
      evaluateEvery: DEFAULT_GROUP_EVALUATION_INTERVAL,
    }),
    [kind]
  );

  const formAPI = useForm<RuleFormValues>({
    mode: 'onSubmit',
    defaultValues: ruleForm ?? defaultsForNew,
    shouldFocusError: true,
  });

  const [exportValues, setExportValues] = useState<RuleFormValues | undefined>(undefined);
  const [conditionErrorMsg, setConditionErrorMsg] = useState('');
  const notifyApp = useAppNotification();
  const { returnTo } = useReturnTo('/alerting/list');

  const onInvalid = () => {
    notifyApp.error(
      t('alerting.rule-manifest-form.form-errors', 'There are errors in the form. Please correct them and try again!')
    );
  };

  const checkAlertCondition = (msg = '') => setConditionErrorMsg(msg);

  const submit = (values: RuleFormValues | undefined) => {
    if (conditionErrorMsg !== '') {
      notifyApp.error(conditionErrorMsg);
      return;
    }
    setExportValues(values);
  };

  const onClose = useCallback(() => setExportValues(undefined), []);
  const existing = Boolean(ruleForm);
  // getValues returns the current synchronous value; fall back to the kind-derived enum value.
  const kindDefault = kind === 'RecordingRule' ? RuleFormType.grafanaRecording : RuleFormType.grafana;
  const ruleType = formAPI.getValues('type') ?? kindDefault;

  return (
    <FormProvider {...formAPI}>
      <Stack direction="column">
        <form onSubmit={(e) => e.preventDefault()}>
          <Stack direction="column" gap={3}>
            <AlertRuleNameAndMetric />
            <QueryAndExpressionsStep editingExistingRule={existing} onDataChange={checkAlertCondition} mode="draft" />
            <GrafanaRuleFormSteps
              type={ruleType}
              existing={existing}
              alertUid={existingK8sName}
              enableProvisionedGroups
            />
          </Stack>
        </form>
        {exportValues && (
          <K8sRuleManifestFromFormExporter
            values={exportValues}
            kind={kind}
            existingK8sName={undefined}
            onClose={onClose}
          />
        )}
        <Stack direction="row">
          <Button key="export-rule" onClick={formAPI.handleSubmit((values) => submit(values), onInvalid)}>
            <Trans i18nKey="alerting.rule-manifest-form.action-buttons.generate">Generate manifest</Trans>
          </Button>
          <LinkButton href={returnTo} key="cancel" variant="secondary" onClick={() => submit(undefined)}>
            <Trans i18nKey="alerting.common.cancel">Cancel</Trans>
          </LinkButton>
        </Stack>
      </Stack>
    </FormProvider>
  );
}
