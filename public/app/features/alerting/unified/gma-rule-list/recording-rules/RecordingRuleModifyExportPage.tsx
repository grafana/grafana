import { useParams } from 'react-router-dom-v5-compat';

import { useGetRecordingRuleQuery } from '@grafana/api-clients/rtkq/rules.alerting/v0alpha1';
import { t } from '@grafana/i18n';
import { Alert, LoadingPlaceholder } from '@grafana/ui';

import { AlertingPageWrapper } from '../../components/AlertingPageWrapper';
import { recordingRuleToFormDefaults } from '../../components/rule-editor/alert-rule-form/appPlatformToFormValues';
import { getDefaultFormValues } from '../../rule-editor/formDefaults';
import { RuleFormType } from '../../types/rule-form';
import { stringifyErrorLike } from '../../utils/misc';
import { withPageErrorBoundary } from '../../withPageErrorBoundary';

import { RecordingRuleManifestForm } from './RecordingRuleManifestForm';

function RecordingRuleModifyExportPage() {
  const { uid = '' } = useParams<{ uid: string }>();

  return (
    <AlertingPageWrapper
      navId="recording-rules"
      pageNav={{
        text: t('alerting.gma-rule-list.recording-rule-modify-export.title', 'Modify export'),
        subTitle: t(
          'alerting.gma-rule-list.recording-rule-modify-export.subtitle',
          'Change this recording rule and export it as a Kubernetes manifest. The rule only changes when you update it with the manifest, for example with kubectl replace.'
        ),
      }}
    >
      <RecordingRuleModifyExport key={uid} uid={uid} />
    </AlertingPageWrapper>
  );
}

export default withPageErrorBoundary(RecordingRuleModifyExportPage);

function RecordingRuleModifyExport({ uid }: { uid: string }) {
  const { data: rule, isLoading, error } = useGetRecordingRuleQuery({ name: uid });

  if (isLoading) {
    return (
      <LoadingPlaceholder text={t('alerting.gma-rule-list.recording-rule-modify-export.loading', 'Loading rule…')} />
    );
  }

  if (!rule) {
    return (
      <Alert
        title={t('alerting.gma-rule-list.recording-rule-modify-export.load-error', 'Failed to load rule')}
        severity="error"
      >
        {stringifyErrorLike(error)}
      </Alert>
    );
  }

  return (
    <RecordingRuleManifestForm
      defaultValues={{ ...getDefaultFormValues(RuleFormType.grafanaRecording), ...recordingRuleToFormDefaults(rule) }}
      existingRule={rule}
    />
  );
}
