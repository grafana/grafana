import { useParams } from 'react-router-dom-v5-compat';

import { useGetAlertRuleQuery } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { t } from '@grafana/i18n';
import { Alert, LoadingPlaceholder } from '@grafana/ui';

import { AlertingPageWrapper } from '../../components/AlertingPageWrapper';
import { alertRuleToFormDefaults } from '../../components/rule-editor/alert-rule-form/appPlatformToFormValues';
import { getDefaultFormValues } from '../../rule-editor/formDefaults';
import { RuleFormType } from '../../types/rule-form';
import { stringifyErrorLike } from '../../utils/misc';
import { withPageErrorBoundary } from '../../withPageErrorBoundary';

import { AlertRuleManifestForm } from './AlertRuleManifestForm';

function AlertRuleModifyExportPage() {
  const { uid = '' } = useParams<{ uid: string }>();

  return (
    <AlertingPageWrapper
      navId="alert-rules"
      pageNav={{
        text: t('alerting.gma-rule-list.alert-rule-modify-export.title', 'Modify export'),
        subTitle: t(
          'alerting.gma-rule-list.alert-rule-modify-export.subtitle',
          'Change this alert rule and export it as a Kubernetes manifest. The rule only changes when you update it with the manifest, for example with kubectl replace.'
        ),
      }}
    >
      <AlertRuleModifyExport key={uid} uid={uid} />
    </AlertingPageWrapper>
  );
}

export default withPageErrorBoundary(AlertRuleModifyExportPage);

function AlertRuleModifyExport({ uid }: { uid: string }) {
  const { data: rule, isLoading, error } = useGetAlertRuleQuery({ name: uid });

  if (isLoading) {
    return <LoadingPlaceholder text={t('alerting.gma-rule-list.alert-rule-modify-export.loading', 'Loading rule…')} />;
  }

  if (!rule) {
    return (
      <Alert
        title={t('alerting.gma-rule-list.alert-rule-modify-export.load-error', 'Failed to load rule')}
        severity="error"
      >
        {stringifyErrorLike(error)}
      </Alert>
    );
  }

  return (
    <AlertRuleManifestForm
      defaultValues={{ ...getDefaultFormValues(RuleFormType.grafana), ...alertRuleToFormDefaults(rule) }}
      existingRule={rule}
    />
  );
}
