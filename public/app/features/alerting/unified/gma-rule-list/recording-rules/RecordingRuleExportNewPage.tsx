import { t } from '@grafana/i18n';

import { AlertingPageWrapper } from '../../components/AlertingPageWrapper';
import { defaultFormValuesForRuleType } from '../../rule-editor/formDefaults';
import { RuleFormType } from '../../types/rule-form';
import { withPageErrorBoundary } from '../../withPageErrorBoundary';

import { RecordingRuleManifestForm } from './RecordingRuleManifestForm';

function RecordingRuleExportNewPage() {
  return (
    <AlertingPageWrapper
      navId="recording-rules"
      pageNav={{
        text: t('alerting.gma-rule-list.recording-rule-export-new.title', 'Export new recording rule'),
        subTitle: t(
          'alerting.gma-rule-list.recording-rule-export-new.subtitle',
          'Design a recording rule and export it as a Kubernetes manifest. The rule is not saved.'
        ),
      }}
    >
      <RecordingRuleManifestForm defaultValues={defaultFormValuesForRuleType(RuleFormType.grafanaRecording)} />
    </AlertingPageWrapper>
  );
}

export default withPageErrorBoundary(RecordingRuleExportNewPage);
