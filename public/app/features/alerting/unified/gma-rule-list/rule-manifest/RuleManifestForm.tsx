import { type ReactNode, useState } from 'react';
import { FormProvider, useForm } from 'react-hook-form';

import { Trans, t } from '@grafana/i18n';
import { Button, LinkButton, Stack } from '@grafana/ui';
import { useAppNotification } from 'app/core/copy/appNotification';

import { AlertRuleNameAndMetric } from '../../components/rule-editor/AlertRuleNameInput';
import { GrafanaEvaluationBehaviorStep } from '../../components/rule-editor/GrafanaEvaluationBehavior';
import { GrafanaFolderAndLabelsStep } from '../../components/rule-editor/GrafanaFolderAndLabelsStep';
import { QueryAndExpressionsStep } from '../../components/rule-editor/query-and-alert-condition/QueryAndExpressionsStep';
import { useReturnTo } from '../../hooks/useReturnTo';
import { type RuleFormValues } from '../../types/rule-form';
import { type RuleKind } from '../shared/ruleKind';

interface RuleManifestFormProps {
  kind: RuleKind;
  defaultValues: RuleFormValues;
  /** Whether the values come from an existing rule. */
  existing: boolean;
  onGenerate: (values: RuleFormValues) => void;
  /** Form steps only this kind of rule has. */
  children?: ReactNode;
}

/** The rule editor's steps, for a rule that is exported instead of saved. */
export function RuleManifestForm({ kind, defaultValues, existing, onGenerate, children }: RuleManifestFormProps) {
  const formAPI = useForm<RuleFormValues>({ mode: 'onSubmit', defaultValues, shouldFocusError: true });
  const [conditionError, setConditionError] = useState('');
  const notifyApp = useAppNotification();
  const { returnTo } = useReturnTo(`/alerting/rules/${kind}`);

  const onValid = (values: RuleFormValues) => {
    if (conditionError) {
      notifyApp.error(conditionError);
      return;
    }
    onGenerate(values);
  };

  const onInvalid = () => {
    notifyApp.error(
      t(
        'alerting.gma-rule-list.rule-manifest.form-errors',
        'There are errors in the form. Please correct them and try again!'
      )
    );
  };

  return (
    <FormProvider {...formAPI}>
      <form onSubmit={(e) => e.preventDefault()}>
        <Stack direction="column" gap={3}>
          <AlertRuleNameAndMetric />
          <QueryAndExpressionsStep
            editingExistingRule={existing}
            onDataChange={(error = '') => setConditionError(error)}
            mode="draft"
          />
          <GrafanaFolderAndLabelsStep />
          <GrafanaEvaluationBehaviorStep existing={existing} enableProvisionedGroups />
          {children}
          <Stack direction="row">
            <Button onClick={formAPI.handleSubmit(onValid, onInvalid)}>
              <Trans i18nKey="alerting.gma-rule-list.rule-manifest.generate">Generate manifest</Trans>
            </Button>
            <LinkButton href={returnTo} variant="secondary">
              <Trans i18nKey="alerting.common.cancel">Cancel</Trans>
            </LinkButton>
          </Stack>
        </Stack>
      </form>
    </FormProvider>
  );
}
