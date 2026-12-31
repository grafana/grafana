import { skipToken } from '@reduxjs/toolkit/query';
import { useParams } from 'react-router-dom-v5-compat';

import { useGetAlertRuleQuery, useGetRecordingRuleQuery } from '@grafana/api-clients/rtkq/rules.alerting/v1beta1';
import { Trans, t } from '@grafana/i18n';
import { Alert, LoadingPlaceholder } from '@grafana/ui';

import { getAlertRulesNavId } from '../../navigation/useAlertRulesNav';
import { getDefaultFormValues } from '../../rule-editor/formDefaults';
import { stringifyErrorLike } from '../../utils/misc';
import { withPageErrorBoundary } from '../../withPageErrorBoundary';
import { AlertingPageWrapper } from '../AlertingPageWrapper';
import { RuleManifestForm } from '../rule-editor/alert-rule-form/RuleManifestForm';
import {
  alertRuleToFormDefaults,
  recordingRuleToFormDefaults,
} from '../rule-editor/alert-rule-form/appPlatformToFormValues';

function GrafanaModifyExport() {
  // `:id` is the k8s metadata.name (the rule's UID), coming straight from the GMA list link.
  const { id } = useParams<{ id: string }>();

  // Fire both queries with skipToken; the one whose GET succeeds tells us the kind.
  const alertQuery = useGetAlertRuleQuery(id ? { name: id } : skipToken);
  const recordingQuery = useGetRecordingRuleQuery(id ? { name: id } : skipToken);

  if (!id) {
    return (
      <Alert title={t('alerting.grafana-modify-export.title-invalid-rule-id', 'Invalid rule ID')} severity="error">
        <Trans i18nKey="alerting.grafana-modify-export.body-invalid-rule-id">
          The rule UID in the page URL is invalid. Please check the URL and try again.
        </Trans>
      </Alert>
    );
  }

  if (alertQuery.isLoading || recordingQuery.isLoading) {
    return <LoadingPlaceholder text={t('alerting.rule-modify-export.text-loading', 'Loading the rule...')} />;
  }

  // The app-platform → form converters return Partial<RuleFormValues>; merge with defaults so the
  // form sees a complete set. This mirrors how formValuesFromExistingRule currently seeds defaults.
  if (alertQuery.data) {
    return (
      <RuleManifestForm
        kind="AlertRule"
        ruleForm={{ ...getDefaultFormValues(), ...alertRuleToFormDefaults(alertQuery.data) }}
        existingK8sName={alertQuery.data.metadata.name}
      />
    );
  }

  if (recordingQuery.data) {
    return (
      <RuleManifestForm
        kind="RecordingRule"
        ruleForm={{ ...getDefaultFormValues(), ...recordingRuleToFormDefaults(recordingQuery.data) }}
        existingK8sName={recordingQuery.data.metadata.name}
      />
    );
  }

  const error = alertQuery.error ?? recordingQuery.error;
  if (error) {
    return (
      <Alert title={t('alerting.rule-modify-export.title-cannot-load', 'Cannot load the rule')} severity="error">
        {stringifyErrorLike(error)}
      </Alert>
    );
  }

  return <Alert title={t('alerting.rule-modify-export.title-not-found', 'Rule not found')} severity="error" />;
}

function GrafanaModifyExportPage() {
  return (
    <AlertingPageWrapper
      navId={getAlertRulesNavId()}
      pageNav={{
        text: t('alerting.grafana-modify-export-page.text.modify-export', 'Modify export'),
        subTitle:
          'Modify the current alert rule and export the rule definition in the format of your choice. Any changes you make will not be saved.',
      }}
    >
      <GrafanaModifyExport />
    </AlertingPageWrapper>
  );
}

export default withPageErrorBoundary(GrafanaModifyExportPage);
